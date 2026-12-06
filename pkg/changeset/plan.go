package changeset

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/diff"
	"github.com/Schuchhardt/alsctl/pkg/ops"
)

// StepResult is what one step changed.
type StepResult struct {
	Index    int      `json:"index"`
	Op       string   `json:"op"`
	What     string   `json:"what,omitempty"`
	Changes  []string `json:"changes"`
	Warnings []string `json:"warnings,omitempty"`
}

// Plan is what applying a changeset to a set would do. Saved as JSON, it
// pins the set, the changeset, every file it reads and the result, so apply
// can refuse when any of them changed since the plan was reviewed.
type Plan struct {
	PlanVersion     int               `json:"plan_version"`
	Alsctl          string            `json:"alsctl,omitempty"`
	Set             string            `json:"set"`
	SetSHA256       string            `json:"set_sha256"`
	Changeset       string            `json:"changeset"`
	ChangesetSHA256 string            `json:"changeset_sha256"`
	Files           map[string]string `json:"files,omitempty"`
	Steps           []StepResult      `json:"steps"`
	Warnings        []string          `json:"warnings,omitempty"`
	Diff            []diff.Change     `json:"diff"`
	// ResultSHA256 is the SHA-256 of the edited set's XML.
	ResultSHA256 string `json:"result_sha256"`
}

// Run applies every step to s, each under ops.Check. On error s is left
// partly edited and must be discarded.
func (cs *Changeset) Run(s *als.LiveSet) ([]StepResult, error) {
	out := make([]StepResult, 0, len(cs.Steps))
	for _, st := range cs.Steps {
		r, err := ops.Check(s, st.op)
		if err != nil {
			return out, fmt.Errorf("step %d (%s): %w", st.Index, st.Op, err)
		}
		ch := r.Changes
		if ch == nil {
			ch = []string{}
		}
		out = append(out, StepResult{Index: st.Index, Op: st.Op, What: st.What, Changes: ch, Warnings: r.Warnings})
	}
	return out, nil
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// MakePlan runs the changeset at csPath on the set at setPath in memory and
// returns the plan and the edited set (not written).
func MakePlan(setPath, csPath string) (*Plan, *als.LiveSet, error) {
	csBytes, err := os.ReadFile(csPath)
	if err != nil {
		return nil, nil, err
	}
	cs, err := Load(csPath)
	if err != nil {
		return nil, nil, err
	}
	before, err := als.Open(setPath)
	if err != nil {
		return nil, nil, err
	}
	s, err := als.Open(setPath)
	if err != nil {
		return nil, nil, err
	}
	if s.Info.SHA256 != before.Info.SHA256 {
		return nil, nil, fmt.Errorf("%s changed while it was read", setPath)
	}
	steps, err := cs.Run(s)
	if err != nil {
		return nil, nil, err
	}
	p := &Plan{
		PlanVersion: 1, Set: setPath, SetSHA256: s.Info.SHA256,
		Changeset: cs.Path, ChangesetSHA256: sum(csBytes), Files: cs.Files,
		Steps: steps, Warnings: cs.Warnings,
		Diff:         diff.Compare(before, s),
		ResultSHA256: sum(s.Doc.Bytes()),
	}
	return p, s, nil
}

// Verify checks that a fresh plan matches a saved one: same set, same
// changeset, same files and the same result.
func Verify(saved, fresh *Plan) error {
	var why []string
	if saved.PlanVersion != 1 {
		return fmt.Errorf("plan version %d is not one this alsctl knows", saved.PlanVersion)
	}
	if saved.SetSHA256 != fresh.SetSHA256 {
		why = append(why, "the set changed since the plan was made")
	}
	if saved.ChangesetSHA256 != fresh.ChangesetSHA256 {
		why = append(why, "the changeset changed")
	}
	var files []string
	for f := range saved.Files {
		files = append(files, f)
	}
	for f := range fresh.Files {
		if _, ok := saved.Files[f]; !ok {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	for _, f := range files {
		if saved.Files[f] != fresh.Files[f] {
			why = append(why, f+" changed")
		}
	}
	if len(why) == 0 && saved.ResultSHA256 != fresh.ResultSHA256 {
		why = append(why, "the result differs from the plan (another alsctl version or template?)")
	}
	if len(why) > 0 {
		return fmt.Errorf("the plan no longer applies: %s; make a new plan", strings.Join(why, "; "))
	}
	return nil
}
