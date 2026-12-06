package changeset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/diff"
	"github.com/Schuchhardt/alsctl/pkg/ops"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

const fixture = "../../testdata/fixtures/song12.xml"

// setup copies the fixture and writes the changeset and extra files into a
// temporary folder.
func setup(t *testing.T, cs string, files map[string]string) (set, changes string) {
	t.Helper()
	dir := t.TempDir()
	b, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	set = filepath.Join(dir, "song.als")
	changes = filepath.Join(dir, "changes.yaml")
	must(t, os.WriteFile(set, b, 0o644))
	must(t, os.WriteFile(changes, []byte(cs), 0o644))
	for name, body := range files {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}
	return set, changes
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const full = `version: 1
steps:
  - op: tempo
    bpm: 126
  - op: locator.add
    time: 64
    name: Outro
  - op: locator.move
    locator: Drop
    time: 40
  - op: scene.set
    scene: Drop
    tempo: 128
  - op: track.rename
    track: Hat
    name: Hats
  - op: track.color
    track: Hats
    color: 5
  - op: mixer
    track: Kick
    volume_db: -4.5
    pan: -0.25
    mute: false
  - op: device.set
    track: Kick
    device: Synth
    params: {Cutoff: 0.75}
  - op: clip.add
    track: Hats
    start: 0
    length: 8
    name: Hats A
    notes_file: hats.json
  - op: clip.notes
    track: Kick
    clip: Kick B
    add: true
    notes:
      - {pitch: 42, start_time: 2, duration: 0.25, velocity: 64}
  - op: clip.rm
    track: Kick
    clip: slot:Drop
  - op: automation.set
    track: Kick
    param: pan
    points:
      - {time: 0, value: -1}
      - {time: 8, value: 1}
  - op: automation.set
    track: main
    param: tempo
    file: tempo.json
`

func TestPlanAndApply(t *testing.T) {
	set, changes := setup(t, full, map[string]string{
		"hats.json":  `[{"pitch":42,"start_time":0,"duration":0.25,"velocity":100},{"pitch":42,"start_time":0.5,"duration":0.25,"velocity":70}]`,
		"tempo.json": `{"points":[{"time":0,"value":126},{"time":32,"value":130}]}`,
	})
	p, s, err := MakePlan(set, changes)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 13 {
		t.Fatalf("%d steps", len(p.Steps))
	}
	for _, st := range p.Steps {
		if len(st.Changes) == 0 {
			t.Errorf("step %d (%s) changed nothing", st.Index, st.Op)
		}
	}
	if rep := validate.Run(s, validate.Options{}); rep.Worst() >= validate.High {
		t.Fatalf("validator: %+v", rep.Findings)
	}
	var lines []string
	for _, c := range p.Diff {
		lines = append(lines, c.String())
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{
		"song: tempo 120 -> 126",
		`song: + locator id:2 ("Outro" at beat 64)`,
		`song: locator id:1 "Drop" at beat 32 -> "Drop" at beat 40`,
		`song: scene "Drop" tempo none -> 128 BPM`,
		`track "Hats": name Hat -> Hats`,
		`track "Hats": color`,
		`track "Kick": volume`,
		`track "Kick": pan 0 -> -0.25`,
		`track "Kick": device "Synth" Cutoff`,
		`track "Hats": + clip arr@0 "Hats A" (8 beats, 2 notes)`,
		`track "Kick": clip arr@32 "Kick B" notes +1 -0`,
		`track "Kick": - clip slot Drop`,
		`track "Kick": + automation of pan (2 points)`,
		"main track: automation of tempo points +2 -0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("diff lacks %q:\n%s", want, got)
		}
	}
	// the files are pinned
	if len(p.Files) != 2 {
		t.Fatalf("files %v", p.Files)
	}
	// a fresh plan of the same inputs verifies
	p2, _, err := MakePlan(set, changes)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(p, p2); err != nil {
		t.Fatal(err)
	}
	// changing a file the plan read is refused
	must(t, os.WriteFile(filepath.Join(filepath.Dir(set), "hats.json"), []byte(`[{"pitch":43,"start_time":0,"duration":0.25,"velocity":100}]`), 0o644))
	p3, _, err := MakePlan(set, changes)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(p, p3); err == nil || !strings.Contains(err.Error(), "hats.json changed") {
		t.Fatalf("changed file: %v", err)
	}
	// so is changing the set
	s, err = als.Open(set)
	must(t, err)
	if _, err := ops.Check(s, ops.SetTempo(99)); err != nil {
		t.Fatal(err)
	}
	opt := als.SaveOptions{}
	opt.Force = true // a test file Live never opens
	if _, err := s.Save(opt); err != nil {
		t.Fatal(err)
	}
	p4, _, err := MakePlan(set, changes)
	if err == nil {
		err = Verify(p, p4)
	}
	if err == nil || !strings.Contains(err.Error(), "the set changed") {
		t.Fatalf("changed set: %v", err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"steps: []":                           "no steps",
		"steps:\n  - op: nope":                "unknown op",
		"steps:\n  - op: tempo\n    bmp: 1":   `unknown field "bmp"`,
		"steps:\n  - op: tempo":               "missing bpm",
		"steps:\n  - op: mixer\n    pan: 0":   "missing track",
		"version: 2\nsteps:\n  - op: tempo":   "newer",
		"stpes:\n  - op: tempo\n    bpm: 120": `unknown field "stpes"`,
		"steps:\n  - op: clip.add\n    track: Kick\n    start: 0\n    notes: []\n    notes_file: x.mid": "not both",
	}
	for src, want := range cases {
		_, err := Parse([]byte(src), t.TempDir())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", src, err, want)
		}
	}
	// JSON works too
	if _, err := Parse([]byte(`{"steps":[{"op":"tempo","bpm":120}]}`), "."); err != nil {
		t.Fatal(err)
	}
}

// A failing step names its index, and nothing before it leaks out.
func TestFailingStep(t *testing.T) {
	set, changes := setup(t, "steps:\n  - op: tempo\n    bpm: 100\n  - op: track.rm\n    track: Nope\n", nil)
	before, _ := os.ReadFile(set)
	_, _, err := MakePlan(set, changes)
	if err == nil || !strings.HasPrefix(err.Error(), "step 2 (track.rm)") {
		t.Fatalf("got %v", err)
	}
	after, _ := os.ReadFile(set)
	if string(before) != string(after) {
		t.Fatal("plan wrote the set")
	}
}

// TestCorpusDiff compares every set under $ALSCTL_CORPUS with itself (no
// differences) and with the next set in its folder (no failure).
func TestCorpusDiff(t *testing.T) {
	dir := os.Getenv("ALSCTL_CORPUS")
	if dir == "" {
		t.Skip("ALSCTL_CORPUS not set")
	}
	var paths []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".als") {
			paths = append(paths, p)
		}
		return nil
	})
	var prev *als.LiveSet
	pairs, changes := 0, 0
	for _, p := range paths {
		s, err := als.Open(p)
		if err != nil || s.Version.Live() != "12.0" {
			continue
		}
		again, _ := als.Open(p)
		if ch := diff.Compare(s, again); len(ch) != 0 {
			t.Errorf("%s: self diff %v", p, ch[0])
		}
		if prev != nil && filepath.Dir(prev.Path) == filepath.Dir(p) {
			changes += len(diff.Compare(prev, s))
			pairs++
		}
		prev = s
	}
	t.Logf("%d pairs compared, %d differences", pairs, changes)
}
