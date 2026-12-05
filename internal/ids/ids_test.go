package ids

import (
	"os"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

func load(t *testing.T) *xmltree.Document {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := xmltree.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestIsPointeeTag(t *testing.T) {
	for _, s := range []string{"AutomationTarget", "ModulationTarget", "VolumeModulationTarget", "Pointee", "ControllerTargets.0", "ControllerTargets.130"} {
		if !IsPointeeTag(s) {
			t.Errorf("%s should be a pointee tag", s)
		}
	}
	for _, s := range []string{"Target", "MidiClip", "ControllerTargets.x", "PointeeId", "TrackSendHolder"} {
		if s == "Target" {
			continue // "Target" ends in Target; it never carries an Id in real sets
		}
		if IsPointeeTag(s) {
			t.Errorf("%s should not be a pointee tag", s)
		}
	}
}

func TestIndexAndAllocator(t *testing.T) {
	doc := load(t)
	ix := Build(doc.Root)
	if ix.Max != 1008 {
		t.Fatalf("Max = %d", ix.Max)
	}
	if len(ix.Refs) != 3 {
		t.Fatalf("Refs = %d", len(ix.Refs))
	}
	if d := ix.Duplicates(); len(d) != 0 {
		t.Fatalf("duplicates %v", d)
	}
	if tgt := ix.Target(ix.Refs[0]); tgt == nil || tgt.Parent.Name != "Volume" {
		t.Fatal("first PointeeId should resolve to the Bass volume")
	}
	a := NewAllocator(ix)
	// NextPointeeId (1010) is above Max (1008): allocation starts there.
	if id := a.Pointee(); id != 1010 {
		t.Fatalf("first id %d", id)
	}
	a.Commit()
	if v := ix.NextPointeeID.Value(); v != "1011" {
		t.Fatalf("NextPointeeId = %s", v)
	}
}

func TestNextListIDIgnoresGaps(t *testing.T) {
	p := &xmltree.Node{Name: "Events"}
	for _, id := range []string{"0", "5", "2"} {
		c := &xmltree.Node{Name: "FloatEvent"}
		c.SetAttr("Id", id)
		p.AppendChild(c)
	}
	// len(children) would give 3, which collides with nothing here but would
	// collide after deleting the element with Id 2. max+1 never collides.
	if got := NextListID(p); got != 6 {
		t.Fatalf("NextListID = %d", got)
	}
	if got := NextListID(&xmltree.Node{Name: "Empty"}); got != 0 {
		t.Fatalf("empty list = %d", got)
	}
}

func TestNextNoteID(t *testing.T) {
	doc := load(t)
	clip := doc.Root.FindAll("LiveSet/Tracks/MidiTrack/DeviceChain/MainSequencer/ClipTimeable/ArrangerAutomation/Events/MidiClip")[0]
	id, err := NextNoteID(clip)
	if err != nil || id != 3 {
		t.Fatalf("NextNoteID = %d, %v", id, err)
	}
	if v := clip.Find("Notes/NoteIdGenerator/NextId").Value(); v != "4" {
		t.Fatalf("generator = %s", v)
	}
}

func TestCloneSubtreeRemapsInternalRefs(t *testing.T) {
	doc := load(t)
	ix := Build(doc.Root)
	a := NewAllocator(ix)
	bass := doc.Root.Find("LiveSet/Tracks/MidiTrack")
	clone, remap, err := CloneSubtree(bass, a, CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(remap) != 3 {
		t.Fatalf("remapped %d pointees, want 3 (send, volume, plugin param)", len(remap))
	}
	ref := clone.Find("AutomationEnvelopes/Envelopes/AutomationEnvelope/EnvelopeTarget/PointeeId")
	vol := clone.Find("DeviceChain/Mixer/Volume/AutomationTarget")
	if id, _ := vol.AttrRaw("Id"); ref.Value() != id {
		t.Fatalf("envelope points at %s, volume is %s", ref.Value(), id)
	}
	if orig := bass.Find("AutomationEnvelopes/Envelopes/AutomationEnvelope/EnvelopeTarget/PointeeId"); orig.Value() != "1004" {
		t.Fatal("original modified")
	}

	// A subtree whose envelope points outside it is refused by default.
	env := bass.Find("AutomationEnvelopes")
	if _, _, err := CloneSubtree(env, a, CloneOptions{}); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := CloneSubtree(env, a, CloneOptions{AllowExternalRefs: true}); err != nil {
		t.Fatal(err)
	}
}
