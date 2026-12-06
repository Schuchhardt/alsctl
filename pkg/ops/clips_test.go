package ops

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

func TestListAndReadClips(t *testing.T) {
	s := song(t)
	list, err := ListClips(s, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range list {
		got = append(got, c.Track+" "+c.Selector+" "+c.Name)
	}
	want := "Kick slot:1 Riff|Kick arr:0 Kick A|Kick arr:1 Kick B"
	if strings.Join(got, "|") != want {
		t.Fatalf("clips %q, want %q", strings.Join(got, "|"), want)
	}
	if list[0].Scene != "Drop" || list[2].Start == nil || *list[2].Start != 32 || list[2].Length != 16 || list[2].Notes != 2 {
		t.Fatalf("clip info %+v %+v", list[0], list[2])
	}
	for _, sel := range []string{"Kick B", "arr:1", "at:40", "at:32"} {
		c, err := ReadClip(s, "Kick", sel)
		if err != nil || c.Name != "Kick B" {
			t.Fatalf("%s: %v %q", sel, err, c.Name)
		}
	}
	c, _ := ReadClip(s, "Kick", "slot:Drop")
	if c.Name != "Riff" || c.Scene == nil || *c.Scene != "Drop" || len(c.Notes) != 1 || c.Notes[0].Pitch != 60 {
		t.Fatalf("session clip %+v", c)
	}
	for _, sel := range []string{"at:20", "slot:Intro", "arr:5", "Nope"} {
		if _, err := ReadClip(s, "Kick", sel); err == nil {
			t.Fatalf("%s: no error", sel)
		}
	}
	if _, err := ListClips(s, "Vox"); err == nil {
		t.Fatal("clips of an audio track")
	}
}

func notesOf(t *testing.T, s *als.LiveSet, track, clip string) []Note {
	t.Helper()
	c, err := ReadClip(s, track, clip)
	if err != nil {
		t.Fatal(err)
	}
	return c.Notes
}

func TestAddClip(t *testing.T) {
	s := song(t)
	notes := []Note{{Pitch: 42, StartTime: 0.5, Duration: 0.25, Velocity: 90}, {Pitch: 42, StartTime: 0, Duration: 0.25, Velocity: 100},
		{Pitch: 46, StartTime: 1, Duration: 0.5, Velocity: 80, Mute: true, Probability: f64(0.5)}}
	run(t, s, AddClip("Hat", Clip{Start: f64(16), Length: 8, Name: "Hats", Notes: notes}, AddOptions{}))
	c, err := ReadClip(s, "Hat", "Hats")
	if err != nil {
		t.Fatal(err)
	}
	if *c.Start != 16 || c.Length != 8 || c.Loop.End != 8 || !c.Loop.On || *c.Color != 3 || len(c.Notes) != 3 {
		t.Fatalf("clip %+v", c)
	}
	if c.Notes[0].StartTime != 0 || !c.Notes[2].Mute || *c.Notes[2].Probability != 0.5 {
		t.Fatalf("notes %+v", c.Notes)
	}
	n := c.Notes
	// ids: one KeyTrack per pitch, NoteIds unique, generator past them
	clip, _ := findClip(s, mustTrack(t, s, "Hat"), "Hats")
	if kts := clip.Node.FindAll("Notes/KeyTracks/KeyTrack"); len(kts) != 2 || valueOf(kts[0], "MidiKey") != "42" {
		t.Fatalf("key tracks %d", len(kts))
	}
	if v := valueOf(clip.Node, "Notes/NoteIdGenerator/NextId"); v != "4" {
		t.Fatalf("NextId %s", v)
	}
	if clip.Node.Attrs[0].Raw != "0" { // first clip of the lane gets list id 0
		t.Fatalf("clip Id %s", clip.Node.Attrs[0].Raw)
	}
	// overlaps are refused, or replace the overlapped clip
	if _, err := Check(s, AddClip("Hat", Clip{Start: f64(20), Length: 4, Notes: n}, AddOptions{})); err == nil || !strings.Contains(err.Error(), "overlaps") {
		t.Fatalf("overlap: %v", err)
	}
	r := run(t, s, AddClip("Hat", Clip{Start: f64(20), Length: 4, Name: "Fill", Notes: n}, AddOptions{Replace: true}))
	if len(r.Warnings) == 0 {
		t.Fatal("no warning on replace")
	}
	if l, _ := ListClips(s, "Hat"); len(l) != 1 || l[0].Name != "Fill" {
		t.Fatalf("after replace %+v", l)
	}
	// insertion keeps time order
	run(t, s, AddClip("Kick", Clip{Start: f64(16), Length: 16, Name: "Mid", Notes: n}, AddOptions{}))
	var order []string
	l, _ := ListClips(s, "Kick")
	for _, c := range l {
		order = append(order, c.Name)
	}
	if strings.Join(order, ",") != "Riff,Kick A,Mid,Kick B" {
		t.Fatalf("order %v", order)
	}
	// session slot, scene by name; an occupied slot needs Replace
	run(t, s, AddClip("Hat", Clip{Scene: str("Intro"), Name: "Loop", Notes: n, Loop: &Loop{Start: 0, End: 2, On: true}}, AddOptions{}))
	c, _ = ReadClip(s, "Hat", "slot:Intro")
	if c.Length != 2 || c.Name != "Loop" {
		t.Fatalf("session clip %+v", c)
	}
	if _, err := Check(s, AddClip("Kick", Clip{Scene: str("Drop"), Notes: n}, AddOptions{})); err == nil {
		t.Fatal("occupied slot accepted")
	}
	// bad input
	for name, c := range map[string]Clip{
		"no place":   {Notes: n},
		"two places": {Start: f64(64), Scene: str("Intro"), Notes: n},
		"pitch":      {Start: f64(64), Notes: []Note{{Pitch: 128, Duration: 1, Velocity: 1}}},
		"velocity":   {Start: f64(64), Notes: []Note{{Pitch: 1, Duration: 1, Velocity: 0}}},
		"duration":   {Start: f64(64), Notes: []Note{{Pitch: 1, Duration: 0, Velocity: 1}}},
		"negative":   {Start: f64(-1), Notes: n},
		"loop":       {Start: f64(64), Notes: n, Loop: &Loop{Start: 2, End: 1}},
	} {
		if _, err := Check(s, AddClip("Hat", c, AddOptions{})); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Check(s, AddClip("Vox", Clip{Start: f64(0), Notes: n}, AddOptions{})); err == nil {
		t.Fatal("MIDI clip on an audio track")
	}
}

func mustTrack(t *testing.T, s *als.LiveSet, sel string) als.Track {
	t.Helper()
	tr, err := FindTrack(s, sel)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestOverlappingNotes(t *testing.T) {
	s := song(t)
	r := run(t, s, SetNotes("Kick", "Kick A", []Note{
		{Pitch: 36, StartTime: 0, Duration: 2, Velocity: 100},
		{Pitch: 36, StartTime: 1, Duration: 1, Velocity: 90},
		{Pitch: 36, StartTime: 3, Duration: 1, Velocity: 80},
		{Pitch: 36, StartTime: 3, Duration: 0.5, Velocity: 70},
	}, false))
	got := notesOf(t, s, "Kick", "Kick A")
	if len(got) != 3 || got[0].Duration != 1 || got[2].Velocity != 70 || len(r.Warnings) != 2 {
		t.Fatalf("notes %+v warnings %v", got, r.Warnings)
	}
}

func TestSetNotesAdd(t *testing.T) {
	s := song(t)
	tr := mustTrack(t, s, "Kick")
	before, _ := findClip(s, tr, "Kick B")
	ids := map[string]string{}
	for _, e := range before.Node.FindAll("Notes/KeyTracks/KeyTrack/Notes/MidiNoteEvent") {
		tm, _ := e.Attr("Time")
		id, _ := e.Attr("NoteId")
		ids[tm] = id
	}
	run(t, s, SetNotes("Kick", "Kick B", []Note{{Pitch: 36, StartTime: 2, Duration: 0.5, Velocity: 100}, {Pitch: 50, StartTime: 3, Duration: 1, Velocity: 64}}, true))
	after, _ := findClip(s, tr, "Kick B")
	if n := len(readNotes(after.Node)); n != 4 {
		t.Fatalf("%d notes", n)
	}
	for _, e := range after.Node.FindAll("Notes/KeyTracks/KeyTrack/Notes/MidiNoteEvent") {
		tm, _ := e.Attr("Time")
		id, _ := e.Attr("NoteId")
		if old, ok := ids[tm]; ok && old != id {
			t.Fatalf("note at %s changed id %s -> %s", tm, old, id)
		}
	}
	kts := after.Node.FindAll("Notes/KeyTracks/KeyTrack")
	if len(kts) != 3 || valueOf(kts[2], "MidiKey") != "50" {
		t.Fatalf("key tracks %d", len(kts))
	}
}

func TestRemoveClip(t *testing.T) {
	s := song(t)
	run(t, s, RemoveClip("Kick", "slot:Drop"))
	run(t, s, RemoveClip("Kick", "arr:0"))
	l, _ := ListClips(s, "Kick")
	if len(l) != 1 || l[0].Name != "Kick B" || l[0].Selector != "arr:0" {
		t.Fatalf("left %+v", l)
	}
	if n := len(mustTrack(t, s, "Kick").ClipSlots()); n != 2 {
		t.Fatalf("slots %d: removing a session clip keeps the slot", n)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	s := song(t)
	song1, err := ExportClips(s, "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(song1)
	var back Song
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	// import into a set whose clips were removed
	s2 := song(t)
	for _, sel := range []string{"slot:Drop", "arr:0", "arr:0"} {
		run(t, s2, RemoveClip("Kick", sel))
	}
	run(t, s2, ImportClips(back, AddOptions{}))
	song2, _ := ExportClips(s2, "")
	if !reflect.DeepEqual(song1, song2) {
		a, _ := json.Marshal(song1)
		b, _ := json.Marshal(song2)
		t.Fatalf("round trip differs:\n%s\n%s", a, b)
	}
	if _, err := Check(s2, ImportClips(Song{Clips: []Clip{{Track: "Kick", Start: f64(0), Notes: []Note{}}}}, AddOptions{})); err == nil {
		t.Fatal("import over an existing clip without replace")
	}
}

func TestBlankClipLayout(t *testing.T) {
	// a set without MIDI clips uses blankClip12; it must have every child the
	// skeleton fixture (from the schema of real sets) shows for MidiClip
	doc, err := xmltree.Parse([]byte(blankClip12))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../testdata/fixtures/skeleton12.xml")
	if err != nil {
		t.Fatal(err)
	}
	sk, err := xmltree.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var full *xmltree.Node
	sk.Root.Walk(func(n *xmltree.Node) bool {
		if n.Name == "MidiClip" && full == nil {
			full = n
		}
		return full == nil
	})
	var want, got []string
	for _, c := range full.Children {
		want = append(want, c.Name)
	}
	for _, c := range doc.Root.Children {
		got = append(got, c.Name)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("blank clip children\n%v\nskeleton\n%v", got, want)
	}
	// and the fallback works on a set with no MIDI clip at all
	s := song(t)
	for _, sel := range []string{"slot:Drop", "arr:0", "arr:0"} {
		run(t, s, RemoveClip("Kick", sel))
	}
	r := run(t, s, AddClip("Hat", Clip{Start: f64(0), Notes: []Note{{Pitch: 42, Duration: 1, Velocity: 100}}}, AddOptions{}))
	if len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "no MIDI clip") {
		t.Fatalf("warnings %v", r.Warnings)
	}
	if c, _ := ReadClip(s, "Hat", "arr:0"); c.Length != 4 || len(c.Notes) != 1 {
		t.Fatalf("clip %+v", c)
	}
}

func TestMIDIFile(t *testing.T) {
	notes := []Note{
		{Pitch: 36, StartTime: 0, Duration: 0.5, Velocity: 120},
		{Pitch: 38, StartTime: 1, Duration: 0.25, Velocity: 90, ReleaseVelocity: f64(30)},
		{Pitch: 36, StartTime: 0.5, Duration: 0.5, Velocity: 100}, // touches the first: off before on
		{Pitch: 40, StartTime: 2, Duration: 1, Velocity: 80, Mute: true},
	}
	b, muted := WriteMIDI(notes, MIDIExport{Name: "Beat", Tempo: 126, Numerator: 4, Denominator: 4, Length: 8})
	if muted != 1 {
		t.Fatalf("muted %d", muted)
	}
	f, err := ReadMIDI(b, MIDIOptions{Track: -1})
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "Beat" || f.Tempo != 126 || f.PPQ != 960 || f.Length != 8 || len(f.Warnings) != 0 {
		t.Fatalf("file %+v", f)
	}
	want := []Note{notes[0], notes[2], notes[1]}
	if !reflect.DeepEqual(f.Notes, want) {
		t.Fatalf("notes\n%+v\nwant\n%+v", f.Notes, want)
	}
	// channel filter, running status, note-on velocity 0, a format-1 file
	trk := func(ev ...byte) []byte {
		return append([]byte{'M', 'T', 'r', 'k', 0, 0, 0, byte(len(ev))}, ev...)
	}
	f1 := append([]byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 1, 0, 2, 0, 96},
		trk(0, 0xff, 0x51, 3, 0x07, 0xa1, 0x20, 0, 0xff, 0x2f, 0)...)
	f1 = append(f1, trk(0, 0x91, 60, 100, 48, 60, 0, 0, 0x90, 62, 50, 96, 0x80, 62, 0, 0, 0xff, 0x2f, 0)...)
	g, err := ReadMIDI(f1, MIDIOptions{Track: -1, Channel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if g.Tempo != 120 || len(g.Notes) != 1 || g.Notes[0].Pitch != 60 || g.Notes[0].Duration != 0.5 {
		t.Fatalf("format 1: %+v", g)
	}
	if g, _ := ReadMIDI(f1, MIDIOptions{Track: 1}); len(g.Notes) != 2 {
		t.Fatalf("all channels: %+v", g.Notes)
	}
	for name, bad := range map[string][]byte{
		"empty":    nil,
		"smpte":    {'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 0, 0, 1, 0xe7, 40},
		"format2":  {'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 2, 0, 1, 0, 96},
		"truncate": append([]byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 0, 0, 1, 0, 96}, 'M', 'T', 'r', 'k', 0, 0, 0, 9, 0),
	} {
		if _, err := ReadMIDI(bad, MIDIOptions{Track: -1}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestAutomation(t *testing.T) {
	s := song(t)
	env, err := ListEnvelopes(s, "Kick")
	if err != nil {
		t.Fatal(err)
	}
	if len(env) != 2 || env[0].Target != "volume" || env[1].Target != "Limiter/Ceiling" || len(env[0].Points) != 1 {
		t.Fatalf("envelopes %+v", env)
	}
	// replace an envelope, dB accepted for volume, steps allowed
	run(t, s, SetEnvelope("Kick", "", "volume", []Point{{8, "-6dB"}, {0, "1"}, {8, "0.25"}}, AutomationOptions{}))
	e, _ := ReadEnvelope(s, "Kick", "", "volume")
	if e.Default != "1" || len(e.Points) != 3 || e.Points[0].Time != 0 || e.Points[1].Value[:5] != "0.501" || e.Points[2].Value != "0.25" {
		t.Fatalf("volume %+v", e)
	}
	// create envelopes: a send, a switch, a device float, main tempo
	run(t, s, SetEnvelope("Kick", "", "send:A-Reverb", []Point{{0, "-inf dB"}, {16, "1"}}, AutomationOptions{}))
	run(t, s, SetEnvelope("Kick", "", "mute", []Point{{0, "on"}, {4, "false"}}, AutomationOptions{}))
	run(t, s, SetEnvelope("Kick", "Synth", "Cutoff", []Point{{0, "0"}, {4, "1"}}, AutomationOptions{}))
	run(t, s, SetEnvelope("main", "", "tempo", []Point{{0, "120"}, {64, "140"}}, AutomationOptions{}))
	env, _ = ListEnvelopes(s, "Kick")
	var targets []string
	for _, e := range env {
		targets = append(targets, e.Target+":"+e.Kind)
	}
	if strings.Join(targets, ",") != "volume:float,Limiter/Ceiling:float,send:A-Reverb:float,mute:bool,Synth/Cutoff:float" {
		t.Fatalf("targets %v", targets)
	}
	tr := mustTrack(t, s, "Kick")
	envs := tr.Node.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope")
	if envs[3].Find("Automation/Events").Children[1].Name != "BoolEvent" || envs[3].Attrs[0].Raw != "3" {
		t.Fatalf("mute envelope %s id %s", envs[3].Find("Automation/Events").Children[1].Name, envs[3].Attrs[0].Raw)
	}
	if e, _ := ReadEnvelope(s, "main", "", "tempo"); len(e.Points) != 2 || e.Default != "120" {
		t.Fatalf("tempo %+v", e)
	}
	// refusals
	for name, op := range map[string]Op{
		"range":     SetEnvelope("Kick", "", "pan", []Point{{0, "2"}}, AutomationOptions{}),
		"negative":  SetEnvelope("Kick", "", "pan", []Point{{-1, "0"}}, AutomationOptions{}),
		"dB on pan": SetEnvelope("Kick", "", "pan", []Point{{0, "-6dB"}}, AutomationOptions{}),
		"tempo":     SetEnvelope("main", "", "tempo", []Point{{0, "1000"}}, AutomationOptions{}),
		"timesig":   SetEnvelope("main", "", "timesignature", []Point{{0, "201"}}, AutomationOptions{}),
		"enum":      SetEnvelope("Kick", "Limiter", "Lookahead", []Point{{0, "1"}}, AutomationOptions{}),
		"no param":  SetEnvelope("Kick", "Limiter", "Nope", []Point{{0, "1"}}, AutomationOptions{}),
		"no points": SetEnvelope("Kick", "", "pan", nil, AutomationOptions{}),
	} {
		if _, err := Check(s, op); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	run(t, s, SetEnvelope("Kick", "Limiter", "Lookahead", []Point{{0, "1"}}, AutomationOptions{ParamOptions{Unverified: true}}))
	// removal; tempo keeps its envelope with the default event
	run(t, s, RemoveEnvelope("Kick", "", "mute"))
	run(t, s, RemoveEnvelope("main", "", "tempo"))
	if e, _ := ReadEnvelope(s, "main", "", "tempo"); len(e.Points) != 0 || e.Default != "120" {
		t.Fatalf("tempo after rm %+v", e)
	}
	if rep := validate.Run(s, validate.Options{}); rep.Worst() >= validate.High {
		t.Fatalf("%+v", rep.Findings)
	}
	if _, err := Check(s, RemoveEnvelope("Kick", "", "mute")); err == nil {
		t.Fatal("removing a missing envelope")
	}
}

func TestValidatorTimelines(t *testing.T) {
	for name, tc := range map[string]struct {
		code string
		edit func(s *als.LiveSet)
	}{
		"overlap": {"arrangement_clips_overlap", func(s *als.LiveSet) {
			ev := arrEvents(mustTrack(t, s, "Kick"))
			ev.Children[1].Find("CurrentStart").SetValue("8")
		}},
		"notes": {"notes_overlap", func(s *als.LiveSet) {
			c, _ := findClip(s, mustTrack(t, s, "Kick"), "Kick A")
			c.Node.FindAll("Notes/KeyTracks/KeyTrack/Notes/MidiNoteEvent")[0].SetAttr("Duration", "4")
		}},
		"envelope": {"envelope_events_unsorted", func(s *als.LiveSet) {
			ev := mustTrack(t, s, "Kick").Node.Find("AutomationEnvelopes/Envelopes/AutomationEnvelope/Automation/Events")
			ev.Children[1].SetAttr("Time", "-70000000")
		}},
	} {
		s := song(t)
		tc.edit(s)
		found := false
		for _, f := range validate.Run(s, validate.Options{}).Findings {
			found = found || f.Code == tc.code
		}
		if !found {
			t.Errorf("%s: no %s finding", name, tc.code)
		}
	}
}

// TestCorpusClips exports every MIDI clip of each set under $ALSCTL_CORPUS,
// removes them and imports them back (in memory), and requires the same
// export, a clean validator, and every clip's .mid round trip.
func TestCorpusClips(t *testing.T) {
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
	sets, clips, notes, envs := 0, 0, 0, 0
	var worst time.Duration
	for _, p := range paths {
		s, err := als.Open(p)
		if err != nil || s.Version.Live() != "12.0" {
			continue
		}
		sets++
		before, err := ExportClips(s, "")
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if len(before.Clips) == 0 {
			continue
		}
		for _, c := range before.Clips {
			notes += len(c.Notes)
			var live []Note
			for _, n := range c.Notes {
				if !n.Mute {
					live = append(live, n)
				}
			}
			b, _ := WriteMIDI(c.Notes, MIDIExport{})
			f, err := ReadMIDI(b, MIDIOptions{Track: -1})
			if err != nil || len(f.Notes) != len(live) {
				t.Errorf("%s clip %q: .mid round trip %v, %d of %d notes", filepath.Base(p), c.Name, err, len(f.Notes), len(live))
			}
		}
		// clear every MIDI clip, then import them all in one transaction
		clear := func(ls *als.LiveSet) {
			for _, tr := range ls.Tracks() {
				if tr.Kind() != "MidiTrack" {
					continue
				}
				for _, sl := range tr.ClipSlots() {
					if v := sl.Find("ClipSlot/Value"); v != nil {
						v.Children = nil
					}
				}
				if ev := arrEvents(tr); ev != nil {
					ev.Children = nil
				}
			}
		}
		// the factory copies a clip of the set before they are all cleared
		var blank *clipFactory
		if blank, err = newClipFactory(s, &Result{}); err != nil {
			t.Fatal(err)
		}
		clear(s)
		start := time.Now()
		_, err = Check(s, func(ls *als.LiveSet) (Result, error) {
			var r Result
			for i, c := range before.Clips {
				tr, err := midiTrack(ls, c.Track)
				if err != nil {
					return r, err
				}
				if err := placeClip(ls, &r, blank, tr, c, AddOptions{}); err != nil {
					return r, fmt.Errorf("clip %d: %w", i, err)
				}
			}
			blank.commit()
			return r, nil
		})
		worst = max(worst, time.Since(start))
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(p), err)
			continue
		}
		after, _ := ExportClips(s, "")
		if !reflect.DeepEqual(before, after) {
			t.Errorf("%s: clips differ after re-import", filepath.Base(p))
		}
		clips += len(before.Clips)
		// automation: rewrite every envelope with its own points
		for _, tr := range s.Tracks() {
			list, _ := ListEnvelopes(s, "id:"+itoa(tr.ID()))
			for _, e := range list {
				if len(e.Points) == 0 || e.Curved > 0 || strings.HasPrefix(e.Target, "pointee") || strings.Contains(e.Target, "(in a rack)") {
					continue
				}
				dev, param := "", e.Target
				if i := strings.Index(e.Target, "/"); i > 0 && !strings.HasPrefix(e.Target, "send:") {
					dev, param = e.Target[:i], e.Target[i+1:]
				}
				if _, err := Check(s, SetEnvelope("id:"+itoa(tr.ID()), dev, param, e.Points, AutomationOptions{ParamOptions{Unverified: true}})); err != nil {
					// ambiguous device names are expected; anything else is not
					if !strings.Contains(err.Error(), "several devices") {
						t.Errorf("%s %s: %v", filepath.Base(p), e.Target, err)
					}
					continue
				}
				got, _ := ReadEnvelope(s, "id:"+itoa(tr.ID()), dev, param)
				if !samePoints(got.Points, e.Points) {
					t.Errorf("%s %s: points differ after rewrite", filepath.Base(p), e.Target)
				}
				envs++
			}
		}
	}
	t.Logf("%d sets, %d clips (%d notes) re-imported, slowest import %v, %d envelopes rewritten", sets, clips, notes, worst, envs)
}

// samePoints compares values as numbers: Live writes 1.492537279e-05 where
// alsctl writes 0.00001492537279.
func samePoints(a, b []Point) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, e1 := strconv.ParseFloat(a[i].Value, 64)
		y, e2 := strconv.ParseFloat(b[i].Value, 64)
		if a[i].Time != b[i].Time || (a[i].Value != b[i].Value && (e1 != nil || e2 != nil || x != y)) {
			return false
		}
	}
	return true
}

// BenchmarkImportClips imports 64 clips of 64 notes each (4,096 notes) into
// the fixture in one validated transaction.
func BenchmarkImportClips(b *testing.B) {
	var sg Song
	for i := 0; i < 64; i++ {
		c := Clip{Track: "Hat", Start: f64(float64(i * 16)), Length: 16}
		for k := 0; k < 64; k++ {
			c.Notes = append(c.Notes, Note{Pitch: 36 + k%12, StartTime: float64(k) / 4, Duration: 0.25, Velocity: 100})
		}
		sg.Clips = append(sg.Clips, c)
	}
	for i := 0; i < b.N; i++ {
		s := song(b)
		if _, err := Check(s, ImportClips(sg, AddOptions{})); err != nil {
			b.Fatal(err)
		}
	}
}
