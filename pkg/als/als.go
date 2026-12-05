// Package als is the public API for reading and editing Live sets.
//
//	set, err := als.Open("Song.als")
//	for _, t := range set.Tracks() { fmt.Println(t.Kind(), t.Name()) }
//	err = set.Save(als.SaveOptions{})
package als

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/container"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// Version is read from the root <Ableton> element.
type Version struct {
	MajorVersion      string `json:"major_version"`
	MinorVersion      string `json:"minor_version"`
	SchemaChangeCount string `json:"schema_change_count,omitempty"`
	Creator           string `json:"creator"`
	Revision          string `json:"revision,omitempty"`
}

// Live returns the Live release the minor version names, e.g. "12.0" for
// "12.0_12049".
func (v Version) Live() string {
	s, _, _ := strings.Cut(v.MinorVersion, "_")
	return s
}

// LiveSet is an open document.
type LiveSet struct {
	Path    string
	Info    container.Info
	Doc     *xmltree.Document
	Version Version
}

// ErrNotALiveSet means the root element is not <Ableton> or has no <LiveSet>.
var ErrNotALiveSet = errors.New("not a Live set: missing <Ableton><LiveSet>")

// Open reads and parses a set.
func Open(path string) (*LiveSet, error) {
	xml, info, err := container.Read(path)
	if err != nil {
		return nil, err
	}
	s, err := Parse(xml)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.Path, s.Info = path, info
	return s, nil
}

// Parse builds a LiveSet from XML bytes.
func Parse(xml []byte) (*LiveSet, error) {
	doc, err := xmltree.Parse(xml)
	if err != nil {
		return nil, err
	}
	if doc.Root.Name != "Ableton" || doc.Root.Child("LiveSet") == nil {
		return nil, ErrNotALiveSet
	}
	s := &LiveSet{Doc: doc}
	r := doc.Root
	s.Version.MajorVersion, _ = r.Attr("MajorVersion")
	s.Version.MinorVersion, _ = r.Attr("MinorVersion")
	s.Version.SchemaChangeCount, _ = r.Attr("SchemaChangeCount")
	s.Version.Creator, _ = r.Attr("Creator")
	s.Version.Revision, _ = r.Attr("Revision")
	return s, nil
}

// SaveOptions controls Save.
type SaveOptions struct {
	// Path writes to another file instead of the one that was opened.
	Path string
	container.WriteOptions
	// IgnoreConflict skips the check that the file is unchanged since Open.
	IgnoreConflict bool
}

// Save writes the set atomically, with a backup, refusing if Live is running
// (unless Force) or if the file changed on disk since Open.
func (s *LiveSet) Save(opt SaveOptions) (container.Result, error) {
	path := opt.Path
	if path == "" {
		path = s.Path
	}
	wo := opt.WriteOptions
	if path == s.Path && !opt.IgnoreConflict && s.Info.SHA256 != "" {
		wo.ExpectSHA256 = s.Info.SHA256
	}
	res, err := container.Write(path, s.Doc.Bytes(), wo)
	if err == nil && path == s.Path {
		s.Info.SHA256 = res.SHA256
	}
	return res, err
}

// LiveSetNode returns the <LiveSet> element.
func (s *LiveSet) LiveSetNode() *xmltree.Node { return s.Doc.Root.Child("LiveSet") }

// Tracks returns the tracks in LiveSet/Tracks, in order (audio, MIDI, group
// and return tracks).
func (s *LiveSet) Tracks() []Track {
	tn := s.LiveSetNode().Child("Tracks")
	if tn == nil {
		return nil
	}
	out := make([]Track, 0, len(tn.Children))
	for i, n := range tn.Children {
		out = append(out, Track{Node: n, Index: i})
	}
	return out
}

// MainTrack returns the main (master) track: MainTrack in Live 12,
// MasterTrack before.
func (s *LiveSet) MainTrack() *xmltree.Node {
	ls := s.LiveSetNode()
	if n := ls.Child("MainTrack"); n != nil {
		return n
	}
	return ls.Child("MasterTrack")
}

// Scenes returns the Scene elements.
func (s *LiveSet) Scenes() []*xmltree.Node {
	if n := s.LiveSetNode().Child("Scenes"); n != nil {
		return n.Children
	}
	return nil
}

