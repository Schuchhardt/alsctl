package ops

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

func song(t testing.TB) *als.LiveSet {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/song12.xml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := als.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// run applies op under Check and fails the test on error.
func run(t *testing.T, s *als.LiveSet, op Op) Result {
	t.Helper()
	r, err := Check(s, op)
	if err != nil {
		t.Fatal(err)
	}
	if rep := validate.Run(s, validate.Options{}); rep.Worst() >= validate.High {
		t.Fatalf("validator after op: %+v", rep.Findings)
	}
	return r
}

func names(s *als.LiveSet) string {
	var out []string
	for _, t := range s.Tracks() {
		out = append(out, t.Name())
	}
	return strings.Join(out, ",")
}

func f64(v float64) *float64 { return &v }
func str(v string) *string   { return &v }

func TestTempo(t *testing.T) {
	s := song(t)
	run(t, s, SetTempo(128.5))
	if v, _ := s.Tempo(); v != 128.5 {
		t.Fatalf("tempo %v", v)
	}
	ev := s.MainTrack().Find("AutomationEnvelopes/Envelopes/AutomationEnvelope/Automation/Events/FloatEvent")
	if v, _ := ev.Attr("Value"); v != "128.5" {
		t.Fatalf("tempo envelope default %q: Live reads the tempo from it", v)
	}
	if _, err := Check(s, SetTempo(1000)); err == nil {
		t.Fatal("tempo above 999 accepted")
	}
}

func TestTimeSignature(t *testing.T) {
	if v, _ := EncodeTimeSignature(4, 4); v != 201 {
		t.Fatalf("4/4 = %d", v)
	}
	if v, _ := EncodeTimeSignature(7, 8); v != 303 {
		t.Fatalf("7/8 = %d", v)
	}
	s := song(t)
	if _, err := Check(s, SetTimeSignature(3, 4, false)); err == nil {
		t.Fatal("unverified encoding accepted without the flag")
	}
	r := run(t, s, SetTimeSignature(3, 4, true))
	if n, d, _ := s.TimeSignature(); n != 3 || d != 4 || len(r.Warnings) == 0 {
		t.Fatalf("%d/%d warnings %v", n, d, r.Warnings)
	}
}

func TestLocators(t *testing.T) {
	s := song(t)
	run(t, s, AddLocator(16, `Build "A"`))
	locs := s.Locators()
	if len(locs) != 3 || locs[1].Name != `Build "A"` || locs[1].Time != 16 || locs[1].ID != 2 {
		t.Fatalf("locators %+v", locs)
	}
	if v := valueOf(locs[1].Node, "IsSongStart"); v != "false" {
		t.Fatalf("IsSongStart %q", v)
	}
	run(t, s, MoveLocator("Intro", 48))
	if l := s.Locators(); l[2].Name != "Intro" {
		t.Fatalf("not re-sorted by time: %+v", l)
	}
	run(t, s, RenameLocator("id:1", "Drop 1"))
	run(t, s, RemoveLocator("Drop 1"))
	if l := s.Locators(); len(l) != 2 {
		t.Fatalf("after remove %+v", l)
	}
	// An empty list gets locators with the five known children.
	run(t, s, RemoveLocator("Intro"))
	run(t, s, RemoveLocator(`Build "A"`))
	run(t, s, AddLocator(8, "Solo"))
	l := s.Locators()[0].Node
	var kids []string
	for _, c := range l.Children {
		kids = append(kids, c.Name)
	}
	if strings.Join(kids, ",") != "LomId,Time,Name,Annotation,IsSongStart" {
		t.Fatalf("built locator children %v", kids)
	}
	if _, err := Check(s, AddLocator(-1, "x")); err == nil {
		t.Fatal("negative time accepted")
	}
}

func TestScenes(t *testing.T) {
	s := song(t)
	run(t, s, AddScene(1, "Build"))
	sc := s.Scenes()
	if len(sc) != 3 || valueOf(sc[1], "Name") != "Build" || valueOf(sc[2], "Name") != "Drop" {
		t.Fatalf("scenes")
	}
	for i, n := range sc {
		if id, _ := n.Int("Id"); id != int64(i) {
			t.Fatalf("scene ids not renumbered: %d at %d", id, i)
		}
	}
	for _, tr := range s.Tracks() {
		slots := tr.ClipSlots()
		if tr.Kind() == "ReturnTrack" {
			continue
		}
		if len(slots) != 3 || slotHasClip(slots[1]) {
			t.Fatalf("track %s slots %d", tr.Name(), len(slots))
		}
	}
	kick, _ := FindTrack(s, "Kick")
	if !slotHasClip(kick.ClipSlots()[2]) {
		t.Fatal("the clip did not move down with its scene")
	}
	if _, err := Check(s, RemoveScene("Drop", false)); err == nil {
		t.Fatal("removing a scene with clips needs --force")
	}
	r := run(t, s, RemoveScene("Drop", true))
	if len(r.Warnings) == 0 || len(s.Scenes()) != 2 {
		t.Fatalf("remove with clips: %+v", r)
	}
	run(t, s, SetScene("Build", SceneChange{Name: str("Verse"), Tempo: f64(140)}))
	if v := valueOf(s.Scenes()[1], "IsTempoEnabled"); v != "true" {
		t.Fatal("scene tempo not enabled")
	}
	run(t, s, SetScene("Verse", SceneChange{Tempo: f64(math.NaN())}))
	run(t, s, RemoveScene("0", false))
	if _, err := Check(s, RemoveScene("0", false)); err == nil {
		t.Fatal("removed the last scene")
	}
}

func TestRenameColorFind(t *testing.T) {
	s := song(t)
	run(t, s, RenameTrack("Vox", "Lead & Vox"))
	tr, err := FindTrack(s, "0")
	if err != nil || tr.Name() != "Lead & Vox" || valueOf(tr.Node, "Name/UserName") != "Lead & Vox" {
		t.Fatalf("rename: %v %q", err, tr.Name())
	}
	run(t, s, SetTrackColor("id:11", 12))
	if _, err := Check(s, SetTrackColor("Kick", 70)); err == nil {
		t.Fatal("color 70 accepted")
	}
	run(t, s, RenameTrack("Hat", "Kick"))
	if _, err := FindTrack(s, "Kick"); err == nil || !strings.Contains(err.Error(), "id:") {
		t.Fatalf("ambiguous name: %v", err)
	}
}

func TestDuplicateTrack(t *testing.T) {
	s := song(t)
	before := ids.Build(s.Doc.Root)
	run(t, s, DuplicateTrack("Kick", "Kick 2"))
	if got := names(s); got != "Vox,Drums,Kick,Kick 2,Hat,A-Reverb" {
		t.Fatalf("order %s", got)
	}
	dup, _ := FindTrack(s, "Kick 2")
	if dup.ID() != 15 || dup.GroupID() != 10 {
		t.Fatalf("id %d group %d", dup.ID(), dup.GroupID())
	}
	// The copy's volume envelope must follow the copy's own Volume.
	vol, _ := dup.Node.Find("DeviceChain/Mixer/Volume/AutomationTarget").Int("Id")
	ref := valueOf(dup.Node, "AutomationEnvelopes/Envelopes/AutomationEnvelope/EnvelopeTarget/PointeeId")
	if ref != itoa(vol) || vol <= before.Max {
		t.Fatalf("envelope %s, volume target %d (old max %d)", ref, vol, before.Max)
	}
	if !slotHasClip(dup.ClipSlots()[1]) {
		t.Fatal("clips not copied")
	}
	if _, err := Check(s, DuplicateTrack("Drums", "")); err == nil {
		t.Fatal("group duplicate accepted")
	}
}

func TestRemoveTrack(t *testing.T) {
	s := song(t)
	if _, err := Check(s, RemoveTrack("Drums")); err == nil || !strings.Contains(err.Error(), "in this group") {
		t.Fatalf("group with members removed: %v", err)
	}
	run(t, s, SetAudioInput("Vox", "track:Hat"))
	if _, err := Check(s, RemoveTrack("Hat")); err == nil || !strings.Contains(err.Error(), "Track.14") {
		t.Fatalf("referenced track removed: %v", err)
	}
	run(t, s, SetAudioInput("Vox", "none"))
	run(t, s, RemoveTrack("Hat"))
	if _, err := Check(s, RemoveTrack("A-Reverb")); err == nil {
		t.Fatal("return removed")
	}
	if got := names(s); got != "Vox,Drums,Kick,A-Reverb" {
		t.Fatalf("order %s", got)
	}
}

func TestGroupUngroup(t *testing.T) {
	s := song(t)
	run(t, s, UngroupTrack("Kick"))
	if got := names(s); got != "Vox,Drums,Hat,Kick,A-Reverb" {
		t.Fatalf("after ungroup %s", got)
	}
	k, _ := FindTrack(s, "Kick")
	if k.GroupID() != -1 || k.OutputRouting() != "AudioOut/Main" || valueOf(k.Node, "DeviceChain/AudioOutputRouting/UpperDisplayString") != "Master" {
		t.Fatalf("kick group %d output %s", k.GroupID(), k.OutputRouting())
	}
	run(t, s, GroupTrack("Vox", "Drums"))
	if got := names(s); got != "Drums,Hat,Vox,Kick,A-Reverb" {
		t.Fatalf("after group %s", got)
	}
	v, _ := FindTrack(s, "Vox")
	if v.GroupID() != 10 || v.OutputRouting() != "AudioOut/GroupTrack" {
		t.Fatalf("vox group %d output %s", v.GroupID(), v.OutputRouting())
	}
	if _, err := Check(s, SetOutput("Kick", "group")); err == nil {
		t.Fatal("ungrouped track routed to group")
	}
}

func TestMixer(t *testing.T) {
	s := song(t)
	r := run(t, s, SetMixer("Kick", MixerChange{VolumeDB: f64(-6), Pan: f64(-0.5), Mute: new(bool), SendsDB: map[string]float64{"A-Reverb": -12}}))
	st, err := ReadMixer(s, "Kick")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(st.VolumeDB+6) > 1e-9 || st.Pan != -0.5 || st.Mute || math.Abs(st.SendsDB["A-Reverb"]+12) > 1e-9 {
		t.Fatalf("state %+v", st)
	}
	if len(r.Warnings) == 0 {
		t.Fatal("Kick's volume is automated: expected a warning")
	}
	mute := true
	run(t, s, SetMixer("Vox", MixerChange{Mute: &mute, VolumeDB: f64(math.Inf(-1))}))
	if st, _ := ReadMixer(s, "Vox"); !st.Mute || st.VolumeDB > -69 {
		t.Fatalf("vox %+v", st)
	}
	if _, err := Check(s, SetMixer("Vox", MixerChange{VolumeDB: f64(7)})); err == nil {
		t.Fatal("+7 dB accepted above the fader's +6 dB")
	}
	if _, err := Check(s, SetMixer("Vox", MixerChange{SendsDB: map[string]float64{"0": 1}})); err == nil {
		t.Fatal("send above 0 dB accepted")
	}
}

func TestRouting(t *testing.T) {
	s := song(t)
	run(t, s, SetOutput("Vox", "none"))
	run(t, s, SetAudioInput("Vox", "ext:3/4"))
	v, _ := FindTrack(s, "Vox")
	if valueOf(v.Node, "DeviceChain/AudioInputRouting/Target") != "AudioIn/External/S1" || v.OutputRouting() != "AudioOut/None" {
		t.Fatal("routing")
	}
	if _, err := Check(s, SetAudioInput("Kick", "none")); err == nil {
		t.Fatal("input set on a MIDI track")
	}
	if _, err := Check(s, SetAudioInput("Vox", "ext:2/3")); err == nil {
		t.Fatal("bad stereo pair accepted")
	}
}

// Check must refuse an edit that breaks the set, and leave the error visible.
func TestCheckRefusesBreakage(t *testing.T) {
	s := song(t)
	_, err := Check(s, func(s *als.LiveSet) (Result, error) {
		k, _ := FindTrack(s, "Kick")
		k.Node.Child("TrackGroupId").SetValue("-1") // still routed to the group
		return Result{}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "ungrouped_track_routed_to_group") {
		t.Fatalf("got %v", err)
	}
}

// TestCorpus runs every operation on copies of each set under $ALSCTL_CORPUS
// (in memory only) and requires the validator to stay clean.
func TestCorpus(t *testing.T) {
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
	applied := map[string]int{}
	for _, p := range paths {
		s, err := als.Open(p)
		if err != nil || s.Version.Live() != "12.0" {
			continue
		}
		var first, audio, grouped string
		for _, tr := range s.Tracks() {
			sel := "id:" + itoa(tr.ID())
			switch {
			case first == "" && tr.Kind() == "MidiTrack":
				first = sel
			case audio == "" && tr.Kind() == "AudioTrack":
				audio = sel
			}
			if grouped == "" && tr.GroupID() >= 0 && tr.Kind() != "GroupTrack" {
				grouped = sel
			}
		}
		ops := map[string]Op{
			"tempo":   SetTempo(133),
			"locator": AddLocator(64, "alsctl"),
			"scene":   AddScene(0, "alsctl"),
		}
		if first != "" {
			ops["dup"] = DuplicateTrack(first, "alsctl copy")
			ops["mixer"] = SetMixer(first, MixerChange{VolumeDB: f64(-3), Pan: f64(0.25)})
			ops["rename"] = RenameTrack(first, "alsctl")
		}
		if grouped != "" {
			ops["ungroup"] = UngroupTrack(grouped)
		}
		if audio != "" {
			ops["input"] = SetAudioInput(audio, "ext:1/2")
		}
		for name, op := range ops {
			if _, err := Check(s, op); err != nil {
				t.Errorf("%s on a corpus set: %v", name, err)
				continue
			}
			applied[name]++
		}
		if _, err := Check(s, RemoveScene("0", false)); err != nil {
			t.Errorf("removing the added scene: %v", err)
		}
	}
	t.Logf("applied: %v", applied)
}

func BenchmarkDuplicateTrack(b *testing.B) {
	for i := 0; i < b.N; i++ {
		s := song(b)
		if _, err := Check(s, DuplicateTrack("Kick", "")); err != nil {
			b.Fatal(err)
		}
	}
}

// Live refuses a set whose freeze-sequencer slots do not match its scenes
// ("Slot count mismatch"), seen when AddScene extended only the session slots.
func TestScenesKeepFreezeSlots(t *testing.T) {
	s := song(t)
	check := func(when string) {
		t.Helper()
		n := len(s.Scenes())
		for _, tr := range s.Tracks() {
			for _, l := range sceneLists(tr.Node) {
				if len(l.Children) != 0 && len(l.Children) != n {
					t.Fatalf("%s: track %q %s has %d slots for %d scenes", when, tr.Name(), l.Parent.Name, len(l.Children), n)
				}
			}
		}
	}
	run(t, s, AddScene(1, "Mid"))
	check("add")
	run(t, s, RemoveScene("Intro", true))
	check("remove")
	// the validator catches a list that is one short
	l := s.Tracks()[0].Node
	for _, tr := range s.Tracks() {
		if tr.Kind() == "MidiTrack" {
			l = tr.Node.Find("DeviceChain/FreezeSequencer/ClipSlotList")
			break
		}
	}
	l.RemoveChild(l.Children[0])
	rep := validate.Run(s, validate.Options{})
	found := false
	for _, f := range rep.Findings {
		found = found || f.Code == "slot_count_mismatch"
	}
	if !found {
		t.Fatalf("validator missed the short freeze list: %+v", rep.Findings)
	}
}
