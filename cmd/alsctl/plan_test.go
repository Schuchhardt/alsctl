package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanApplyDiffCLI(t *testing.T) {
	dir := t.TempDir()
	b, _ := os.ReadFile(song)
	set := filepath.Join(dir, "s.als")
	out := filepath.Join(dir, "out.als")
	cs := filepath.Join(dir, "c.yaml")
	plan := filepath.Join(dir, "plan.json")
	_ = os.WriteFile(set, b, 0o644)
	_ = os.WriteFile(cs, []byte("steps:\n  - op: tempo\n    bpm: 99\n  - op: track.rename\n    track: Hat\n    name: Hats\n"), 0o644)
	o, err := run(t, "plan", set, cs, "-o", plan)
	if err != nil || !strings.Contains(o, "tempo 120 -> 99") || !strings.Contains(o, "plan saved") {
		t.Fatalf("plan: %v\n%s", err, o)
	}
	if o, err := run(t, "apply", set, cs, "--plan", plan, "-o", out, "--force"); err != nil || !strings.Contains(o, "matches the plan") {
		t.Fatalf("apply: %v\n%s", err, o)
	}
	o, err = run(t, "diff", "--json", set, out)
	if err != nil {
		t.Fatal(err)
	}
	var ch []map[string]any
	if err := json.Unmarshal([]byte(o), &ch); err != nil || len(ch) != 2 {
		t.Fatalf("diff %v %s", err, o)
	}
	if _, err := run(t, "diff", "--exit-code", set, out); err == nil {
		t.Fatal("--exit-code with differences")
	}
	// the plan pins the changeset
	_ = os.WriteFile(cs, []byte("steps:\n  - op: tempo\n    bpm: 98\n"), 0o644)
	if _, err := run(t, "apply", set, cs, "--plan", plan, "-n"); err == nil || !strings.Contains(err.Error(), "changeset changed") {
		t.Fatalf("stale plan: %v", err)
	}
	if _, err := run(t, "apply", set, cs); err == nil {
		t.Fatal("apply without a target")
	}
}
