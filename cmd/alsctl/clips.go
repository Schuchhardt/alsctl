package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
	"github.com/Schuchhardt/alsctl/pkg/schema"
)

const clipHelp = "TRACK is selected as in `alsctl track`. CLIP is slot:SCENE (a scene name or index),\n" +
	"arr:N (the Nth arrangement clip, in time order), at:BEATS (the arrangement clip playing\n" +
	"then), or the clip's name when no other clip of the track has it."

const notesHelp = "Notes come from a .mid file (all tracks and channels unless --midi-track or\n" +
	"--channel) or a JSON file: a list of notes, or an object with \"notes\", each note\n" +
	"{\"pitch\", \"start_time\", \"duration\", \"velocity\"} in beats from the clip's start, with\n" +
	"optional \"mute\", \"probability\", \"velocity_deviation\", \"release_velocity\" (the names\n" +
	"Live's API and the live tools use)."

type midiFlags struct {
	track, channel int
}

func (m *midiFlags) add(cmd *cobra.Command) {
	cmd.Flags().IntVar(&m.track, "midi-track", -1, "read only this track chunk of a .mid file (0-based)")
	cmd.Flags().IntVar(&m.channel, "channel", 0, "read only this MIDI channel (1-16) of a .mid file")
}

// readNotes loads notes from a .mid or JSON file ("-" is JSON on stdin). For
// a .mid it also returns the file's length in beats.
func (g *globals) readNotes(path string, m midiFlags) ([]ops.Note, float64, []string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, 0, nil, err
	}
	if strings.EqualFold(filepath.Ext(path), ".mid") || strings.EqualFold(filepath.Ext(path), ".midi") || bytes.HasPrefix(b, []byte("MThd")) {
		f, err := ops.ReadMIDI(b, ops.MIDIOptions{Track: m.track, Channel: m.channel})
		if err != nil {
			return nil, 0, nil, fmt.Errorf("%s: %w", path, err)
		}
		return f.Notes, f.Length, f.Warnings, nil
	}
	b = bytes.TrimSpace(b)
	var notes []ops.Note
	if bytes.HasPrefix(b, []byte("[")) {
		err = strictJSON(b, &notes)
	} else {
		var c ops.Clip
		err = strictJSON(b, &c)
		notes = c.Notes
	}
	if err != nil {
		return nil, 0, nil, fmt.Errorf("%s: %w", path, err)
	}
	return notes, 0, nil, nil
}

