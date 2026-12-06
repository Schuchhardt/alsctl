package ops

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// Note is one MIDI note, named as Live's API names note fields (and as the
// live tools take them). StartTime is in beats from the start of the clip's
// content.
type Note struct {
	Pitch     int     `json:"pitch"`
	StartTime float64 `json:"start_time"`
	Duration  float64 `json:"duration"`
	Velocity  float64 `json:"velocity"`
	// Mute is a disabled note (IsEnabled false).
	Mute              bool     `json:"mute,omitempty"`
	Probability       *float64 `json:"probability,omitempty"`
	VelocityDeviation *float64 `json:"velocity_deviation,omitempty"`
	ReleaseVelocity   *float64 `json:"release_velocity,omitempty"`
}

// Loop is a clip's loop brace. When looping is off, Start and End are the
// clip's start and end markers (hypothesis, see docs/format.md).
type Loop struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	On    bool    `json:"on"`
}

// Clip is a MIDI clip as alsctl reads and writes it. Exactly one of Start
// (arrangement position in beats) and Scene (session slot) places it.
type Clip struct {
	Track  string   `json:"track,omitempty"`
	Start  *float64 `json:"start,omitempty"`
	Scene  *string  `json:"scene,omitempty"`
	Length float64  `json:"length,omitempty"`
	Name   string   `json:"name,omitempty"`
	Color  *int     `json:"color,omitempty"`
	Loop   *Loop    `json:"loop,omitempty"`
	Notes  []Note   `json:"notes"`
}

// Song is a set of clips, the format of clip import and clip export.
type Song struct {
	Clips []Clip `json:"clips"`
}

// ClipInfo describes a clip for listings.
type ClipInfo struct {
	Track string `json:"track"`
	// Where is "session" or "arrangement".
	Where string `json:"where"`
	// Index is the slot index (session) or the position among the track's
	// arrangement clips, in time order.
	Index  int      `json:"index"`
	Scene  string   `json:"scene,omitempty"`
	Start  *float64 `json:"start,omitempty"`
	Length float64  `json:"length"`
	Name   string   `json:"name"`
	Color  int      `json:"color"`
	Loop   Loop     `json:"loop"`
	Notes  int      `json:"notes"`
	// Selector selects this clip in other clip commands.
	Selector string `json:"selector"`
}

// clipRef is a clip located on a track.
type clipRef struct {
	Track   als.Track
	Node    *xmltree.Node
	Session bool
	Index   int
	Slot    *xmltree.Node // the ClipSlot/ClipSlot/Value element (session)
}

func (c clipRef) selector() string {
	if c.Session {
		return "slot:" + strconv.Itoa(c.Index)
	}
	return "arr:" + strconv.Itoa(c.Index)
}

func (c clipRef) describe() string {
	where := fmt.Sprintf("arrangement clip %d", c.Index)
	if c.Session {
		where = fmt.Sprintf("session slot %d", c.Index)
	}
	return fmt.Sprintf("%s %q on track %q", where, valueOf(c.Node, "Name"), c.Track.Name())
}

func arrEvents(t als.Track) *xmltree.Node {
	return t.Node.Find("DeviceChain/MainSequencer/ClipTimeable/ArrangerAutomation/Events")
}

func midiTrack(s *als.LiveSet, sel string) (als.Track, error) {
	t, err := FindTrack(s, sel)
	if err != nil {
		return t, err
	}
	if t.Kind() != "MidiTrack" {
		return t, fmt.Errorf("track %q is a %s: MIDI clips live on MIDI tracks", t.Name(), t.Kind())
	}
	return t, nil
}

func trackClips(t als.Track) []clipRef {
	var out []clipRef
	for i, sl := range t.ClipSlots() {
		v := sl.Find("ClipSlot/Value")
		if v == nil {
			continue
		}
		for _, c := range v.Children {
			if c.Name == "MidiClip" {
				out = append(out, clipRef{Track: t, Node: c, Session: true, Index: i, Slot: v})
			}
		}
	}
	if ev := arrEvents(t); ev != nil {
		i := 0
		for _, c := range ev.Children {
			if c.Name == "MidiClip" {
				out = append(out, clipRef{Track: t, Node: c, Index: i})
				i++
			}
		}
	}
	return out
}

func num(n *xmltree.Node, path string) float64 {
	f, _ := strconv.ParseFloat(valueOf(n, path), 64)
	return f
}

