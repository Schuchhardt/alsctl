// Command alsctl inspects, validates and (in later milestones) edits Ableton
// Live sets without opening Live.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/internal/container"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

var version = "dev" // set by the release build

// exitError carries a process exit code without printing an extra message.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit %d", e.code) }

func main() {
	err := newRoot(os.Stdout, os.Stderr).Execute()
	var ee exitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		os.Exit(ee.code)
	default:
		fmt.Fprintln(os.Stderr, "alsctl:", err)
		os.Exit(2)
	}
}

type globals struct {
	json bool
	out  io.Writer
}

func newRoot(stdout, stderr io.Writer) *cobra.Command {
	g := &globals{out: stdout}
	root := &cobra.Command{
		Use:           "alsctl",
		Short:         "Inspect and edit Ableton Live sets (.als) safely, without opening Live",
		Long:          "alsctl reads and edits Live sets offline: lossless round trip, atomic writes with backups,\nand validation of the ids and references that make Live refuse or crash on a set.\n\nalsctl is not affiliated with or endorsed by Ableton AG.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().BoolVar(&g.json, "json", false, "print machine-readable JSON")
	root.AddCommand(inspectCmd(g), validateCmd(g), debugCmd(g))
	return root
}

func (g *globals) emit(v any, text func(w io.Writer)) error {
	if g.json {
		enc := json.NewEncoder(g.out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text(g.out)
	return nil
}

// ---- inspect ----

type trackSummary struct {
	Index    int    `json:"index"`
	Kind     string `json:"kind"`
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	GroupID  int64  `json:"group_id"`
	Output   string `json:"output,omitempty"`
	Devices  int    `json:"devices"`
	Clips    int    `json:"arrangement_clips"`
	Sessions int    `json:"session_clips"`
}

type inspectResult struct {
	Path          string         `json:"path"`
	Version       als.Version    `json:"version"`
	Origin        string         `json:"writer"`
	XMLBytes      int            `json:"xml_bytes"`
	Tempo         float64        `json:"tempo,omitempty"`
	TimeSignature string         `json:"time_signature,omitempty"`
	Scenes        int            `json:"scenes"`
	Locators      []als.Locator  `json:"locators"`
	Tracks        []trackSummary `json:"tracks"`
	Counts        map[string]int `json:"counts"`
}

func inspectCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect FILE.als",
		Short: "Summarize a set: version, tempo, tracks, scenes, locators",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := als.Open(args[0])
			if err != nil {
				return err
			}
			r := inspectResult{Path: args[0], Version: s.Version, Origin: string(s.Info.Origin), XMLBytes: s.Info.XMLSize,
				Scenes: len(s.Scenes()), Locators: s.Locators(), Counts: map[string]int{}}
			if t, ok := s.Tempo(); ok {
				r.Tempo = t
			}
			if n, d, ok := s.TimeSignature(); ok {
				r.TimeSignature = fmt.Sprintf("%d/%d", n, d)
			}
			for _, t := range s.Tracks() {
				ts := trackSummary{Index: t.Index, Kind: t.Kind(), ID: t.ID(), Name: t.Name(), GroupID: t.GroupID(),
					Output: t.OutputRouting(), Devices: len(t.Devices()), Clips: len(t.ArrangementClips())}
				for _, slot := range t.ClipSlots() {
					if v := slot.Find("ClipSlot/Value"); v != nil && len(v.Children) > 0 {
						ts.Sessions++
					}
				}
				r.Tracks = append(r.Tracks, ts)
				r.Counts[t.Kind()]++
				r.Counts["arrangement_clips"] += ts.Clips
				r.Counts["session_clips"] += ts.Sessions
			}
			s.Doc.Root.Walk(func(n *xmltree.Node) bool {
				if n.Name == "MidiNoteEvent" {
					r.Counts["midi_notes"]++
				}
				return true
			})
			return g.emit(r, func(w io.Writer) {
				fmt.Fprintf(w, "%s\n  %s (schema %s/%s), written by %s\n", r.Path, r.Version.Creator, r.Version.MajorVersion, r.Version.MinorVersion, r.Origin)
				if r.Tempo > 0 {
					fmt.Fprintf(w, "  tempo %g BPM, %s\n", r.Tempo, r.TimeSignature)
				}
				fmt.Fprintf(w, "  %d tracks, %d scenes, %d locators, %d arrangement clips, %d session clips, %d MIDI notes\n\n",
					len(r.Tracks), r.Scenes, len(r.Locators), r.Counts["arrangement_clips"], r.Counts["session_clips"], r.Counts["midi_notes"])
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				fmt.Fprintln(tw, "#\tKIND\tID\tNAME\tGROUP\tOUTPUT\tDEVICES\tCLIPS")
				for _, t := range r.Tracks {
					grp := "-"
					if t.GroupID != -1 {
						grp = fmt.Sprint(t.GroupID)
					}
					fmt.Fprintf(tw, "%d\t%s\t%d\t%s\t%s\t%s\t%d\t%d\n", t.Index, strings.TrimSuffix(t.Kind, "Track"), t.ID, t.Name, grp, t.Output, t.Devices, t.Clips)
				}
				tw.Flush()
				if len(r.Locators) > 0 {
					fmt.Fprintln(w, "\nlocators:")
					for _, l := range r.Locators {
						fmt.Fprintf(w, "  %8g  %s\n", l.Time, l.Name)
					}
				}
			})
		},
	}
}