// strictJSON decodes refusing unknown fields, so a misspelled "start" or
// "velocty" is an error rather than a silent default.
func strictJSON(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func clipCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "clip",
		Aliases: []string{"clips"},
		Short:   "List, show, add, import, export and remove MIDI clips and their notes",
		Long:    clipHelp,
	}
	list := &cobra.Command{
		Use: "list SET.als [TRACK]", Short: "List MIDI clips (every MIDI track without TRACK)", Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			sel := ""
			if len(args) == 2 {
				sel = args[1]
			}
			cl, err := ops.ListClips(s, sel)
			if err != nil {
				return err
			}
			return g.emit(cl, func(w io.Writer) {
				for _, c := range cl {
					where := "scene " + c.Scene
					if c.Start != nil {
						where = "beat " + strconv.FormatFloat(*c.Start, 'f', -1, 64)
					}
					loop := ""
					if c.Loop.On {
						loop = " loop"
					}
					fmt.Fprintf(w, "%-16s %-8s %-14s %6s beats %5d notes%s  %s\n", c.Track, c.Selector, where,
						strconv.FormatFloat(c.Length, 'f', -1, 64), c.Notes, loop, c.Name)
				}
			})
		},
	}
	show := &cobra.Command{
		Use: "show SET.als TRACK CLIP", Short: "Print a clip and its notes as JSON", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			cl, err := ops.ReadClip(s, args[1], args[2])
			if err != nil {
				return err
			}
			return writeJSON(g.out, cl)
		},
	}
	var exOut string
	export := &cobra.Command{
		Use:   "export SET.als [TRACK [CLIP]]",
		Short: "Export clips as JSON (the format clip import reads), or one clip as a .mid file",
		Long: "Without CLIP every MIDI clip of the track (or of the set) is written as JSON. With CLIP\n" +
			"and -o FILE.mid one clip is written as a Standard MIDI File (format 0, 960 ticks per\n" +
			"beat, the set's tempo); muted notes are left out.",
		Args: cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			if strings.EqualFold(filepath.Ext(exOut), ".mid") {
				if len(args) != 3 {
					return fmt.Errorf("a .mid file holds one clip: give TRACK and CLIP")
				}
				cl, err := ops.ReadClip(s, args[1], args[2])
				if err != nil {
					return err
				}
				x := ops.MIDIExport{Name: cl.Name, Length: cl.Length}
				x.Tempo, _ = s.Tempo()
				x.Numerator, x.Denominator, _ = s.TimeSignature()
				b, muted := ops.WriteMIDI(cl.Notes, x)
				if err := writeFileAtomic(exOut, b); err != nil {
					return err
				}
				res := map[string]any{"written": exOut, "notes": len(cl.Notes) - muted, "muted_left_out": muted}
				return g.emit(res, func(w io.Writer) {
					fmt.Fprintf(w, "wrote %s (%d notes)\n", exOut, len(cl.Notes)-muted)
					if muted > 0 {
						fmt.Fprintf(w, "warning: %d muted notes left out (MIDI files cannot mark them)\n", muted)
					}
				})
			}
			var song ops.Song
			if len(args) == 3 {
				cl, err := ops.ReadClip(s, args[1], args[2])
				if err != nil {
					return err
				}
				song.Clips = []ops.Clip{cl}
			} else {
				sel := ""
				if len(args) == 2 {
					sel = args[1]
				}
				if song, err = ops.ExportClips(s, sel); err != nil {
					return err
				}
			}
			if exOut == "" {
				return writeJSON(g.out, song)
			}
			var buf bytes.Buffer
			if err := writeJSON(&buf, song); err != nil {
				return err
			}
			if err := writeFileAtomic(exOut, buf.Bytes()); err != nil {
				return err
			}
			fmt.Fprintf(g.errOut, "wrote %s (%d clips)\n", exOut, len(song.Clips))
			return nil
		},
	}
	export.Flags().StringVarP(&exOut, "out", "o", "", "write to this file (.json, or .mid for one clip) instead of stdout")

	var fa editFlags
	var ma midiFlags
	var at, length float64
	var scene, name, notesFile string
	var color int
	var noLoop, replaceA bool
	add := &cobra.Command{
		Use:   "add SET.als TRACK (--at BEATS | --scene SCENE) [--notes FILE]",
		Short: "Add a MIDI clip to the arrangement or a session slot",
		Long: "The clip's layout is copied from a MIDI clip of the same set. Its length defaults to the\n" +
			"notes' end rounded up to a bar (4 beats), or a .mid file's length. It loops over its\n" +
			"whole length unless --no-loop. An arrangement clip may not overlap another unless\n" +
			"--replace, which deletes the clips it overlaps; a full slot also needs --replace.\n\n" + notesHelp,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl := ops.Clip{Name: name, Notes: []ops.Note{}}
			atSet, sceneSet := cmd.Flags().Changed("at"), cmd.Flags().Changed("scene")
			if atSet == sceneSet {
				return fmt.Errorf("give --at BEATS (arrangement) or --scene SCENE (session slot)")
			}
			if atSet {
				cl.Start = &at
			} else {
				cl.Scene = &scene
			}
			var warns []string
			if notesFile != "" {
				ns, midLen, w, err := g.readNotes(notesFile, ma)
				if err != nil {
					return err
				}
				cl.Notes, warns = ns, w
				if midLen > 0 && !cmd.Flags().Changed("length") {
					length = roundUpBar(midLen)
				}
			}
			cl.Length = length
			if cmd.Flags().Changed("color") {
				cl.Color = &color
			}
			if noLoop {
				l := cl.Length
				if l == 0 {
					l = ops.DefaultLength(cl.Notes)
				}
				cl.Loop = &ops.Loop{Start: 0, End: l, On: false}
			}
			for _, w := range warns {
				fmt.Fprintln(g.errOut, "warning:", w)
			}
			return g.edit(args[0], &fa, ops.AddClip(args[1], cl, ops.AddOptions{Replace: replaceA}))
		},
	}
	add.Flags().Float64Var(&at, "at", 0, "arrangement position in beats")
	add.Flags().StringVar(&scene, "scene", "", "session slot: scene name or index")
	add.Flags().Float64Var(&length, "length", 0, "clip length in beats")
	add.Flags().StringVar(&name, "name", "", "clip name")
	add.Flags().StringVar(&notesFile, "notes", "", "notes from a .mid or JSON file (- for JSON on stdin)")
	add.Flags().IntVar(&color, "color", 0, "color index 0..69 (default: the track's)")
	add.Flags().BoolVar(&noLoop, "no-loop", false, "do not loop the clip")
	add.Flags().BoolVar(&replaceA, "replace", false, "delete clips the new one overlaps, or replace the slot's clip")
	ma.add(add)
	fa.add(add)

	var fn editFlags
	var mn midiFlags
	var addNotes bool
	notes := &cobra.Command{
		Use:   "notes SET.als TRACK CLIP FILE",
		Short: "Replace a clip's notes (or add to them with --add) from a .mid or JSON file",
		Long:  clipHelp + "\n\n" + notesHelp + "\n\nNotes of one pitch never overlap in a set Live wrote: an overlapping note is cut where\nthe next starts, and of two at the same time and pitch the later in the file wins.",
		Args:  cobra.ExactArgs(4),
		RunE: func(cmd *cobra.Command, args []string) error {
			ns, _, warns, err := g.readNotes(args[3], mn)
			if err != nil {
				return err
			}
			for _, w := range warns {
				fmt.Fprintln(g.errOut, "warning:", w)
			}
			return g.edit(args[0], &fn, ops.SetNotes(args[1], args[2], ns, addNotes))
		},
	}
	notes.Flags().BoolVar(&addNotes, "add", false, "keep the clip's notes and add these")
	mn.add(notes)
	fn.add(notes)

	var fi editFlags
	var replaceI bool
	imp := &cobra.Command{
		Use:   "import SET.als SONG.json",
		Short: "Add many clips in one transaction (the format clip export writes)",
		Long: "SONG.json is {\"clips\": [...]}, each clip {\"track\", \"start\" (beats) or \"scene\",\n" +
			"\"length\", \"name\", \"color\", \"loop\": {\"start\", \"end\", \"on\"}, \"notes\": [...]}.\n" +
			"Everything is checked before anything is written: one bad clip and nothing changes.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var b []byte
			var err error
			if args[1] == "-" {
				b, err = io.ReadAll(os.Stdin)
			} else {
				b, err = os.ReadFile(args[1])
			}
			if err != nil {
				return err
			}
			var song ops.Song
			if err := strictJSON(b, &song); err != nil {
				return fmt.Errorf("%s: %w", args[1], err)
			}
			return g.edit(args[0], &fi, ops.ImportClips(song, ops.AddOptions{Replace: replaceI}))
		},
	}
	imp.Flags().BoolVar(&replaceI, "replace", false, "delete arrangement clips the new ones overlap, replace clips in full slots")
	fi.add(imp)

	var fr editFlags
	rm := &cobra.Command{
		Use: "rm SET.als TRACK CLIP", Short: "Remove a clip (a session slot stays, empty)", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fr, ops.RemoveClip(args[1], args[2]))
		},
	}
	fr.add(rm)
	c.AddCommand(list, show, export, add, notes, imp, rm)
	return c
}