// findClip resolves a clip selector on a MIDI track: "slot:SCENE" (a scene
// name or index), "arr:N" (the Nth arrangement clip in time order), "at:BEATS"
// (the arrangement clip playing at that time), or an exact, unique clip name.
func findClip(s *als.LiveSet, t als.Track, sel string) (clipRef, error) {
	clips := trackClips(t)
	switch {
	case strings.HasPrefix(sel, "slot:"):
		i, err := FindScene(s, strings.TrimPrefix(sel, "slot:"))
		if err != nil {
			return clipRef{}, err
		}
		for _, c := range clips {
			if c.Session && c.Index == i {
				return c, nil
			}
		}
		return clipRef{}, fmt.Errorf("track %q has no clip in slot %d", t.Name(), i)
	case strings.HasPrefix(sel, "arr:"):
		i, err := strconv.Atoi(strings.TrimPrefix(sel, "arr:"))
		if err != nil {
			return clipRef{}, fmt.Errorf("bad arrangement clip index in %q", sel)
		}
		for _, c := range clips {
			if !c.Session && c.Index == i {
				return c, nil
			}
		}
		return clipRef{}, fmt.Errorf("track %q has no arrangement clip %d", t.Name(), i)
	case strings.HasPrefix(sel, "at:"):
		at, err := strconv.ParseFloat(strings.TrimPrefix(sel, "at:"), 64)
		if err != nil {
			return clipRef{}, fmt.Errorf("bad time in %q", sel)
		}
		for _, c := range clips {
			if !c.Session && num(c.Node, "CurrentStart") <= at && at < num(c.Node, "CurrentEnd") {
				return c, nil
			}
		}
		return clipRef{}, fmt.Errorf("no arrangement clip of track %q plays at beat %s", t.Name(), ftoa(at))
	}
	var hits []clipRef
	for _, c := range clips {
		if valueOf(c.Node, "Name") == sel {
			hits = append(hits, c)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return clipRef{}, fmt.Errorf("track %q has no clip named %q (use slot:SCENE, arr:N or at:BEATS)", t.Name(), sel)
	}
	var where []string
	for _, h := range hits {
		where = append(where, h.selector())
	}
	return clipRef{}, fmt.Errorf("%d clips of track %q are named %q: %s", len(hits), t.Name(), sel, strings.Join(where, ", "))
}

func readLoop(clip *xmltree.Node) Loop {
	return Loop{Start: num(clip, "Loop/LoopStart"), End: num(clip, "Loop/LoopEnd"), On: valueOf(clip, "Loop/LoopOn") == "true"}
}

func info(s *als.LiveSet, c clipRef) ClipInfo {
	ci := ClipInfo{Track: c.Track.Name(), Index: c.Index, Name: valueOf(c.Node, "Name"), Loop: readLoop(c.Node),
		Length: num(c.Node, "CurrentEnd") - num(c.Node, "CurrentStart"), Selector: c.selector()}
	ci.Color, _ = strconv.Atoi(valueOf(c.Node, "Color"))
	ci.Notes = len(c.Node.FindAll("Notes/KeyTracks/KeyTrack/Notes/MidiNoteEvent"))
	if c.Session {
		ci.Where = "session"
		if sc := s.Scenes(); c.Index < len(sc) {
			ci.Scene = valueOf(sc[c.Index], "Name")
		}
	} else {
		ci.Where = "arrangement"
		st := num(c.Node, "CurrentStart")
		ci.Start = &st
	}
	return ci
}

// ListClips lists the MIDI clips of a track, or of every MIDI track when
// trackSel is empty: session clips by slot, then arrangement clips by time.
func ListClips(s *als.LiveSet, trackSel string) ([]ClipInfo, error) {
	var tracks []als.Track
	if trackSel == "" {
		for _, t := range s.Tracks() {
			if t.Kind() == "MidiTrack" {
				tracks = append(tracks, t)
			}
		}
	} else {
		t, err := midiTrack(s, trackSel)
		if err != nil {
			return nil, err
		}
		tracks = []als.Track{t}
	}
	out := []ClipInfo{}
	for _, t := range tracks {
		for _, c := range trackClips(t) {
			out = append(out, info(s, c))
		}
	}
	return out, nil
}

func readNotes(clip *xmltree.Node) []Note {
	var out []Note
	for _, kt := range clip.FindAll("Notes/KeyTracks/KeyTrack") {
		key, _ := strconv.Atoi(valueOf(kt, "MidiKey"))
		for _, e := range kt.FindAll("Notes/MidiNoteEvent") {
			f := func(a string) float64 {
				v, _ := e.Attr(a)
				x, _ := strconv.ParseFloat(v, 64)
				return x
			}
			n := Note{Pitch: key, StartTime: f("Time"), Duration: f("Duration"), Velocity: f("Velocity")}
			if v, _ := e.Attr("IsEnabled"); v == "false" {
				n.Mute = true
			}
			if v, ok := e.Attr("Probability"); ok && v != "1" {
				x := f("Probability")
				n.Probability = &x
			}
			if v, ok := e.Attr("VelocityDeviation"); ok && v != "0" {
				x := f("VelocityDeviation")
				n.VelocityDeviation = &x
			}
			if v, ok := e.Attr("OffVelocity"); ok && v != "64" {
				x := f("OffVelocity")
				n.ReleaseVelocity = &x
			}
			out = append(out, n)
		}
	}
	sortNotes(out)
	return out
}

func sortNotes(ns []Note) {
	sort.SliceStable(ns, func(i, j int) bool {
		if ns[i].StartTime != ns[j].StartTime {
			return ns[i].StartTime < ns[j].StartTime
		}
		return ns[i].Pitch < ns[j].Pitch
	})
}

func clipData(s *als.LiveSet, c clipRef) Clip {
	ci := info(s, c)
	l := ci.Loop
	cl := Clip{Track: ci.Track, Length: ci.Length, Name: ci.Name, Color: &ci.Color, Loop: &l, Notes: readNotes(c.Node)}
	if c.Session {
		sc := ci.Scene
		if sc == "" || ambiguousScene(s, sc) {
			sc = strconv.Itoa(c.Index)
		}
		cl.Scene = &sc
	} else {
		cl.Start = ci.Start
	}
	if cl.Notes == nil {
		cl.Notes = []Note{}
	}
	return cl
}

func ambiguousScene(s *als.LiveSet, name string) bool {
	n := 0
	for _, sc := range s.Scenes() {
		if valueOf(sc, "Name") == name {
			n++
		}
	}
	if n > 1 {
		return true
	}
	_, err := strconv.Atoi(name)
	return err == nil
}

// ReadClip returns one clip with its notes.
func ReadClip(s *als.LiveSet, trackSel, clipSel string) (Clip, error) {
	t, err := midiTrack(s, trackSel)
	if err != nil {
		return Clip{}, err
	}
	c, err := findClip(s, t, clipSel)
	if err != nil {
		return Clip{}, err
	}
	return clipData(s, c), nil
}

// ExportClips returns every MIDI clip of a track (or of every MIDI track when
// trackSel is empty) in the format ImportClips reads.
func ExportClips(s *als.LiveSet, trackSel string) (Song, error) {
	var tracks []als.Track
	if trackSel == "" {
		for _, t := range s.Tracks() {
			if t.Kind() == "MidiTrack" {
				tracks = append(tracks, t)
			}
		}
	} else {
		t, err := midiTrack(s, trackSel)
		if err != nil {
			return Song{}, err
		}
		tracks = []als.Track{t}
	}
	names := map[string]int{}
	for _, t := range s.Tracks() {
		names[t.Name()]++
	}
	song := Song{Clips: []Clip{}}
	for _, t := range tracks {
		for _, c := range trackClips(t) {
			cl := clipData(s, c)
			if _, err := strconv.Atoi(cl.Track); names[cl.Track] > 1 || err == nil || strings.HasPrefix(cl.Track, "id:") {
				cl.Track = "id:" + itoa(t.ID())
			}
			song.Clips = append(song.Clips, cl)
		}
	}
	return song, nil
}

// ---- writing ----

// checkNotes validates notes and resolves overlaps the way Live stores them:
// notes of one pitch never overlap (in every set seen), so an earlier note is
// cut where the next one of the same pitch starts, and of two notes at the
// same time and pitch the last one given wins.
func checkNotes(r *Result, notes []Note, what string) ([]Note, error) {
	bad := func(i int, f string, a ...any) error {
		return fmt.Errorf("%s note %d: %s", what, i, fmt.Sprintf(f, a...))
	}
	ok := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	for i, n := range notes {
		switch {
		case n.Pitch < 0 || n.Pitch > 127:
			return nil, bad(i, "pitch %d out of 0..127", n.Pitch)
		case !ok(n.StartTime) || n.StartTime < 0:
			return nil, bad(i, "start_time %v must be 0 or later", n.StartTime)
		case !ok(n.Duration) || n.Duration <= 0:
			return nil, bad(i, "duration %v must be positive", n.Duration)
		case !ok(n.Velocity) || n.Velocity < 1 || n.Velocity > 127:
			return nil, bad(i, "velocity %v out of 1..127", n.Velocity)
		case n.Probability != nil && (!ok(*n.Probability) || *n.Probability < 0 || *n.Probability > 1):
			return nil, bad(i, "probability %v out of 0..1", *n.Probability)
		case n.VelocityDeviation != nil && (!ok(*n.VelocityDeviation) || *n.VelocityDeviation < -127 || *n.VelocityDeviation > 127):
			return nil, bad(i, "velocity_deviation %v out of -127..127", *n.VelocityDeviation)
		case n.ReleaseVelocity != nil && (!ok(*n.ReleaseVelocity) || *n.ReleaseVelocity < 0 || *n.ReleaseVelocity > 127):
			return nil, bad(i, "release_velocity %v out of 0..127", *n.ReleaseVelocity)
		}
	}
	byPitch := map[int][]int{}
	for i, n := range notes {
		byPitch[n.Pitch] = append(byPitch[n.Pitch], i)
	}
	drop := map[int]bool{}
	dups, cut := 0, 0
	out := append([]Note(nil), notes...)
	for _, idx := range byPitch {
		sort.SliceStable(idx, func(a, b int) bool { return out[idx[a]].StartTime < out[idx[b]].StartTime })
		for k := 0; k+1 < len(idx); k++ {
			a, b := &out[idx[k]], out[idx[k+1]]
			switch {
			case a.StartTime == b.StartTime:
				drop[idx[k]] = true
				dups++
			case a.StartTime+a.Duration > b.StartTime+1e-6: // float rounding is not an overlap
				a.Duration = b.StartTime - a.StartTime
				cut++
			}
		}
	}
	if dups > 0 {
		r.warnf("%s: %d notes started at the same time and pitch as a later one in the list and were dropped", what, dups)
	}
	if cut > 0 {
		r.warnf("%s: %d notes overlapped the next note of the same pitch and were shortened (Live never stores such overlaps)", what, cut)
	}
	res := out[:0:0]
	for i, n := range out {
		if !drop[i] {
			res = append(res, n)
		}
	}
	return res, nil
}

func noteEvent(n Note, id int64) *xmltree.Node {
	opt := func(p *float64, def string) string {
		if p == nil {
			return def
		}
		return ftoa(*p)
	}
	e := &xmltree.Node{Name: "MidiNoteEvent"}
	e.SetAttr("Time", ftoa(n.StartTime))
	e.SetAttr("Duration", ftoa(n.Duration))
	e.SetAttr("Velocity", ftoa(n.Velocity))
	e.SetAttr("VelocityDeviation", opt(n.VelocityDeviation, "0"))
	e.SetAttr("OffVelocity", opt(n.ReleaseVelocity, "64"))
	e.SetAttr("Probability", opt(n.Probability, "1"))
	e.SetAttr("IsEnabled", strconv.FormatBool(!n.Mute))
	e.SetAttr("NoteId", itoa(id))
	return e
}

func leaf(name, v string) *xmltree.Node {
	n := &xmltree.Node{Name: name}
	n.SetValue(v)
	return n
}

// writeNotes replaces a clip's notes: one KeyTrack per pitch in ascending
// order, notes in time order, NoteIds from the clip's NoteIdGenerator.
func writeNotes(r *Result, clip *xmltree.Node, notes []Note, what string) error {
	kts := clip.Find("Notes/KeyTracks")
	gen := clip.Find("Notes/NoteIdGenerator/NextId")
	if kts == nil || gen == nil {
		return fmt.Errorf("%s has no Notes/KeyTracks or NoteIdGenerator", what)
	}
	if ev := clip.Find("Notes/PerNoteEventStore/EventLists"); ev != nil && len(ev.Children) > 0 {
		r.warnf("%s: its per-note expression (MPE) data was dropped with the old notes", what)
		ev.Children = nil
	}
	if pg := clip.Find("Notes/NoteProbabilityGroups"); pg != nil && len(pg.Children) > 0 {
		r.warnf("%s: its note probability groups were dropped with the old notes", what)
		pg.Children = nil
	}
	next, err := strconv.ParseInt(gen.Value(), 10, 64)
	if err != nil || next < 1 {
		next = 1
	}
	if old, err := ids.NextNoteID(clip); err == nil && old > next {
		next = old
	}
	byPitch := map[int][]Note{}
	var pitches []int
	for _, n := range notes {
		if _, ok := byPitch[n.Pitch]; !ok {
			pitches = append(pitches, n.Pitch)
		}
		byPitch[n.Pitch] = append(byPitch[n.Pitch], n)
	}
	sort.Ints(pitches)
	kts.Children = nil
	for i, p := range pitches {
		ns := byPitch[p]
		sort.SliceStable(ns, func(a, b int) bool { return ns[a].StartTime < ns[b].StartTime })
		kt := &xmltree.Node{Name: "KeyTrack"}
		kt.SetAttr("Id", strconv.Itoa(i))
		list := &xmltree.Node{Name: "Notes"}
		for _, n := range ns {
			list.AppendChild(noteEvent(n, next))
			next++
		}
		kt.AppendChild(list)
		kt.AppendChild(leaf("MidiKey", strconv.Itoa(p)))
		kts.AppendChild(kt)
	}
	gen.SetValue(itoa(next))
	return nil
}

// clipFactory makes blank clips for one operation: a clip of the set with
// its notes, envelopes and per-clip state cleared, or Live 12.0's clip layout
// when the set has no MIDI clip.
type clipFactory struct {
	s     *als.LiveSet
	blank *xmltree.Node
	alloc *ids.Allocator
}

func newClipFactory(s *als.LiveSet, r *Result) (*clipFactory, error) {
	var src *xmltree.Node
	s.LiveSetNode().Child("Tracks").Walk(func(n *xmltree.Node) bool {
		if src != nil {
			return false
		}
		if n.Name == "MidiClip" {
			src = n
			return false
		}
		return true
	})
	f := &clipFactory{s: s}
	if src != nil {
		f.blank = src.Clone()
	} else {
		if s.Version.Live() != "12.0" {
			return nil, fmt.Errorf("the set has no MIDI clip to copy the clip layout from, and alsctl only knows Live 12.0's (this set is %s)", s.Version.MinorVersion)
		}
		doc, err := xmltree.Parse([]byte(blankClip12))
		if err != nil {
			return nil, err
		}
		f.blank = doc.Root
		r.warnf("the set had no MIDI clip to copy: new clips use the layout of every Live 12.0 clip alsctl learned from")
	}
	b := f.blank
	b.Parent = nil
	b.ResetLayout()
	for _, c := range []struct{ path, v string }{
		{"LomId", "0"}, {"LomIdView", "0"}, {"Annotation", ""}, {"Disabled", "false"},
		{"ScrollerTimePreserver/LeftTime", "0"}, {"ScrollerTimePreserver/RightTime", "0"},
		{"TimeSelection/AnchorTime", "0"}, {"TimeSelection/OtherTime", "0"},
		{"Legato", "false"}, {"Ram", "false"}, {"GrooveSettings/GrooveId", "-1"},
		{"FollowAction/FollowActionEnabled", "false"}, {"TakeId", "0"},
		{"Notes/NoteIdGenerator/NextId", "1"}, {"Notes/ProbabilityGroupIdGenerator/NextId", "1"},
		{"BankSelectCoarse", "-1"}, {"BankSelectFine", "-1"}, {"ProgramChange", "-1"},
		{"Loop/StartRelative", "0"},
	} {
		if n := b.Find(c.path); n != nil {
			n.SetValue(c.v)
		}
	}
	for _, p := range []string{"Envelopes/Envelopes", "Notes/KeyTracks", "Notes/PerNoteEventStore/EventLists", "Notes/NoteProbabilityGroups"} {
		if n := b.Find(p); n != nil {
			n.Children = nil
		}
	}
	if b.Find("Notes/KeyTracks") == nil || b.Find("Notes/NoteIdGenerator/NextId") == nil || b.Find("Loop/LoopEnd") == nil {
		return nil, fmt.Errorf("the set's MIDI clips lack Loop or Notes/KeyTracks: alsctl does not know this clip layout")
	}
	hasPointee := false
	b.Walk(func(n *xmltree.Node) bool {
		if ids.IsPointeeTag(n.Name) {
			hasPointee = true
		}
		return !hasPointee
	})
	if hasPointee {
		f.alloc = ids.NewAllocator(ids.Build(s.Doc.Root))
	}
	return f, nil
}

func (f *clipFactory) make() (*xmltree.Node, error) {
	if f.alloc == nil {
		return f.blank.Clone(), nil
	}
	c, _, err := ids.CloneSubtree(f.blank, f.alloc, ids.CloneOptions{})
	return c, err
}

func (f *clipFactory) commit() {
	if f.alloc != nil {
		f.alloc.Commit()
	}
}

// DefaultLength is a clip's length when none is given: the notes' end
// rounded up to a 4-beat bar, at least one bar.
func DefaultLength(notes []Note) float64 {
	var end float64
	for _, n := range notes {
		end = math.Max(end, n.StartTime+n.Duration)
	}
	return math.Max(4, math.Ceil(end/4)*4)
}

// AddOptions controls AddClip and ImportClips.
type AddOptions struct {
	// Replace deletes arrangement clips the new clip would overlap, and
	// replaces a session clip already in the slot.
	Replace bool
}

// placeClip fills a blank clip from c and puts it on track t.
func placeClip(s *als.LiveSet, r *Result, f *clipFactory, t als.Track, c Clip, opt AddOptions) error {
	if (c.Start == nil) == (c.Scene == nil) {
		return fmt.Errorf("a clip needs either start (arrangement, in beats) or scene (session slot)")
	}
	what := fmt.Sprintf("clip %q on track %q", c.Name, t.Name())
	notes, err := checkNotes(r, c.Notes, what)
	if err != nil {
		return err
	}
	var end float64
	for _, n := range notes {
		end = math.Max(end, n.StartTime+n.Duration)
	}
	length := c.Length
	if length == 0 {
		length = DefaultLength(notes)
		if c.Loop != nil {
			length = c.Loop.End - c.Loop.Start
		}
	}
	if math.IsNaN(length) || length <= 0 {
		return fmt.Errorf("%s: length must be positive", what)
	}
	loop := Loop{Start: 0, End: length, On: true}
	if c.Loop != nil {
		loop = *c.Loop
	}
	if math.IsNaN(loop.Start) || math.IsNaN(loop.End) || loop.Start < 0 || loop.End <= loop.Start {
		return fmt.Errorf("%s: loop end must come after loop start (and start at 0 or later)", what)
	}
	if loop.On && end > loop.End+1e-9 {
		r.warnf("%s: notes run until beat %s, past the loop end %s; Live will not play them", what, ftoa(end), ftoa(loop.End))
	}
	color, _ := strconv.Atoi(valueOf(t.Node, "Color"))
	if c.Color != nil {
		color = *c.Color
	}
	if color < 0 || color > 69 {
		return fmt.Errorf("%s: color %d out of Live's palette 0..69", what, color)
	}
	n, err := f.make()
	if err != nil {
		return err
	}
	set := func(path, v string) {
		if x := n.Find(path); x != nil {
			x.SetValue(v)
		}
	}
	set("Name", c.Name)
	set("Color", strconv.Itoa(color))
	set("Loop/LoopStart", ftoa(loop.Start))
	set("Loop/LoopEnd", ftoa(loop.End))
	set("Loop/LoopOn", strconv.FormatBool(loop.On))
	set("Loop/OutMarker", ftoa(loop.End))
	set("Loop/HiddenLoopStart", ftoa(loop.Start))
	set("Loop/HiddenLoopEnd", ftoa(loop.End))
	if err := writeNotes(r, n, notes, what); err != nil {
		return err
	}
	if c.Scene != nil {
		i, err := FindScene(s, *c.Scene)
		if err != nil {
			return err
		}
		slots := t.ClipSlots()
		if i >= len(slots) {
			return fmt.Errorf("track %q has no slot %d", t.Name(), i)
		}
		v := slots[i].Find("ClipSlot/Value")
		if v == nil {
			return fmt.Errorf("track %q slot %d has no ClipSlot/Value", t.Name(), i)
		}
		if len(v.Children) > 0 {
			if !opt.Replace {
				return fmt.Errorf("track %q slot %d already holds clip %q (--replace to overwrite it)", t.Name(), i, valueOf(v.Children[0], "Name"))
			}
			r.warnf("replaced clip %q in track %q slot %d", valueOf(v.Children[0], "Name"), t.Name(), i)
			v.Children = nil
		}
		n.SetAttr("Id", "0")
		n.SetAttr("Time", "0")
		set("CurrentStart", ftoa(loop.Start))
		cend := loop.End
		if !loop.On {
			cend = loop.Start + length
		}
		set("CurrentEnd", ftoa(cend))
		v.AppendChild(n)
		r.changef("%s added in session slot %d (%s beats, %d notes)", what, i, ftoa(cend-loop.Start), len(notes))
		return nil
	}
	start := *c.Start
	if math.IsNaN(start) || start < 0 {
		return fmt.Errorf("%s: start must be 0 or later", what)
	}
	ev := arrEvents(t)
	if ev == nil {
		return fmt.Errorf("track %q has no arrangement (MainSequencer/ClipTimeable/ArrangerAutomation/Events)", t.Name())
	}
	stop := start + length
	pos := len(ev.Children)
	for _, o := range append([]*xmltree.Node(nil), ev.Children...) {
		os, oe := num(o, "CurrentStart"), num(o, "CurrentEnd")
		if os < stop-1e-9 && start < oe-1e-9 {
			if !opt.Replace {
				return fmt.Errorf("%s at %s..%s overlaps arrangement clip %q at %s..%s (--replace deletes clips it overlaps)",
					what, ftoa(start), ftoa(stop), valueOf(o, "Name"), ftoa(os), ftoa(oe))
			}
			ev.RemoveChild(o)
			r.warnf("deleted arrangement clip %q at %s..%s of track %q, which the new clip overlaps", valueOf(o, "Name"), ftoa(os), ftoa(oe), t.Name())
		}
	}
	for i, o := range ev.Children {
		if num(o, "CurrentStart") > start {
			pos = i
			break
		}
	}
	n.SetAttr("Id", itoa(ids.NextListID(ev)))
	n.SetAttr("Time", ftoa(start))
	set("CurrentStart", ftoa(start))
	set("CurrentEnd", ftoa(stop))
	insertAt(ev, n, pos)
	r.changef("%s added to the arrangement at beat %s (%s beats, %d notes)", what, ftoa(start), ftoa(length), len(notes))
	return nil
}

// AddClip creates a MIDI clip on a track, in the arrangement (c.Start) or in a
// session slot (c.Scene). Its layout is copied from a clip of the same set.
func AddClip(trackSel string, c Clip, opt AddOptions) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := midiTrack(s, trackSel)
		if err != nil {
			return r, err
		}
		f, err := newClipFactory(s, &r)
		if err != nil {
			return r, err
		}
		if err := placeClip(s, &r, f, t, c, opt); err != nil {
			return r, err
		}
		f.commit()
		return r, nil
	}
}

