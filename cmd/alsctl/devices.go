package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
	"github.com/Schuchhardt/alsctl/pkg/schema"
	"github.com/Schuchhardt/alsctl/pkg/templates"
)

// ---- templates ----

func templatesCmd(g *globals) *cobra.Command {
	var dir string
	c := &cobra.Command{
		Use:     "templates",
		Aliases: []string{"template"},
		Short:   "Import, list and remove track and device templates taken from your own sets",
		Long: "Templates are track and device subtrees exactly as Live saved them, kept in a local\n" +
			"folder (" + templates.Dir() + ", or $ALSCTL_TEMPLATES) and never\n" +
			"shared: they can hold presets and sample paths. alsctl adds tracks and devices by\n" +
			"cloning them, never by writing device XML.",
	}
	c.PersistentFlags().StringVar(&dir, "dir", "", "template folder (default "+templates.Dir()+")")
	folder := func() string {
		if dir != "" {
			return dir
		}
		return templates.Dir()
	}
	var opt templates.ExtractOptions
	var tracksOnly, devicesOnly, overwrite bool
	var name string
	imp := &cobra.Command{
		Use:   "import FILE...",
		Short: "Import templates from .als sets (--track NAME or --all) or .adv device presets",
		Long: "From a set, each selected audio or MIDI track becomes a track template and every device\n" +
			"on its chain a device template named \"TRACK - DEVICE\"; return, group and main tracks\n" +
			"give device templates only. An .adv preset gives one device template named after the\n" +
			"file. .adg rack presets are not supported yet: import the rack from a set that uses it.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opt.NoTracks, opt.NoDevices = devicesOnly, tracksOnly
			type saved struct {
				Name     string `json:"name"`
				Kind     string `json:"kind"`
				Tag      string `json:"tag"`
				Category string `json:"category,omitempty"`
				File     string `json:"file"`
			}
			out := struct {
				Saved    []saved  `json:"saved"`
				Warnings []string `json:"warnings,omitempty"`
			}{Saved: []saved{}}
			var all []templates.Template
			for _, a := range args {
				got, warns, err := templates.Extract(a, opt)
				if err != nil {
					return err
				}
				all = append(all, got...)
				out.Warnings = append(out.Warnings, warns...)
			}
			if name != "" {
				if len(all) != 1 {
					return fmt.Errorf("--name needs exactly one template; this import gives %d", len(all))
				}
				all[0].Name = name
			}
			for _, t := range all {
				f, err := templates.Save(folder(), t, overwrite)
				if err != nil {
					return err
				}
				out.Saved = append(out.Saved, saved{t.Name, t.Kind, t.Tag, t.Category, f})
			}
			return g.emit(out, func(w io.Writer) {
				for _, s := range out.Saved {
					fmt.Fprintf(w, "%-6s %-13s %-22s %s\n", s.Kind, s.Category, s.Tag, s.Name)
				}
				for _, x := range out.Warnings {
					fmt.Fprintln(w, "warning:", x)
				}
				fmt.Fprintf(w, "%d templates in %s\n", len(out.Saved), folder())
			})
		},
	}
	imp.Flags().StringArrayVar(&opt.Tracks, "track", nil, "track to import from a set, by name or 0-based index (repeatable)")
	imp.Flags().BoolVar(&opt.All, "all", false, "import every track of a set")
	imp.Flags().BoolVar(&tracksOnly, "tracks-only", false, "only track templates")
	imp.Flags().BoolVar(&devicesOnly, "devices-only", false, "only device templates")
	imp.Flags().BoolVar(&overwrite, "overwrite", false, "replace templates with the same name")
	imp.Flags().StringVar(&name, "name", "", "name for the template (when the import gives exactly one)")

	var kind string
	list := &cobra.Command{
		Use: "list", Short: "List templates", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			all, err := templates.List(folder())
			if err != nil {
				return err
			}
			out := []templates.Template{}
			for _, t := range all {
				if kind == "" || t.Kind == kind {
					out = append(out, t)
				}
			}
			return g.emit(out, func(w io.Writer) {
				for _, t := range out {
					fmt.Fprintf(w, "%-6s %-13s %-22s %-12s %s\n", t.Kind, t.Category, t.Tag, t.Live, t.Name)
				}
				if len(out) == 0 {
					fmt.Fprintf(w, "no templates in %s (alsctl templates import)\n", folder())
				}
			})
		},
	}
	list.Flags().StringVar(&kind, "kind", "", "track or device")
	show := &cobra.Command{
		Use: "show NAME", Short: "Show a template's provenance", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := templates.Find(folder(), args[0])
			if err != nil {
				return err
			}
			return g.emit(t, func(w io.Writer) {
				fmt.Fprintf(w, "%s (%s %s", t.Name, t.Kind, t.Tag)
				if t.Category != "" {
					fmt.Fprintf(w, ", %s", t.Category)
				}
				fmt.Fprintf(w, ")\n  from     %s\n  sha256   %s\n  at       %s\n  live     %s (%s)\n  imported %s\n  file     %s\n",
					t.Source, t.SourceSHA256, t.SourcePath, t.Live, t.Creator, t.Imported, t.File)
			})
		},
	}
	rm := &cobra.Command{
		Use: "rm NAME", Short: "Delete a template", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := templates.Find(folder(), args[0])
			if err != nil {
				return err
			}
			if err := os.Remove(t.File); err != nil {
				return err
			}
			return g.emit(map[string]string{"removed": t.File}, func(w io.Writer) { fmt.Fprintln(w, "removed", t.File) })
		},
	}
	c.AddCommand(imp, list, show, rm)
	return c
}

