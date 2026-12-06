package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
)

func TestClipAndAutomationCLI(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.als")
	notes := filepath.Join(dir, "hats.json")
	if err := os.WriteFile(notes, []byte(`{"notes":[{"pitch":42,"start_time":0,"duration":0.25,"velocity":100},{"pitch":42,"start_time":0.5,"duration":0.25,"velocity":80}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mid := filepath.Join(dir, "kick.mid")
	song1 := filepath.Join(dir, "song.json")
	steps := [][]string{
		{"clip", "add", song, "Hat", "--at", "0", "--length", "8", "--name", "Hats", "--notes", notes, "-o", a, "--force"},
		{"clip", "add", a, "Hat", "--scene", "Intro", "--notes", notes, "--no-loop", "--in-place", "--force"},
		{"clip", "export", a, "Kick", "Kick A", "-o", mid},
		{"clip", "add", a, "Hat", "--at", "16", "--notes", mid, "--name", "From MIDI", "--in-place", "--force"},
		{"clip", "notes", a, "Kick", "Kick B", notes, "--add", "--in-place", "--force"},
		{"clip", "rm", a, "Kick", "slot:Drop", "--in-place", "--force"},
		{"clip", "export", a, "-o", song1},
		{"automation", "set", a, "Kick", "pan", "--points", "0=-1,8=1,8=0", "--in-place", "--force"},
		{"automation", "set", a, "Kick", "Cutoff", "--device", "Synth", "--points", "0=0.2,4=0.9", "--in-place", "--force"},
		{"automation", "rm", a, "Kick", "volume", "--in-place", "--force"},
	}
	for _, st := range steps {
		if out, err := run(t, st...); err != nil {
			t.Fatalf("%v: %v\n%s", st, err, out)
		}
	}
	s, err := als.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	cl, _ := ops.ListClips(s, "")
	var got []string
	for _, c := range cl {
		got = append(got, c.Track+" "+c.Selector+" "+c.Name)
	}
	if strings.Join(got, "|") != "Kick arr:0 Kick A|Kick arr:1 Kick B|Hat slot:0 |Hat arr:0 Hats|Hat arr:1 From MIDI" {
		t.Fatalf("clips %q", strings.Join(got, "|"))
	}
	fm, _ := ops.ReadClip(s, "Hat", "From MIDI")
	ka, _ := ops.ReadClip(s, "Kick", "Kick A")
	if len(fm.Notes) != len(ka.Notes) || fm.Length != 16 || fm.Notes[1].StartTime != 1 {
		t.Fatalf("clip from .mid %+v", fm)
	}
	if kb, _ := ops.ReadClip(s, "Kick", "Kick B"); len(kb.Notes) != 4 {
		t.Fatalf("Kick B has %d notes", len(kb.Notes))
	}
	if loop, _ := ops.ReadClip(s, "Hat", "slot:Intro"); loop.Loop.On {
		t.Fatal("--no-loop ignored")
	}
	// the export lists every clip and imports into a cleared copy
	var sg ops.Song
	b, _ := os.ReadFile(song1)
	if err := json.Unmarshal(b, &sg); err != nil || len(sg.Clips) != 5 {
		t.Fatalf("export: %v, %d clips", err, len(sg.Clips))
	}
	if _, err := run(t, "clip", "import", a, song1, "-n"); err == nil || !strings.Contains(err.Error(), "overlaps") {
		t.Fatalf("import over existing clips: %v", err)
	}
	out, err := run(t, "clip", "import", a, song1, "-n", "--replace")
	if err != nil || !strings.Contains(out, "5 clips imported") {
		t.Fatalf("import --replace: %v\n%s", err, out)
	}
	// automation
	out, err = run(t, "automation", "show", "--json", a, "Kick", "pan")
	if err != nil {
		t.Fatal(err)
	}
	var e ops.Envelope
	if err := json.Unmarshal([]byte(out), &e); err != nil || len(e.Points) != 3 || e.Points[2].Value != "0" {
		t.Fatalf("pan automation %v %+v", err, e)
	}
	out, _ = run(t, "automation", "list", a, "Kick")
	if !strings.Contains(out, "pan") || !strings.Contains(out, "Synth/Cutoff") || strings.Contains(out, "volume") {
		t.Fatalf("list:\n%s", out)
	}
	// a typo in a JSON note is an error, not a silent default
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`[{"pitch":42,"start":0,"duration":1,"velocity":100}]`), 0o644)
	if _, err := run(t, "clip", "notes", a, "Hat", "Hats", bad, "-n"); err == nil || !strings.Contains(err.Error(), "start") {
		t.Fatalf("unknown field accepted: %v", err)
	}
	if _, err := run(t, "clip", "add", a, "Hat", "-n"); err == nil {
		t.Fatal("add without --at or --scene")
	}
}
