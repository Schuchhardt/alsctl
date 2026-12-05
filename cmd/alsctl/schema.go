package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/internal/container"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/schema"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

func schemaCmd(g *globals) *cobra.Command {
	s := &cobra.Command{
		Use:   "schema",
		Short: "Infer, compare and check the structure of Live sets per Live version",
	}
	s.AddCommand(schemaInferCmd(g), schemaDiffCmd(g), schemaCheckCmd(g), schemaShowCmd(g))
	return s
}

// collectSets expands files and folders into .als paths, sorted.
func collectSets(args []string) ([]string, error) {
	var out []string
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			out = append(out, a)
			continue
		}
		err = filepath.WalkDir(a, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "Backup" || d.Name() == ".alsctl") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".als") {
				out = append(out, p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

type inferSummary struct {
	Version  string `json:"version"`
	Creator  string `json:"creator"`
	Sets     int    `json:"sets"`
	Elements int    `json:"elements"`
	File     string `json:"file,omitempty"`
}

func schemaInferCmd(g *globals) *cobra.Command {
	var out string
	var public, anyWriter bool
	cmd := &cobra.Command{
		Use:   "infer PATH...",
		Short: "Infer one schema per Live version from sets (files or folders)",
		Long: "Reads every .als under the given paths (Backup folders skipped), groups them by the\n" +
			"Live version in the root <Ableton> element and writes one schema per version,\n" +
			"live-<minor>.json, to --out. Only sets Live itself saved are used (judged by the gzip\n" +
			"header), so quirks of other tools do not become part of the schema; --any-writer\n" +
			"includes them. String values are never recorded; --public also drops occurrence counts.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := collectSets(args)
			if err != nil {
				return err
			}
			if len(paths) == 0 {
				return fmt.Errorf("no .als files found")
			}
			inferrers := map[string]*schema.Inferrer{}
			var skipped []string
			notLive := 0
			for _, p := range paths {
				set, err := als.Open(p)
				if err != nil {
					skipped = append(skipped, p+": "+err.Error())
					continue
				}
				if set.Info.Origin != container.OriginLive && !anyWriter {
					notLive++
					continue
				}
				v := schema.VersionOf(set)
				k := v.Major + "/" + v.Minor
				if inferrers[k] == nil {
					inferrers[k] = schema.NewInferrer(v)
				}
				if err := inferrers[k].Add(set); err != nil {
					return err
				}
			}
			keys := make([]string, 0, len(inferrers))
			for k := range inferrers {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var res []inferSummary
			for _, k := range keys {
				sc := inferrers[k].Schema()
				sum := inferSummary{Version: sc.Live.Minor, Creator: sc.Live.Creator, Sets: sc.Sets, Elements: len(sc.Elements)}
				if out != "" {
					if err := os.MkdirAll(out, 0o755); err != nil {
						return err
					}
					sum.File = filepath.Join(out, "live-"+sc.Live.Key()+".json")
					w := sc
					if public {
						w = sc.Public()
					}
					if err := w.Save(sum.File); err != nil {
						return err
					}
				}
				res = append(res, sum)
			}
			for _, s := range skipped {
				fmt.Fprintln(g.errOut, "skipped", s)
			}
			if notLive > 0 {
				fmt.Fprintf(g.errOut, "ignored %d sets not saved by Live (use --any-writer to include them)\n", notLive)
			}
			return g.emit(res, func(w io.Writer) {
				for _, r := range res {
					fmt.Fprintf(w, "Live %s (%s): %d sets, %d element tags", r.Version, r.Creator, r.Sets, r.Elements)
					if r.File != "" {
						fmt.Fprintf(w, " -> %s", r.File)
					}
					fmt.Fprintln(w)
				}
			})
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "folder for live-<version>.json (default: print a summary only)")
	cmd.Flags().BoolVar(&public, "public", false, "drop occurrence counts (for publishing)")
	cmd.Flags().BoolVar(&anyWriter, "any-writer", false, "also use sets written by other programs")
	return cmd
}

func schemaDiffCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "diff OLD.json NEW.json",
		Short: "Structural differences between two schemas (e.g. two Live versions)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := schema.Load(args[0])
			if err != nil {
				return err
			}
			b, err := schema.Load(args[1])
			if err != nil {
				return err
			}
			changes := schema.Diff(a, b)
			if changes == nil {
				changes = []schema.Change{}
			}
			return g.emit(changes, func(w io.Writer) {
				fmt.Fprintf(w, "Live %s -> %s: %d changes\n", a.Live.Minor, b.Live.Minor, len(changes))
				for _, c := range changes {
					fmt.Fprintln(w, " ", c)
				}
			})
		},
	}
}

