package diff

import (
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
)

const fixture = "../../testdata/fixtures/song12.xml"

func open(t *testing.T) *als.LiveSet {
	t.Helper()
	s, err := als.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCompare(t *testing.T) {
	a := open(t)
	if ch := Compare(a, open(t)); len(ch) != 0 {
		t.Fatalf("self diff: %v", ch)
	}
	// a removed track is one change, not one per property
	b := open(t)
	if _, err := ops.Check(b, ops.RemoveTrack("Hat")); err != nil {
		t.Fatal(err)
	}
	ch := Compare(a, b)
	if len(ch) != 1 || ch[0].Kind != "removed" || ch[0].Item != `track "Hat"` {
		t.Fatalf("removed track: %v", ch)
	}
	// a renamed track is matched by id
	c := open(t)
	if _, err := ops.Check(c, ops.RenameTrack("Hat", "Hats")); err != nil {
		t.Fatal(err)
	}
	ch = Compare(a, c)
	if len(ch) != 1 || ch[0].String() != `track "Hats": name Hat -> Hats` {
		t.Fatalf("rename: %v", ch)
	}
	// notes are a multiset: replacing a note is one added and one removed
	d := open(t)
	n := []ops.Note{{Pitch: 36, StartTime: 0, Duration: 0.5, Velocity: 120}, {Pitch: 36, StartTime: 1, Duration: 0.5, Velocity: 110},
		{Pitch: 36, StartTime: 2, Duration: 0.5, Velocity: 110}, {Pitch: 37, StartTime: 3, Duration: 0.5, Velocity: 110}}
	if _, err := ops.Check(d, ops.SetNotes("Kick", "Kick A", n, false)); err != nil {
		t.Fatal(err)
	}
	ch = Compare(a, d)
	if len(ch) != 1 || ch[0].Added != 1 || ch[0].Removed != 1 {
		t.Fatalf("notes: %v", ch)
	}
}