// ImportClips adds every clip of a song in one transaction.
func ImportClips(song Song, opt AddOptions) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if len(song.Clips) == 0 {
			return r, fmt.Errorf("the file has no clips")
		}
		f, err := newClipFactory(s, &r)
		if err != nil {
			return r, err
		}
		notes := 0
		for i, c := range song.Clips {
			if c.Track == "" {
				return r, fmt.Errorf("clip %d (%q) names no track", i, c.Name)
			}
			t, err := midiTrack(s, c.Track)
			if err != nil {
				return r, fmt.Errorf("clip %d (%q): %w", i, c.Name, err)
			}
			var cr Result
			if err := placeClip(s, &cr, f, t, c, opt); err != nil {
				return r, fmt.Errorf("clip %d: %w", i, err)
			}
			r.Warnings = append(r.Warnings, cr.Warnings...)
			notes += len(c.Notes)
		}
		f.commit()
		r.changef("%d clips imported (%d notes)", len(song.Clips), notes)
		return r, nil
	}
}

// SetNotes replaces a clip's notes, or adds to them (keeping the notes there).
func SetNotes(trackSel, clipSel string, notes []Note, add bool) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := midiTrack(s, trackSel)
		if err != nil {
			return r, err
		}
		c, err := findClip(s, t, clipSel)
		if err != nil {
			return r, err
		}
		what := c.describe()
		old := readNotes(c.Node)
		all := notes
		if add {
			all = append(append([]Note(nil), old...), notes...)
		}
		checked, err := checkNotes(&r, all, what)
		if err != nil {
			return r, err
		}
		if add {
			if err := addNotes(c.Node, checked); err != nil {
				return r, err
			}
			r.changef("%s: %d notes merged in (%d before, %d now)", what, len(notes), len(old), len(checked))
		} else {
			if err := writeNotes(&r, c.Node, checked, what); err != nil {
				return r, err
			}
			r.changef("%s: %d notes replaced by %d", what, len(old), len(checked))
		}
		l := readLoop(c.Node)
		var end float64
		for _, n := range checked {
			end = math.Max(end, n.StartTime+n.Duration)
		}
		if l.On && end > l.End+1e-9 {
			r.warnf("%s: notes run until beat %s, past the loop end %s; Live will not play them", what, ftoa(end), ftoa(l.End))
		}
		return r, nil
	}
}