// Tempo returns the set's tempo (the Manual value of the main track's Tempo).
func (s *LiveSet) Tempo() (float64, bool) {
	m := s.MainTrack()
	if m == nil {
		return 0, false
	}
	n := m.Find("DeviceChain/Mixer/Tempo/Manual")
	if n == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(n.Value(), 64)
	return f, err == nil
}

// TimeSignature returns numerator and denominator from the main track's
// TimeSignature Manual value, which Live encodes as a single integer:
// 99 * log2(denominator) + numerator - 1. Only 201 (4/4) has been observed in
// real sets so far; the general formula is a hypothesis to verify.
func (s *LiveSet) TimeSignature() (int, int, bool) {
	m := s.MainTrack()
	if m == nil {
		return 0, 0, false
	}
	n := m.Find("DeviceChain/Mixer/TimeSignature/Manual")
	if n == nil {
		return 0, 0, false
	}
	v, err := strconv.Atoi(n.Value())
	if err != nil || v < 0 {
		return 0, 0, false
	}
	return v%99 + 1, 1 << (v / 99), true
}

// Locators returns the arrangement locators (cue points).
func (s *LiveSet) Locators() []Locator {
	var out []Locator
	for _, n := range s.LiveSetNode().FindAll("Locators/Locators/Locator") {
		l := Locator{Node: n}
		l.ID, _ = n.Int("Id")
		if t := n.Child("Time"); t != nil {
			l.Time, _ = strconv.ParseFloat(t.Value(), 64)
		}
		if nm := n.Child("Name"); nm != nil {
			l.Name = nm.Value()
		}
		out = append(out, l)
	}
	return out
}

// Locator is an arrangement marker.
type Locator struct {
	Node *xmltree.Node `json:"-"`
	ID   int64         `json:"id"`
	Time float64       `json:"time_beats"`
	Name string        `json:"name"`
}

// Track wraps a track element.
type Track struct {
	Node  *xmltree.Node
	Index int
}

// Kind is the element name: AudioTrack, MidiTrack, GroupTrack or ReturnTrack.
func (t Track) Kind() string { return t.Node.Name }

// ID is the track's list id (the value other tracks use in TrackGroupId and
// in AudioOut/Track.N routings).
func (t Track) ID() int64 {
	id, _ := t.Node.Int("Id")
	return id
}

// Name is the name Live shows (EffectiveName).
func (t Track) Name() string {
	if n := t.Node.Find("Name/EffectiveName"); n != nil {
		return n.Value()
	}
	return ""
}

// GroupID is the Id of the containing group track, or -1.
func (t Track) GroupID() int64 {
	if n := t.Node.Child("TrackGroupId"); n != nil {
		if v, err := strconv.ParseInt(n.Value(), 10, 64); err == nil {
			return v
		}
	}
	return -1
}

// OutputRouting is DeviceChain/AudioOutputRouting/Target (e.g. AudioOut/Main).
func (t Track) OutputRouting() string {
	if n := t.Node.Find("DeviceChain/AudioOutputRouting/Target"); n != nil {
		return n.Value()
	}
	return ""
}

// ClipSlots returns the session slots: ClipSlotList/ClipSlot for audio and MIDI
// tracks, Slots/GroupTrackSlot for group tracks, none for return tracks.
func (t Track) ClipSlots() []*xmltree.Node {
	switch t.Kind() {
	case "GroupTrack":
		return t.Node.FindAll("Slots/GroupTrackSlot")
	case "ReturnTrack":
		return nil
	default:
		return t.Node.FindAll("DeviceChain/MainSequencer/ClipSlotList/ClipSlot")
	}
}

// ArrangementClips returns the clips placed in the arrangement.
func (t Track) ArrangementClips() []*xmltree.Node {
	var out []*xmltree.Node
	for _, ev := range t.Node.FindAll("DeviceChain/MainSequencer/ClipTimeable/ArrangerAutomation/Events") {
		out = append(out, ev.Children...)
	}
	for _, ev := range t.Node.FindAll("DeviceChain/MainSequencer/Sample/ArrangerAutomation/Events") {
		out = append(out, ev.Children...)
	}
	return out
}

// Devices returns the devices on the track's own chain (not inside racks).
func (t Track) Devices() []*xmltree.Node {
	if n := t.Node.Find("DeviceChain/DeviceChain/Devices"); n != nil {
		return n.Children
	}
	return nil
}

// Sends returns the TrackSendHolder elements, one per return track.
func (t Track) Sends() []*xmltree.Node {
	return t.Node.FindAll("DeviceChain/Mixer/Sends/TrackSendHolder")
}