// ---- validate ----

type validateResult struct {
	Path     string             `json:"path"`
	Error    string             `json:"error,omitempty"`
	Counts   map[string]int     `json:"counts,omitempty"`
	Findings []validate.Finding `json:"findings"`
}

func validateCmd(g *globals) *cobra.Command {
	var opt validate.Options
	var failOn string
	cmd := &cobra.Command{
		Use:   "validate FILE.als [FILE.als ...]",
		Short: "Check ids, references, routing, slots and envelopes; exit 1 on problems",
		Long: "Checks the structural rules that make Live refuse to load a set or crash on it.\n" +
			"Exit status: 0 when nothing at or above --fail-on was found, 1 otherwise, 2 on errors.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			threshold, err := parseSeverity(failOn)
			if err != nil {
				return err
			}
			var results []validateResult
			failed := false
			for _, p := range args {
				res := validateResult{Path: p}
				s, err := als.Open(p)
				if err != nil {
					res.Error = err.Error()
					failed = true
				} else {
					rep := validate.Run(s, opt)
					res.Findings, res.Counts = rep.Findings, rep.Count()
					if rep.Worst() >= threshold {
						failed = true
					}
				}
				results = append(results, res)
			}
			err = g.emit(results, func(w io.Writer) {
				for _, r := range results {
					if r.Error != "" {
						fmt.Fprintf(w, "%s: ERROR %s\n", r.Path, r.Error)
						continue
					}
					if len(r.Findings) == 0 {
						fmt.Fprintf(w, "%s: ok\n", r.Path)
						continue
					}
					fmt.Fprintf(w, "%s: %v\n", r.Path, r.Counts)
					for _, f := range r.Findings {
						fmt.Fprintf(w, "  %-8s %-32s %s\n", f.Severity, f.Code, f.Message)
					}
				}
			})
			if err != nil {
				return err
			}
			if failed {
				return exitError{1}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opt.CheckFiles, "check-files", false, "also report sample paths that do not exist on this machine")
	cmd.Flags().StringVar(&failOn, "fail-on", "high", "lowest severity that makes the exit status 1 (info, low, medium, high, critical)")
	return cmd
}

func parseSeverity(s string) (validate.Severity, error) {
	for sev := validate.Info; sev <= validate.Critical; sev++ {
		if sev.String() == s {
			return sev, nil
		}
	}
	return 0, fmt.Errorf("unknown severity %q", s)
}

// ---- debug ----

func debugCmd(g *globals) *cobra.Command {
	d := &cobra.Command{Use: "debug", Short: "Developer tools", Hidden: false}
	d.AddCommand(&cobra.Command{
		Use:   "roundtrip FILE...",
		Short: "Parse and re-serialize each file in memory and report whether the XML is byte-identical",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			type rt struct {
				Path      string `json:"path"`
				Identical bool   `json:"identical"`
				FirstDiff int    `json:"first_diff,omitempty"`
				Error     string `json:"error,omitempty"`
			}
			var out []rt
			bad := false
			for _, p := range args {
				r := rt{Path: p}
				xml, _, err := container.Read(p)
				if err == nil {
					var doc *xmltree.Document
					if doc, err = xmltree.Parse(xml); err == nil {
						b := doc.Bytes()
						r.Identical = bytes.Equal(b, xml)
						if !r.Identical {
							i := 0
							for i < len(b) && i < len(xml) && b[i] == xml[i] {
								i++
							}
							r.FirstDiff = i
						}
					}
				}
				if err != nil {
					r.Error = err.Error()
				}
				if !r.Identical {
					bad = true
				}
				out = append(out, r)
			}
			if err := g.emit(out, func(w io.Writer) {
				for _, r := range out {
					switch {
					case r.Error != "":
						fmt.Fprintf(w, "ERROR      %s: %s\n", r.Path, r.Error)
					case r.Identical:
						fmt.Fprintf(w, "identical  %s\n", r.Path)
					default:
						fmt.Fprintf(w, "DIFFERS    %s (first difference at byte %d)\n", r.Path, r.FirstDiff)
					}
				}
			}); err != nil {
				return err
			}
			if bad {
				return exitError{1}
			}
			return nil
		},
	})
	return d
}