// addNotes rewrites a clip's notes keeping the NoteIds of the notes already
// there (per-note expression and probability groups refer to them): it
// rereads the existing events, matches them to the checked list, and gives
// new ids only to new notes.
func addNotes(clip *xmltree.Node, checked []Note) error {
	type key struct {
		p int
		t float64
	}
	oldID := map[key]int64{}
	for _, kt := range clip.FindAll("Notes/KeyTracks/KeyTrack") {
		p, _ := strconv.Atoi(valueOf(kt, "MidiKey"))
		for _, e := range kt.FindAll("Notes/MidiNoteEvent") {
			tv, _ := e.Attr("Time")
			t, _ := strconv.ParseFloat(tv, 64)
			if id, ok := e.Int("NoteId"); ok {
				oldID[key{p, t}] = id
			}
		}
	}
	kts := clip.Find("Notes/KeyTracks")
	gen := clip.Find("Notes/NoteIdGenerator/NextId")
	if kts == nil || gen == nil {
		return fmt.Errorf("clip has no Notes/KeyTracks or NoteIdGenerator")
	}
	next, err := ids.NextNoteID(clip)
	if err != nil {
		return err
	}
	// keep each pitch's KeyTrack (and its Id) where there is one
	tracks := map[int]*xmltree.Node{}
	for _, kt := range kts.Children {
		p, _ := strconv.Atoi(valueOf(kt, "MidiKey"))
		tracks[p] = kt
		if l := kt.Child("Notes"); l != nil {
			l.Children = nil
		}
	}
	sorted := append([]Note(nil), checked...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].StartTime < sorted[j].StartTime })
	var newPitches []int
	for _, n := range sorted {
		kt := tracks[n.Pitch]
		if kt == nil {
			kt = &xmltree.Node{Name: "KeyTrack"}
			kt.AppendChild(&xmltree.Node{Name: "Notes"})
			kt.AppendChild(leaf("MidiKey", strconv.Itoa(n.Pitch)))
			tracks[n.Pitch] = kt
			newPitches = append(newPitches, n.Pitch)
		}
		id, ok := oldID[key{n.Pitch, n.StartTime}]
		if !ok {
			id = next
			next++
		}
		delete(oldID, key{n.Pitch, n.StartTime})
		kt.Child("Notes").AppendChild(noteEvent(n, id))
	}
	sort.Ints(newPitches)
	for _, p := range newPitches {
		kt := tracks[p]
		kt.SetAttr("Id", itoa(ids.NextListID(kts)))
		kts.AppendChild(kt)
	}
	gen.SetValue(itoa(next))
	return nil
}