func templateFlag(cmd *cobra.Command, dir *string) {
	cmd.Flags().StringVar(dir, "templates", "", "template folder (default "+templates.Dir()+")")
}

func findTemplate(dir, name string) (templates.Template, error) {
	if dir == "" {
		dir = templates.Dir()
	}
	return templates.Find(dir, name)
}

// ---- devices ----

func deviceCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:     "device",
		Aliases: []string{"devices"},
		Short:   "List, add, remove and set devices on a track's chain",
		Long: "TRACK is selected as in `alsctl track` (or main for the main track). DEVICE is an index on\n" +
			"the track's own chain, id:N, or its name as `alsctl device list` shows it. Devices inside\n" +
			"racks are not reached yet.",
	}
	list := &cobra.Command{
		Use: "list SET.als TRACK", Short: "List a track's devices", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			ds, err := ops.ListDevices(s, args[1])
			if err != nil {
				return err
			}
			return g.emit(ds, func(w io.Writer) {
				for _, d := range ds {
					on := ""
					if !d.On {
						on = " (off)"
					}
					fmt.Fprintf(w, "%2d  id:%-3d %-13s %-22s %s%s\n", d.Index, d.ID, d.Category, d.Tag, d.Name, on)
				}
			})
		},
	}
	params := &cobra.Command{
		Use: "params SET.als TRACK DEVICE", Short: "List a device's parameters with values and ranges", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			ps, err := ops.DeviceParams(s, args[1], args[2])
			if err != nil {
				return err
			}
			if ps == nil {
				ps = []ops.Param{}
			}
			return g.emit(ps, func(w io.Writer) {
				for _, p := range ps {
					rng := ""
					if p.Min != nil {
						rng = fmt.Sprintf("%v..%v", *p.Min, *p.Max)
					}
					flags := ""
					if p.Plugin {
						flags += " plug-in"
					}
					if p.Automated {
						flags += " automated"
					}
					fmt.Fprintf(w, "%-40s %-5s %-14s %-24s%s\n", p.Name, p.Kind, p.Value, rng, flags)
				}
			})
		},
	}
	var fs editFlags
	var schemaPath string
	var unverified bool
	set := &cobra.Command{
		Use:   "set SET.als TRACK DEVICE NAME=VALUE...",
		Short: "Set device parameters by name",
		Long: "Names are those `alsctl device params` lists. Values are checked against each\n" +
			"parameter's range; on/off parameters take true or false. Integer parameters without a\n" +
			"range (modes, choices) need --schema, a schema inferred from your sets (alsctl schema\n" +
			"infer), to know the values Live uses, or --unverified.",
		Args: cobra.MinimumNArgs(4),
		RunE: func(cmd *cobra.Command, args []string) error {
			vals := map[string]string{}
			for _, kv := range args[3:] {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || k == "" {
					return fmt.Errorf("%q: use NAME=VALUE", kv)
				}
				vals[k] = v
			}
			opt := ops.ParamOptions{Unverified: unverified}
			if schemaPath != "" {
				sch, err := schema.Load(schemaPath)
				if err != nil {
					return err
				}
				opt.Schema = sch
			}
			return g.edit(args[0], &fs, ops.SetDeviceParams(args[1], args[2], vals, opt))
		},
	}
	fs.add(set)
	set.Flags().StringVar(&schemaPath, "schema", "", "schema inferred from your sets, for the values of mode parameters")
	set.Flags().BoolVar(&unverified, "unverified", false, "accept values that cannot be checked")

	var fa editFlags
	var tdir, category string
	var at int
	var addUnverified bool
	add := &cobra.Command{
		Use:   "add SET.als TRACK TEMPLATE",
		Short: "Add a device from a template",
		Long: "The device goes where its category belongs (MIDI effects, then the instrument, then\n" +
			"audio effects) unless --at says otherwise. Plug-in devices need --unverified: Live\n" +
			"crashed restoring a plug-in device built offline.",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := findTemplate(tdir, args[2])
			if err != nil {
				return err
			}
			return g.edit(args[0], &fa, ops.AddDevice(args[1], t, ops.AddDeviceOptions{At: at, Category: category, Unverified: addUnverified}))
		},
	}
	fa.add(add)
	templateFlag(add, &tdir)
	add.Flags().IntVar(&at, "at", -1, "0-based position in the chain")
	add.Flags().StringVar(&category, "category", "", "midi_effect, instrument or audio_effect, when the template does not know")
	add.Flags().BoolVar(&addUnverified, "unverified", false, "allow plug-in devices")

	var fr editFlags
	var delAuto bool
	rm := &cobra.Command{
		Use: "rm SET.als TRACK DEVICE", Short: "Remove a device", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return g.edit(args[0], &fr, ops.RemoveDevice(args[1], args[2], delAuto))
		},
	}
	fr.add(rm)
	rm.Flags().BoolVar(&delAuto, "delete-automation", false, "also remove automation envelopes of its parameters")

	var fp editFlags
	preset := &cobra.Command{
		Use:   "preset SET.als TRACK DEVICE FILE.fxp",
		Short: "Load a VST2 program (.fxp) into a plug-in device",
		Long: "Replaces the plug-in's stored state with the .fxp's chunk. The .fxp must be for the\n" +
			"same plug-in. Parameters configured on the device in Live keep their values from the\n" +
			"set, and Live applies them over the preset.",
		Args: cobra.ExactArgs(4),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := os.ReadFile(args[3])
			if err != nil {
				return err
			}
			f, err := ops.ParseFXP(b)
			if err != nil {
				return fmt.Errorf("%s: %w", args[3], err)
			}
			return g.edit(args[0], &fp, ops.SetVst2Preset(args[1], args[2], f))
		},
	}
	fp.add(preset)
	c.AddCommand(list, params, set, add, rm, preset)
	return c
}

func trackAddCmd(g *globals) *cobra.Command {
	var f editFlags
	var tdir, name string
	var at int
	cmd := &cobra.Command{
		Use:   "add SET.als TEMPLATE",
		Short: "Add a track from a template",
		Long: "The track is cloned from the template and fitted to this set: ungrouped, routed to the\n" +
			"main bus unless it was sends-only, one send per return track, one clip slot per scene.\n" +
			"Inputs and side-chains that named tracks of the template's set are cleared.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := findTemplate(tdir, args[1])
			if err != nil {
				return err
			}
			if t.Kind != templates.KindTrack {
				return errors.New("that is a device template: use alsctl device add")
			}
			return g.edit(args[0], &f, ops.AddTrack(t, ops.AddTrackOptions{At: at, Name: name}))
		},
	}
	f.add(cmd)
	templateFlag(cmd, &tdir)
	cmd.Flags().IntVar(&at, "at", -1, "0-based track position (default: after the last track that is not a return)")
	cmd.Flags().StringVar(&name, "name", "", "track name (default: the template's)")
	return cmd
}