func schemaCheckCmd(g *globals) *cobra.Command {
	var schemaPath, failOn string
	cmd := &cobra.Command{
		Use:   "check --schema FILE.json SET.als...",
		Short: "Report elements, children and values a schema has never seen",
		Long: "Compares sets with a schema inferred for their Live version. Findings are leads, not\n" +
			"proof: a schema only knows what its source sets contained. Severity is at most medium.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if schemaPath == "" {
				return fmt.Errorf("--schema is required")
			}
			sc, err := schema.Load(schemaPath)
			if err != nil {
				return err
			}
			threshold, err := parseSeverity(failOn)
			if err != nil {
				return err
			}
			var results []validateResult
			failed := false
			for _, p := range args {
				res := validateResult{Path: p}
				set, err := als.Open(p)
				if err != nil {
					res.Error, failed = err.Error(), true
				} else {
					rep := validate.Report{Findings: schema.Check(set, sc)}
					if rep.Findings == nil {
						rep.Findings = []validate.Finding{}
					}
					res.Findings, res.Counts = rep.Findings, rep.Count()
					if len(rep.Findings) > 0 && rep.Worst() >= threshold {
						failed = true
					}
				}
				results = append(results, res)
			}
			err = g.emit(results, func(w io.Writer) {
				for _, r := range results {
					switch {
					case r.Error != "":
						fmt.Fprintf(w, "%s: ERROR %s\n", r.Path, r.Error)
					case len(r.Findings) == 0:
						fmt.Fprintf(w, "%s: matches schema\n", r.Path)
					default:
						fmt.Fprintf(w, "%s: %v\n", r.Path, r.Counts)
						for _, f := range r.Findings {
							fmt.Fprintf(w, "  %-8s %-24s %s  (%s)\n", f.Severity, f.Code, f.Message, f.Path)
						}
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
	cmd.Flags().StringVar(&schemaPath, "schema", "", "schema file from `alsctl schema infer`")
	cmd.Flags().StringVar(&failOn, "fail-on", "medium", "lowest severity that makes the exit status 1")
	return cmd
}

func schemaShowCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "show SCHEMA.json TAG",
		Short: "Show what a schema knows about one element tag",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, err := schema.Load(args[0])
			if err != nil {
				return err
			}
			e := sc.Elements[args[1]]
			if e == nil {
				return fmt.Errorf("no element %q in %s", args[1], args[0])
			}
			return g.emit(e, func(w io.Writer) {
				fmt.Fprintf(w, "<%s> in Live %s\n", args[1], sc.Live.Minor)
				names := make([]string, 0, len(e.Attrs))
				for n := range e.Attrs {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, n := range names {
					a := e.Attrs[n]
					fmt.Fprintf(w, "  @%s %s presence %.2f", n, a.Kind, a.Presence)
					if len(a.Enum) > 0 {
						fmt.Fprintf(w, " enum %v", a.Enum)
					}
					fmt.Fprintln(w)
				}
				for _, n := range e.Order {
					c := e.Children[n]
					desc := c.Shape
					switch c.Shape {
					case schema.ShapeScalar:
						desc += " " + c.Kind
					case schema.ShapeList:
						desc += " of " + c.Item
					case schema.ShapeParam:
						desc += " " + schema.NumericKind(c.Kind, c.Enum)
					}
					fmt.Fprintf(w, "  %-34s %-26s presence %.2f  count %d..%d\n", n, desc, c.Presence, c.Min, c.Max)
				}
			})
		},
	}
}
