package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/als"
)

const song = "../../testdata/fixtures/song12.xml"

// Writes go to temp files; --force because Live may be open on the machine
// running the tests (the files are not Live's).
func TestEditWritesCopyAndKeepsOriginal(t *testing.T) {
	orig, err := os.ReadFile(song)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a := filepath.Join(dir, "a.als")
	steps := [][]string{
		{"tempo", song, "128", "-o", a, "--force"},
		{"locator", "add", a, "16", "Build", "--in-place", "--force"},
		{"scene", "add", a, "Verse", "--at", "1", "--in-place", "--force"},
		{"track", "dup", a, "Kick", "--name", "Kick 2", "--in-place", "--force"},
		{"track", "ungroup", a, "Hat", "--in-place", "--force"},
		{"mixer", a, "Kick 2", "--volume", "-6", "--send", "A-Reverb=-12", "--mute", "--in-place", "--force"},
		{"routing", a, "Vox", "--input", "track:Hat", "--in-place", "--force"},
	}
	for _, st := range steps {
		if out, err := run(t, st...); err != nil {
			t.Fatalf("%v: %v\n%s", st, err, out)
		}
	}
	if now, _ := os.ReadFile(song); string(now) != string(orig) {
		t.Fatal("the source fixture changed")
	}
	s, err := als.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Tempo(); v != 128 || len(s.Locators()) != 3 || len(s.Scenes()) != 3 || len(s.Tracks()) != 6 {
		t.Fatalf("tempo %v locators %d scenes %d tracks %d", v, len(s.Locators()), len(s.Scenes()), len(s.Tracks()))
	}
	backups, _ := filepath.Glob(filepath.Join(dir, ".alsctl", "backups", "*"))
	if len(backups) != len(steps)-1 {
		t.Fatalf("%d backups for %d in-place edits", len(backups), len(steps)-1)
	}
	out, err := run(t, "mixer", "--json", a, "Kick 2")
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		VolumeDB float64            `json:"volume_db"`
		Mute     bool               `json:"mute"`
		Sends    map[string]float64 `json:"sends_db"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || !st.Mute || st.VolumeDB > -5.99 || st.Sends["A-Reverb"] > -11.99 {
		t.Fatalf("%v %+v", err, st)
	}
}

func TestEditNeedsTarget(t *testing.T) {
	if _, err := run(t, "tempo", song, "128"); !errors.Is(err, errNoTarget) {
		t.Fatalf("got %v", err)
	}
	out, err := run(t, "tempo", song, "128", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"dry_run": true`) || !strings.Contains(out, "120 -> 128") {
		t.Fatalf("%s", out)
	}
}

func TestEditRefusalWritesNothing(t *testing.T) {
	a := filepath.Join(t.TempDir(), "a.als")
	_, err := run(t, "track", "rm", song, "Drums", "-o", a, "--force")
	if err == nil || !strings.Contains(err.Error(), "in this group") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(a); !os.IsNotExist(err) {
		t.Fatal("a refused edit wrote a file")
	}
}

func TestReadOnlyForms(t *testing.T) {
	for _, args := range [][]string{{"tempo", song}, {"timesig", song}, {"locator", "list", song}, {"scene", "list", song}, {"mixer", song, "Vox"}} {
		out, err := run(t, args...)
		if err != nil || out == "" {
			t.Fatalf("%v: %v %q", args, err, out)
		}
	}
}
