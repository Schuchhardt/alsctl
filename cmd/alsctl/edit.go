package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
)

// editFlags are shared by every command that changes a set.
type editFlags struct {
	out     string
	inPlace bool
	dryRun  bool
	force   bool
}

func (f *editFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&f.out, "out", "o", "", "write the edited set here")
	cmd.Flags().BoolVar(&f.inPlace, "in-place", false, "overwrite the set (a timestamped backup is kept in .alsctl/backups)")
	cmd.Flags().BoolVarP(&f.dryRun, "dry-run", "n", false, "show what would change and write nothing")
	cmd.Flags().BoolVar(&f.force, "force", false, "write even while Live is running")
}

type editResult struct {
	Path     string   `json:"path"`
	Written  string   `json:"written,omitempty"`
	Backup   string   `json:"backup,omitempty"`
	DryRun   bool     `json:"dry_run,omitempty"`
	Changes  []string `json:"changes"`
	Warnings []string `json:"warnings,omitempty"`
}

var errNoTarget = errors.New("say where to write: -o OUT.als, --in-place, or --dry-run")

// edit opens path, applies the operations under ops.Check and writes the
// result as the flags say. Nothing is written when any operation fails.
func (g *globals) edit(path string, f *editFlags, list ...ops.Op) error {
	if !f.dryRun && f.out == "" && !f.inPlace {
		return errNoTarget
	}
	if f.out != "" && f.inPlace {
		return errors.New("use either -o or --in-place")
	}
	s, err := als.Open(path)
	if err != nil {
		return err
	}
	res := editResult{Path: path, DryRun: f.dryRun, Changes: []string{}}
	for _, op := range list {
		r, err := ops.Check(s, op)
		if err != nil {
			return err
		}
		res.Changes = append(res.Changes, r.Changes...)
		res.Warnings = append(res.Warnings, r.Warnings...)
	}
	if !f.dryRun {
		opt := als.SaveOptions{Path: f.out}
		opt.Force = f.force
		w, err := s.Save(opt)
		if err != nil {
			return err
		}
		res.Written, res.Backup = w.Path, w.Backup
	}
	return g.emit(res, func(w io.Writer) {
		for _, c := range res.Changes {
			fmt.Fprintln(w, c)
		}
		for _, x := range res.Warnings {
			fmt.Fprintln(w, "warning:", x)
		}
		switch {
		case res.DryRun:
			fmt.Fprintln(w, "(dry run: nothing written)")
		default:
			fmt.Fprintln(w, "wrote", res.Written)
			if res.Backup != "" {
				fmt.Fprintln(w, "backup", res.Backup)
			}
		}
	})
}

func parseFloat(what, s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) {
		return 0, fmt.Errorf("%s %q is not a number", what, s)
	}
	return v, nil
}

// ---- tempo / timesig ----

func tempoCmd(g *globals) *cobra.Command {
	var f editFlags
	cmd := &cobra.Command{
		Use:   "tempo SET.als [BPM]",
		Short: "Show or set the song tempo",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				s, err := als.Open(args[0])
				if err != nil {
					return err
				}
				bpm, _ := s.Tempo()
				return g.emit(map[string]float64{"tempo": bpm}, func(w io.Writer) { fmt.Fprintln(w, strconv.FormatFloat(bpm, 'f', -1, 64)) })
			}
			bpm, err := parseFloat("tempo", args[1])
			if err != nil {
				return err
			}
			return g.edit(args[0], &f, ops.SetTempo(bpm))
		},
	}
	f.add(cmd)
	return cmd
}