// writeFileAtomic writes through a temporary file in the same folder, so a
// reader never sees half a file.
func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".alsctl-tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func roundUpBar(beats float64) float64 {
	b := float64(int64(beats/4)) * 4
	if b < beats {
		b += 4
	}
	if b < 4 {
		b = 4
	}
	return b
}

func writeJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// ---- automation ----

type pointsFlag struct {
	list string
	file string
}

func (p *pointsFlag) points(g *globals) ([]ops.Point, error) {
	if (p.list == "") == (p.file == "") {
		return nil, fmt.Errorf("give the points with --points TIME=VALUE,... or --file POINTS.json")
	}
	if p.file != "" {
		var b []byte
		var err error
		if p.file == "-" {
			b, err = io.ReadAll(os.Stdin)
		} else {
			b, err = os.ReadFile(p.file)
		}
		if err != nil {
			return nil, err
		}
		var raw []struct {
			Time  float64         `json:"time"`
			Value json.RawMessage `json:"value"`
		}
		b = bytes.TrimSpace(b)
		if !bytes.HasPrefix(b, []byte("[")) {
			var env struct {
				Points json.RawMessage `json:"points"`
			}
			if err := json.Unmarshal(b, &env); err != nil {
				return nil, fmt.Errorf("%s: %w", p.file, err)
			}
			b = env.Points
		}
		if err := json.Unmarshal(b, &raw); err != nil {
			return nil, fmt.Errorf("%s: %w", p.file, err)
		}
		out := make([]ops.Point, 0, len(raw))
		for _, r := range raw {
			v := strings.Trim(string(r.Value), `"`)
			out = append(out, ops.Point{Time: r.Time, Value: v})
		}
		return out, nil
	}
	var out []ops.Point
	for _, kv := range strings.Split(p.list, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if !ok {
			return nil, fmt.Errorf("point %q: use TIME=VALUE", kv)
		}
		t, err := parseFloat("time", k)
		if err != nil {
			return nil, err
		}
		out = append(out, ops.Point{Time: t, Value: strings.TrimSpace(v)})
	}
	return out, nil
}

func automationCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "automation",
		Aliases: []string{"auto", "env"},
		Short:   "List, show, set and remove arrangement automation",
		Long: "TRACK is selected as in `alsctl track`, or main. PARAM is a mixer parameter (volume, pan,\n" +
			"mute, send:RETURN, tempo on main) or, with --device DEVICE, a device parameter by the name\n" +
			"`alsctl device params` shows. Times are in beats on the arrangement.",
	}
	list := &cobra.Command{
		Use: "list SET.als TRACK", Short: "List a track's automation envelopes", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			es, err := ops.ListEnvelopes(s, args[1])
			if err != nil {
				return err
			}
			return g.emit(es, func(w io.Writer) {
				for _, e := range es {
					fmt.Fprintf(w, "%-44s %-5s %4d points  default %s\n", e.Target, e.Kind, len(e.Points), e.Default)
				}
			})
		},
	}
	var devShow string
	show := &cobra.Command{
		Use: "show SET.als TRACK PARAM", Short: "Print a parameter's automation points", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			e, err := ops.ReadEnvelope(s, args[1], devShow, args[2])
			if err != nil {
				return err
			}
			return g.emit(e, func(w io.Writer) {
				fmt.Fprintf(w, "%s (%s), default %s\n", e.Target, e.Kind, e.Default)
				for _, p := range e.Points {
					fmt.Fprintf(w, "%12s  %s\n", strconv.FormatFloat(p.Time, 'f', -1, 64), p.Value)
				}
			})
		},
	}
	show.Flags().StringVar(&devShow, "device", "", "a device on the track (index, id:N or name)")
	var fs editFlags
	var pf pointsFlag
	var devSet, schemaPath string
	var unverified bool
	set := &cobra.Command{
		Use:   "set SET.als TRACK PARAM (--points TIME=VALUE,... | --file POINTS.json)",
		Short: "Replace a parameter's automation (creating the envelope if needed)",
		Long: "Values are in the parameter's own units and checked against its range: linear gain for\n" +
			"volume and sends (or dB, as -6dB or -infdB), -1..1 for pan, true/false for switches, BPM\n" +
			"for tempo. Points at the same time make a step. The envelope's default value (before the\n" +
			"first point) is kept. POINTS.json is a list of {\"time\", \"value\"}, or {\"points\": [...]}\n" +
			"as automation show --json prints it. Choice parameters need --schema or --unverified, as\n" +
			"in device set.",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			pts, err := pf.points(g)
			if err != nil {
				return err
			}
			opt := ops.AutomationOptions{ParamOptions: ops.ParamOptions{Unverified: unverified}}
			if schemaPath != "" {
				sch, err := schema.Load(schemaPath)
				if err != nil {
					return err
				}
				opt.Schema = sch
			}
			return g.edit(args[0], &fs, ops.SetEnvelope(args[1], devSet, args[2], pts, opt))
		},
	}
	set.Flags().StringVar(&pf.list, "points", "", "points as TIME=VALUE,TIME=VALUE")
	set.Flags().StringVar(&pf.file, "file", "", "points from a JSON file (- for stdin)")
	set.Flags().StringVar(&devSet, "device", "", "a device on the track (index, id:N or name)")
	set.Flags().StringVar(&schemaPath, "schema", "", "schema inferred from your sets, for choice parameters")
	set.Flags().BoolVar(&unverified, "unverified", false, "accept choice values the schema cannot confirm")
	fs.add(set)
	var fr editFlags
	var devRm string
	rm := &cobra.Command{
		Use:   "rm SET.als TRACK PARAM",
		Short: "Remove a parameter's automation (tempo keeps an empty envelope, as Live requires)",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fr, ops.RemoveEnvelope(args[1], devRm, args[2]))
		},
	}
	rm.Flags().StringVar(&devRm, "device", "", "a device on the track (index, id:N or name)")
	fr.add(rm)
	c.AddCommand(list, show, set, rm)
	return c
}