// RemoveClip deletes an arrangement clip, or empties a session slot.
func RemoveClip(trackSel, clipSel string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := midiTrack(s, trackSel)
		if err != nil {
			return r, err
		}
		c, err := findClip(s, t, clipSel)
		if err != nil {
			return r, err
		}
		what := c.describe()
		if c.Session {
			c.Slot.RemoveChild(c.Node)
		} else {
			c.Node.Parent.RemoveChild(c.Node)
		}
		r.changef("%s removed", what)
		return r, nil
	}
}

// blankClip12 is the layout every MIDI clip had in the Live 12.0 sets alsctl
// learned from (22,230 clips, one layout), with neutral values. It is used
// only when a set has no MIDI clip to copy.
const blankClip12 = `<MidiClip Id="0" Time="0">
<LomId Value="0" />
<LomIdView Value="0" />
<CurrentStart Value="0" />
<CurrentEnd Value="4" />
<Loop>
<LoopStart Value="0" />
<LoopEnd Value="4" />
<StartRelative Value="0" />
<LoopOn Value="true" />
<OutMarker Value="4" />
<HiddenLoopStart Value="0" />
<HiddenLoopEnd Value="4" />
</Loop>
<Name Value="" />
<Annotation Value="" />
<Color Value="0" />
<LaunchMode Value="0" />
<LaunchQuantisation Value="0" />
<TimeSignature>
<TimeSignatures>
<RemoteableTimeSignature Id="0">
<Numerator Value="4" />
<Denominator Value="4" />
<Time Value="0" />
</RemoteableTimeSignature>
</TimeSignatures>
</TimeSignature>
<Envelopes>
<Envelopes />
</Envelopes>
<ScrollerTimePreserver>
<LeftTime Value="0" />
<RightTime Value="0" />
</ScrollerTimePreserver>
<TimeSelection>
<AnchorTime Value="0" />
<OtherTime Value="0" />
</TimeSelection>
<Legato Value="false" />
<Ram Value="false" />
<GrooveSettings>
<GrooveId Value="-1" />
</GrooveSettings>
<Disabled Value="false" />
<VelocityAmount Value="0" />
<FollowAction>
<FollowTime Value="4" />
<IsLinked Value="true" />
<LoopIterations Value="1" />
<FollowActionA Value="4" />
<FollowActionB Value="0" />
<FollowChanceA Value="100" />
<FollowChanceB Value="0" />
<JumpIndexA Value="1" />
<JumpIndexB Value="1" />
<FollowActionEnabled Value="false" />
</FollowAction>
<Grid>
<FixedNumerator Value="1" />
<FixedDenominator Value="16" />
<GridIntervalPixel Value="20" />
<Ntoles Value="2" />
<SnapToGrid Value="true" />
<Fixed Value="false" />
</Grid>
<FreezeStart Value="0" />
<FreezeEnd Value="0" />
<IsWarped Value="true" />
<TakeId Value="0" />
<Notes>
<KeyTracks />
<PerNoteEventStore>
<EventLists />
</PerNoteEventStore>
<NoteProbabilityGroups />
<ProbabilityGroupIdGenerator>
<NextId Value="1" />
</ProbabilityGroupIdGenerator>
<NoteIdGenerator>
<NextId Value="1" />
</NoteIdGenerator>
</Notes>
<BankSelectCoarse Value="-1" />
<BankSelectFine Value="-1" />
<ProgramChange Value="-1" />
<NoteEditorFoldInZoom Value="-1" />
<NoteEditorFoldInScroll Value="0" />
<NoteEditorFoldOutZoom Value="-1" />
<NoteEditorFoldOutScroll Value="0" />
<NoteEditorFoldScaleZoom Value="-1" />
<NoteEditorFoldScaleScroll Value="0" />
<ScaleInformation>
<RootNote Value="0" />
<Name Value="Major" />
</ScaleInformation>
<IsInKey Value="false" />
<NoteSpellingPreference Value="0" />
<AccidentalSpellingPreference Value="3" />
<PreferFlatRootNote Value="false" />
<ExpressionGrid>
<FixedNumerator Value="1" />
<FixedDenominator Value="16" />
<GridIntervalPixel Value="20" />
<Ntoles Value="2" />
<SnapToGrid Value="false" />
<Fixed Value="false" />
</ExpressionGrid>
</MidiClip>`