func timesigCmd(g *globals) *cobra.Command {
	var f editFlags
	var unverified bool
	cmd := &cobra.Command{
		Use:   "timesig SET.als [N/D]",
		Short: "Show or set the song time signature",
		Long: "Only 4/4 has been seen in sets Live wrote. Other signatures use an inferred\n" +
			"encoding and need --unverified; open the result in Live to check it.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				s, err := als.Open(args[0])
				if err != nil {
					return err
				}
				n, d, _ := s.TimeSignature()
				return g.emit(map[string]int{"numerator": n, "denominator": d}, func(w io.Writer) { fmt.Fprintf(w, "%d/%d\n", n, d) })
			}
			n, d, err := ops.ParseTimeSignature(args[1])
			if err != nil {
				return err
			}
			return g.edit(args[0], &f, ops.SetTimeSignature(n, d, unverified))
		},
	}
	f.add(cmd)
	cmd.Flags().BoolVar(&unverified, "unverified", false, "accept the inferred encoding for signatures other than 4/4")
	return cmd
}

// ---- locators ----

func locatorCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "locator",
		Aliases: []string{"locators"},
		Short:   "List, add, rename, move and remove arrangement locators",
	}
	list := &cobra.Command{
		Use:   "list SET.als",
		Short: "List locators (time in beats)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			locs := s.Locators()
			if locs == nil {
				locs = []als.Locator{}
			}
			return g.emit(locs, func(w io.Writer) {
				for _, l := range locs {
					fmt.Fprintf(w, "id:%-4d %10s  %s\n", l.ID, strconv.FormatFloat(l.Time, 'f', -1, 64), l.Name)
				}
			})
		},
	}
	var fa, fr, fm, fd editFlags
	add := &cobra.Command{
		Use: "add SET.als BEATS NAME", Short: "Add a locator", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := parseFloat("time", args[1])
			if err != nil {
				return err
			}
			return g.edit(args[0], &fa, ops.AddLocator(t, args[2]))
		},
	}
	rename := &cobra.Command{
		Use: "rename SET.als LOCATOR NAME", Short: "Rename a locator (by name or id:N)", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fr, ops.RenameLocator(args[1], args[2]))
		},
	}
	mv := &cobra.Command{
		Use: "move SET.als LOCATOR BEATS", Short: "Move a locator", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := parseFloat("time", args[2])
			if err != nil {
				return err
			}
			return g.edit(args[0], &fm, ops.MoveLocator(args[1], t))
		},
	}
	rm := &cobra.Command{
		Use: "rm SET.als LOCATOR", Short: "Remove a locator", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fd, ops.RemoveLocator(args[1]))
		},
	}
	fa.add(add)
	fr.add(rename)
	fm.add(mv)
	fd.add(rm)
	c.AddCommand(list, add, rename, mv, rm)
	return c
}

// ---- scenes ----

func sceneCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "scene",
		Aliases: []string{"scenes"},
		Short:   "List, add, remove and change scenes (slots follow on every track)",
	}
	list := &cobra.Command{
		Use: "list SET.als", Short: "List scenes", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			type scene struct {
				Index int      `json:"index"`
				Name  string   `json:"name"`
				Tempo *float64 `json:"tempo,omitempty"`
			}
			out := []scene{}
			for i, n := range s.Scenes() {
				sc := scene{Index: i}
				if c := n.Child("Name"); c != nil {
					sc.Name = c.Value()
				}
				if c := n.Child("IsTempoEnabled"); c != nil && c.Value() == "true" {
					if v, err := strconv.ParseFloat(n.Child("Tempo").Value(), 64); err == nil {
						sc.Tempo = &v
					}
				}
				out = append(out, sc)
			}
			return g.emit(out, func(w io.Writer) {
				for _, sc := range out {
					fmt.Fprintf(w, "%3d  %s", sc.Index, sc.Name)
					if sc.Tempo != nil {
						fmt.Fprintf(w, "  (%s BPM)", strconv.FormatFloat(*sc.Tempo, 'f', -1, 64))
					}
					fmt.Fprintln(w)
				}
			})
		},
	}
	var fa, fr, fs editFlags
	var at int
	var withClips bool
	var name, tempo string
	add := &cobra.Command{
		Use: "add SET.als NAME", Short: "Add a scene (--at INDEX, default last)", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fa, ops.AddScene(at, args[1]))
		},
	}
	add.Flags().IntVar(&at, "at", -1, "0-based position (default: append)")
	rm := &cobra.Command{
		Use: "rm SET.als SCENE", Short: "Remove a scene (by name or index) and its slots", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fr, ops.RemoveScene(args[1], withClips))
		},
	}
	rm.Flags().BoolVar(&withClips, "delete-clips", false, "also delete the clips in that scene's row")
	set := &cobra.Command{
		Use: "set SET.als SCENE", Short: "Rename a scene or set its tempo", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var ch ops.SceneChange
			if cmd.Flags().Changed("name") {
				ch.Name = &name
			}
			if tempo != "" {
				v := math.NaN()
				if tempo != "off" {
					var err error
					if v, err = parseFloat("tempo", tempo); err != nil {
						return err
					}
				}
				ch.Tempo = &v
			}
			if ch.Name == nil && ch.Tempo == nil {
				return errors.New("nothing to change: use --name or --tempo")
			}
			return g.edit(args[0], &fs, ops.SetScene(args[1], ch))
		},
	}
	set.Flags().StringVar(&name, "name", "", "new name")
	set.Flags().StringVar(&tempo, "tempo", "", "scene tempo in BPM, or off")
	fa.add(add)
	fr.add(rm)
	fs.add(set)
	c.AddCommand(list, add, rm, set)
	return c
}

// ---- tracks ----

func trackCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "track",
		Short: "Rename, color, duplicate, remove, group and ungroup tracks",
		Long: "TRACK is an exact name, id:N (the track's Id) or a 0-based index, as `alsctl inspect`\n" +
			"lists them. An ambiguous name is refused.",
	}
	var f1, f2, f3, f4, f5, f6 editFlags
	var dupName string
	rename := &cobra.Command{
		Use: "rename SET.als TRACK NAME", Short: "Rename a track", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &f1, ops.RenameTrack(args[1], args[2]))
		},
	}
	color := &cobra.Command{
		Use: "color SET.als TRACK INDEX", Short: "Set a track's color (0..69)", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := strconv.Atoi(args[2])
			if err != nil {
				return fmt.Errorf("color %q is not an integer", args[2])
			}
			return g.edit(args[0], &f2, ops.SetTrackColor(args[1], n))
		},
	}
	dup := &cobra.Command{
		Use: "dup SET.als TRACK", Short: "Duplicate an audio or MIDI track after itself", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &f3, ops.DuplicateTrack(args[1], dupName))
		},
	}
	dup.Flags().StringVar(&dupName, "name", "", "name of the copy (default: same name)")
	rm := &cobra.Command{
		Use: "rm SET.als TRACK", Short: "Remove a track nothing refers to", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &f4, ops.RemoveTrack(args[1]))
		},
	}
	group := &cobra.Command{
		Use: "group SET.als TRACK GROUP", Short: "Move a track to the end of a group", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &f5, ops.GroupTrack(args[1], args[2]))
		},
	}
	ungroup := &cobra.Command{
		Use: "ungroup SET.als TRACK", Short: "Move a track out of its group", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &f6, ops.UngroupTrack(args[1]))
		},
	}
	for i, x := range []*cobra.Command{rename, color, dup, rm, group, ungroup} {
		[]*editFlags{&f1, &f2, &f3, &f4, &f5, &f6}[i].add(x)
	}
	c.AddCommand(trackAddCmd(g), rename, color, dup, rm, group, ungroup)
	return c
}

// ---- mixer / routing ----

