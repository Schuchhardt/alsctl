package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/changeset"
	"github.com/Schuchhardt/alsctl/pkg/diff"
)

func printPlan(w io.Writer, p *changeset.Plan) {
	for _, st := range p.Steps {
		head := fmt.Sprintf("step %d  %s", st.Index, st.Op)
		if st.What != "" {
			head += "  " + st.What
		}
		fmt.Fprintln(w, head)
		for _, c := range st.Changes {
			fmt.Fprintln(w, "  "+c)
		}
		for _, x := range st.Warnings {
			fmt.Fprintln(w, "  warning: "+x)
		}
	}
	for _, x := range p.Warnings {
		fmt.Fprintln(w, "warning:", x)
	}
	fmt.Fprintf(w, "\n%d differences in the set:\n", len(p.Diff))
	printDiff(w, p.Diff)
}

// printDiff prints changes grouped by scope, scopes in order of first
// appearance.
func printDiff(w io.Writer, ch []diff.Change) {
	var scopes []string
	by := map[string][]diff.Change{}
	for _, c := range ch {
		if _, ok := by[c.Scope]; !ok {
			scopes = append(scopes, c.Scope)
		}
		by[c.Scope] = append(by[c.Scope], c)
	}
	for _, sc := range scopes {
		fmt.Fprintln(w, sc)
		for _, c := range by[sc] {
			fmt.Fprintln(w, "  "+strings.TrimPrefix(c.String(), c.Scope+": "))
		}
	}
}

func planCmd(g *globals) *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "plan SET.als CHANGES.yaml",
		Short: "Show what a changeset would do to a set, without writing it",
		Long: "Runs every step of the changeset on the set in memory, validating after each one,\n" +
			"and prints what each step changed and the differences in the set. Nothing is written\n" +
			"to the set. With -o the plan is saved; `alsctl apply --plan` then refuses if the set,\n" +
			"the changeset or a file it reads changed since.\n\n" +
			"Ops: " + strings.Join(changeset.Ops(), ", "),
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, _, err := changeset.MakePlan(args[0], args[1])
			if err != nil {
				return err
			}
			p.Alsctl = version
			if out != "" {
				b, _ := json.MarshalIndent(p, "", "  ")
				if err := writeFileAtomic(out, append(b, '\n')); err != nil {
					return err
				}
			}
			return g.emit(p, func(w io.Writer) {
				printPlan(w, p)
				if out != "" {
					fmt.Fprintln(w, "\nplan saved to", out)
				}
			})
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "save the plan (JSON) for apply --plan")
	return cmd
}

func applyCmd(g *globals) *cobra.Command {
	var f editFlags
	var planFile string
	cmd := &cobra.Command{
		Use:   "apply SET.als CHANGES.yaml",
		Short: "Apply a changeset to a set as one transaction",
		Long: "Runs every step, validating after each one; if any step fails nothing is written.\n" +
			"With --plan, refuses unless the set, the changeset, the files it reads and the\n" +
			"result are exactly those of the saved plan.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !f.dryRun && f.out == "" && !f.inPlace {
				return errNoTarget
			}
			if f.out != "" && f.inPlace {
				return errors.New("use either -o or --in-place")
			}
			var saved *changeset.Plan
			if planFile != "" {
				b, err := os.ReadFile(planFile)
				if err != nil {
					return err
				}
				saved = &changeset.Plan{}
				if err := json.Unmarshal(b, saved); err != nil {
					return fmt.Errorf("%s: %w", planFile, err)
				}
			}
			p, s, err := changeset.MakePlan(args[0], args[1])
			if err != nil {
				return err
			}
			p.Alsctl = version
			if saved != nil {
				if err := changeset.Verify(saved, p); err != nil {
					return err
				}
			}
			res := editResult{Path: args[0], DryRun: f.dryRun, Changes: []string{}}
			for _, st := range p.Steps {
				res.Changes = append(res.Changes, st.Changes...)
				res.Warnings = append(res.Warnings, st.Warnings...)
			}
			res.Warnings = append(res.Warnings, p.Warnings...)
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
				fmt.Fprintf(w, "%d steps applied (%d changes)\n", len(p.Steps), len(res.Changes))
				for _, x := range res.Warnings {
					fmt.Fprintln(w, "warning:", x)
				}
				if saved != nil {
					fmt.Fprintln(w, "matches the plan", planFile)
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
		},
	}
	f.add(cmd)
	cmd.Flags().StringVar(&planFile, "plan", "", "apply only if it matches this saved plan")
	return cmd
}

func diffCmd(g *globals) *cobra.Command {
	var exitCode bool
	cmd := &cobra.Command{
		Use:   "diff OLD.als NEW.als",
		Short: "Differences between two versions of a set, by meaning",
		Long: "Compares tempo, time signature, locators, scenes, tracks, mixer, routing, devices and\n" +
			"their parameters, plug-in state, MIDI clips and notes, and automation. Tracks and\n" +
			"devices are matched by id, so compare versions of one set (a set and its backup).",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := als.Open(args[0])
			if err != nil {
				return err
			}
			b, err := als.Open(args[1])
			if err != nil {
				return err
			}
			ch := diff.Compare(a, b)
			if err := g.emit(ch, func(w io.Writer) {
				if len(ch) == 0 {
					fmt.Fprintln(w, "no differences")
					return
				}
				printDiff(w, ch)
			}); err != nil {
				return err
			}
			if exitCode && len(ch) > 0 {
				return exitError{code: 1}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "exit with status 1 when the sets differ")
	return cmd
}
