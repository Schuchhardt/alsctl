package als

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/container"
)

func fixtureBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadAccessors(t *testing.T) {
	s, err := Parse(fixtureBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	if s.Version.Live() != "12.0" || s.Version.MajorVersion != "5" {
		t.Fatalf("version %+v", s.Version)
	}
	if tempo, ok := s.Tempo(); !ok || tempo != 120 {
		t.Fatalf("tempo %v %v", tempo, ok)
	}
	if n, d, ok := s.TimeSignature(); !ok || n != 4 || d != 4 {
		t.Fatalf("time signature %d/%d", n, d)
	}
	tr := s.Tracks()
	if len(tr) != 3 {
		t.Fatalf("%d tracks", len(tr))
	}
	bass := tr[1]
	if bass.Kind() != "MidiTrack" || bass.Name() != "Bass" || bass.GroupID() != 10 || bass.ID() != 11 {
		t.Fatalf("bass: %s %q group %d id %d", bass.Kind(), bass.Name(), bass.GroupID(), bass.ID())
	}
	if tr[0].Name() != "Drums & Bass" {
		t.Fatalf("entity not decoded: %q", tr[0].Name())
	}
	if len(bass.ClipSlots()) != 2 || len(tr[0].ClipSlots()) != 2 || tr[2].ClipSlots() != nil {
		t.Fatal("clip slots")
	}
	if len(bass.ArrangementClips()) != 1 || len(bass.Devices()) != 1 || len(bass.Sends()) != 1 {
		t.Fatal("clips/devices/sends")
	}
	if l := s.Locators(); len(l) != 2 || l[1].Name != "Drop" || l[1].Time != 32 {
		t.Fatalf("locators %+v", l)
	}
	if len(s.Scenes()) != 2 {
		t.Fatal("scenes")
	}
}

func TestNotALiveSet(t *testing.T) {
	if _, err := Parse([]byte("<Other />")); !errors.Is(err, ErrNotALiveSet) {
		t.Fatalf("err = %v", err)
	}
}

func TestSaveRefusesWhenFileChanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Song.als")
	if _, err := container.Write(path, fixtureBytes(t), container.WriteOptions{Force: true, NoBackup: true}); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.MainTrack().Find("DeviceChain/Mixer/Tempo/Manual").SetValue("128")

	// Live (or anyone) saves the file after we opened it.
	if _, err := container.Write(path, []byte("<Ableton><LiveSet /></Ableton>"), container.WriteOptions{Force: true, NoBackup: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(SaveOptions{WriteOptions: container.WriteOptions{Force: true}}); !errors.Is(err, container.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}

	// Saving elsewhere works and round-trips.
	out := filepath.Join(dir, "Copy.als")
	if _, err := s.Save(SaveOptions{Path: out, WriteOptions: container.WriteOptions{Force: true}}); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	if tempo, _ := s2.Tempo(); tempo != 128 {
		t.Fatalf("tempo after save = %v", tempo)
	}
}