func mixerCmd(g *globals) *cobra.Command {
	var f editFlags
	var volume, pan string
	var mute, unmute bool
	var sends []string
	cmd := &cobra.Command{
		Use:   "mixer SET.als TRACK",
		Short: "Show or set a track's volume, pan, mute and sends",
		Long: "Volume and sends are in dB (-inf allowed; limits come from each fader's range).\n" +
			"--send takes RETURN=DB, RETURN being the return track's name or 0-based return index.\n" +
			"Solo is not offered: where Live stores it has not been confirmed.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var ch ops.MixerChange
			if volume != "" {
				v, err := parseFloat("volume", volume)
				if err != nil {
					return err
				}
				ch.VolumeDB = &v
			}
			if pan != "" {
				v, err := parseFloat("pan", pan)
				if err != nil {
					return err
				}
				ch.Pan = &v
			}
			if mute && unmute {
				return errors.New("--mute and --unmute together")
			}
			if mute || unmute {
				ch.Mute = &mute
			}
			for _, sd := range sends {
				i := strings.LastIndex(sd, "=")
				if i <= 0 {
					return fmt.Errorf("--send %q: use RETURN=DB", sd)
				}
				v, err := parseFloat("send", sd[i+1:])
				if err != nil {
					return err
				}
				if ch.SendsDB == nil {
					ch.SendsDB = map[string]float64{}
				}
				ch.SendsDB[sd[:i]] = v
			}
			if ch.VolumeDB == nil && ch.Pan == nil && ch.Mute == nil && ch.SendsDB == nil {
				s, err := als.Open(args[0])
				if err != nil {
					return err
				}
				st, err := ops.ReadMixer(s, args[1])
				if err != nil {
					return err
				}
				return g.emit(st, func(w io.Writer) {
					fmt.Fprintf(w, "%s: volume %s, pan %s, mute %v, output %s\n", st.Track, db(st.VolumeDB), strconv.FormatFloat(st.Pan, 'f', -1, 64), st.Mute, st.Output)
					if st.Input != "" {
						fmt.Fprintf(w, "  input %s\n", st.Input)
					}
					for r, v := range st.SendsDB {
						fmt.Fprintf(w, "  send %s %s\n", r, db(v))
					}
				})
			}
			return g.edit(args[0], &f, ops.SetMixer(args[1], ch))
		},
	}
	f.add(cmd)
	cmd.Flags().StringVar(&volume, "volume", "", "volume in dB (e.g. -6, 0, -inf)")
	cmd.Flags().StringVar(&pan, "pan", "", "pan from -1 (left) to 1 (right)")
	cmd.Flags().BoolVar(&mute, "mute", false, "turn the track activator off")
	cmd.Flags().BoolVar(&unmute, "unmute", false, "turn the track activator on")
	cmd.Flags().StringArrayVar(&sends, "send", nil, "send level, RETURN=DB (repeatable)")
	return cmd
}

func db(v float64) string {
	if v < -69.99 {
		return "-inf dB"
	}
	return fmt.Sprintf("%+.2f dB", v)
}

func routingCmd(g *globals) *cobra.Command {
	var f editFlags
	var output, input string
	cmd := &cobra.Command{
		Use:   "routing SET.als TRACK",
		Short: "Set a track's audio output or an audio track's input",
		Long: "--output main|group|none (none = sends only).\n" +
			"--input none|ext:1/2|ext:N|track:TRACK (another track's output, post mixer).\n" +
			"These are the routings seen in sets Live wrote; others need Live.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var list []ops.Op
			if output != "" {
				list = append(list, ops.SetOutput(args[1], output))
			}
			if input != "" {
				list = append(list, ops.SetAudioInput(args[1], input))
			}
			if len(list) == 0 {
				return errors.New("nothing to change: use --output or --input (alsctl mixer shows the routing)")
			}
			return g.edit(args[0], &f, list...)
		},
	}
	f.add(cmd)
	cmd.Flags().StringVar(&output, "output", "", "main, group or none")
	cmd.Flags().StringVar(&input, "input", "", "none, ext:1/2, ext:N or track:TRACK")
	return cmd
}
