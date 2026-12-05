package als

import (
	"fmt"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// TrackSummary is one row of Summary.Tracks.
type TrackSummary struct {
	Index    int    `json:"index"`
	Kind     string `json:"kind"`
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	GroupID  int64  `json:"group_id"`
	Output   string `json:"output,omitempty"`
	Devices  int    `json:"devices"`
	Clips    int    `json:"arrangement_clips"`
	Sessions int    `json:"session_clips"`
}

// Summary is what `alsctl inspect` prints.
type Summary struct {
	Path          string         `json:"path"`
	Version       Version        `json:"version"`
	Writer        string         `json:"writer"`
	XMLBytes      int            `json:"xml_bytes"`
	Tempo         float64        `json:"tempo,omitempty"`
	TimeSignature string         `json:"time_signature,omitempty"`
	Scenes        int            `json:"scenes"`
	Locators      []Locator      `json:"locators"`
	Tracks        []TrackSummary `json:"tracks"`
	Counts        map[string]int `json:"counts"`
}

// Summarize collects the overview of a set.
func (s *LiveSet) Summarize() Summary {
	r := Summary{Path: s.Path, Version: s.Version, Writer: string(s.Info.Origin), XMLBytes: s.Info.XMLSize,
		Scenes: len(s.Scenes()), Locators: s.Locators(), Counts: map[string]int{}, Tracks: []TrackSummary{}}
	if r.Locators == nil {
		r.Locators = []Locator{}
	}
	if t, ok := s.Tempo(); ok {
		r.Tempo = t
	}
	if n, d, ok := s.TimeSignature(); ok {
		r.TimeSignature = fmt.Sprintf("%d/%d", n, d)
	}
	for _, t := range s.Tracks() {
		ts := TrackSummary{Index: t.Index, Kind: t.Kind(), ID: t.ID(), Name: t.Name(), GroupID: t.GroupID(),
			Output: t.OutputRouting(), Devices: len(t.Devices()), Clips: len(t.ArrangementClips())}
		for _, slot := range t.ClipSlots() {
			if v := slot.Find("ClipSlot/Value"); v != nil && len(v.Children) > 0 {
				ts.Sessions++
			}
		}
		r.Tracks = append(r.Tracks, ts)
		r.Counts[t.Kind()]++
		r.Counts["arrangement_clips"] += ts.Clips
		r.Counts["session_clips"] += ts.Sessions
	}
	s.Doc.Root.Walk(func(n *xmltree.Node) bool {
		if n.Name == "MidiNoteEvent" {
			r.Counts["midi_notes"]++
		}
		return true
	})
	return r
}
