// Package validate checks a Live set for the structural problems that make Live
// refuse to open it, crash, or silently lose data. Every rule comes from a
// failure seen in practice; see docs/format.md.
package validate

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// Severity orders findings.
type Severity int

const (
	Info Severity = iota
	Low
	Medium
	High
	Critical
)

func (s Severity) String() string {
	return [...]string{"info", "low", "medium", "high", "critical"}[s]
}

// MarshalText makes severities readable in JSON.
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Finding is one problem.
type Finding struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Path     string   `json:"path,omitempty"`
}

// Options controls which checks run.
type Options struct {
	// CheckFiles stats every sample path (slow on large sets, noisy for sets
	// copied from other machines).
	CheckFiles bool
}

// Report is the result of Run.
type Report struct {
	Findings []Finding `json:"findings"`
}

// Worst returns the highest severity found, or -1 when there are none.
func (r Report) Worst() Severity {
	w := Severity(-1)
	for _, f := range r.Findings {
		if f.Severity > w {
			w = f.Severity
		}
	}
	return w
}

// Count returns the number of findings at each severity.
func (r Report) Count() map[string]int {
	m := map[string]int{}
	for _, f := range r.Findings {
		m[f.Severity.String()]++
	}
	return m
}

type checker struct {
	s   *als.LiveSet
	out []Finding
}

func (c *checker) add(sev Severity, code, path, format string, a ...any) {
	c.out = append(c.out, Finding{Severity: sev, Code: code, Path: path, Message: fmt.Sprintf(format, a...)})
}

// Run checks a set.
func Run(s *als.LiveSet, opt Options) Report {
	c := &checker{s: s}
	c.prolog()
	ix := ids.Build(s.Doc.Root)
	c.pointees(ix)
	c.listIDs()
	c.notes()
	c.refs(ix)
	c.tracks()
	c.mainEnvelopes(ix)
	c.timelines()
	c.slots()
	c.samples(opt)
	sort.SliceStable(c.out, func(i, j int) bool { return c.out[i].Severity > c.out[j].Severity })
	if c.out == nil {
		c.out = []Finding{}
	}
	return Report{Findings: c.out}
}

func (c *checker) prolog() {
	p := string(c.s.Doc.Prolog)
	if strings.HasPrefix(p, "\xef\xbb\xbf") {
		c.add(High, "bom", "", "the XML starts with a UTF-8 byte order mark")
	}
	first, _, _ := strings.Cut(p, "\n")
	if strings.TrimRight(first, "\r") != `<?xml version="1.0" encoding="UTF-8"?>` {
		c.add(Low, "xml_declaration", "", "XML declaration differs from Live's: %q", first)
	}
}

func (c *checker) pointees(ix *ids.Index) {
	dups := ix.Duplicates()
	if len(dups) > 0 {
		keys := make([]int64, 0, len(dups))
		for k := range dups {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		for _, k := range keys[:min(10, len(keys))] {
			var tags []string
			for _, n := range dups[k] {
				tags = append(tags, n.Path())
			}
			c.add(Critical, "duplicate_pointee_id", dups[k][0].Path(), "pointee id %d is used %d times: %s", k, len(dups[k]), strings.Join(tags, ", "))
		}
		if len(keys) > 10 {
			c.add(Critical, "duplicate_pointee_id", "", "%d more duplicated pointee ids", len(keys)-10)
		}
	}
	if ix.NextPointeeID != nil {
		v, err := strconv.ParseInt(ix.NextPointeeID.Value(), 10, 64)
		if err != nil || v <= ix.Max {
			c.add(Critical, "next_pointee_id", ix.NextPointeeID.Path(), "NextPointeeId %s is not greater than the largest pointee id %d", ix.NextPointeeID.Value(), ix.Max)
		}
	}
}

func (c *checker) listIDs() {
	n := 0
	c.s.Doc.Root.Walk(func(p *xmltree.Node) bool {
		var seen map[string]bool
		for _, ch := range p.Children {
			if ids.IsPointeeTag(ch.Name) {
				continue
			}
			id, ok := ch.AttrRaw("Id")
			if !ok {
				continue
			}
			if seen == nil {
				seen = map[string]bool{}
			}
			if seen[id] {
				if n < 20 {
					c.add(Critical, "non_unique_list_id", p.Path(), "two children of <%s> share Id %s (Live: \"Non-unique list ids\")", p.Name, id)
				}
				n++
			}
			seen[id] = true
		}
		return true
	})
	if n > 20 {
		c.add(Critical, "non_unique_list_id", "", "%d more non-unique list ids", n-20)
	}
}

func (c *checker) notes() {
	total, disabled := 0, 0
	c.s.Doc.Root.Walk(func(clip *xmltree.Node) bool {
		if clip.Name != "MidiClip" {
			return true
		}
		seen := map[int64]bool{}
		var mx int64 = -1
		clip.Walk(func(n *xmltree.Node) bool {
			if n.Name != "MidiNoteEvent" {
				return true
			}
			total++
			if v, _ := n.AttrRaw("IsEnabled"); v == "false" {
				disabled++
			}
			if id, ok := n.Int("NoteId"); ok {
				if seen[id] {
					c.add(Critical, "duplicate_note_id", clip.Path(), "NoteId %d appears twice in one clip", id)
				}
				seen[id] = true
				mx = max(mx, id)
			}
			return true
		})
		if gen := clip.Find("Notes/NoteIdGenerator/NextId"); gen != nil && mx >= 0 {
			if v, err := strconv.ParseInt(gen.Value(), 10, 64); err != nil || v <= mx {
				c.add(Critical, "note_id_generator", gen.Path(), "NoteIdGenerator/NextId %s is not greater than the largest NoteId %d", gen.Value(), mx)
			}
		}
		return false
	})
	if total > 0 && float64(disabled)/float64(total) > 0.25 {
		c.add(Medium, "many_disabled_notes", "", "%d of %d MIDI notes are disabled (muted instead of deleted)", disabled, total)
	}
}

var trackTags = map[string]bool{"AudioTrack": true, "MidiTrack": true, "GroupTrack": true, "ReturnTrack": true, "MainTrack": true, "MasterTrack": true, "PreHearTrack": true}

func owningTrack(n *xmltree.Node) *xmltree.Node {
	for p := n; p != nil; p = p.Parent {
		if trackTags[p.Name] {
			return p
		}
	}
	return nil
}

func (c *checker) refs(ix *ids.Index) {
	broken, cross := 0, 0
	for _, r := range ix.Refs {
		t := ix.Target(r)
		if t == nil {
			if broken < 10 {
				c.add(Critical, "broken_pointee_ref", r.Path(), "PointeeId %s points at no AutomationTarget/ModulationTarget/Pointee", r.Value())
			}
			broken++
			continue
		}
		if a, b := owningTrack(r), owningTrack(t); a != nil && b != nil && a != b {
			if cross < 10 {
				c.add(High, "envelope_targets_other_track", r.Path(), "PointeeId %s points at a parameter on another track", r.Value())
			}
			cross++
		}
	}
	if broken > 10 {
		c.add(Critical, "broken_pointee_ref", "", "%d more broken PointeeId references", broken-10)
	}
	if cross > 10 {
		c.add(High, "envelope_targets_other_track", "", "%d more envelopes pointing at other tracks", cross-10)
	}
}

var trackRouting = regexp.MustCompile(`^AudioOut/Track\.(\d+)`)

func (c *checker) tracks() {
	tracks := c.s.Tracks()
	byID := map[int64]als.Track{}
	names := map[string]int{}
	groups := map[int64]bool{}
	returns := 0
	for _, t := range tracks {
		if prev, ok := byID[t.ID()]; ok {
			c.add(Critical, "duplicate_track_id", t.Node.Path(), "tracks %q and %q share Id %d", prev.Name(), t.Name(), t.ID())
		}
		byID[t.ID()] = t
		names[t.Name()]++
		if t.Kind() == "GroupTrack" {
			groups[t.ID()] = true
		}
		if t.Kind() == "ReturnTrack" {
			returns++
		}
	}
	for name, n := range names {
		if n > 1 {
			c.add(Medium, "duplicate_track_name", "", "%d tracks are named %q (selectors by name are ambiguous)", n, name)
		}
	}
	scenes := len(c.s.Scenes())
	for _, t := range tracks {
		where := fmt.Sprintf("track %d %q", t.Index, t.Name())
		g := t.GroupID()
		if g != -1 && !groups[g] {
			c.add(Critical, "track_group_missing", t.Node.Path(), "%s: TrackGroupId %d is not a group track", where, g)
		}
		out := t.OutputRouting()
		if g == -1 && out == "AudioOut/GroupTrack" {
			c.add(Critical, "ungrouped_track_routed_to_group", t.Node.Path(), "%s is not in a group but routes to AudioOut/GroupTrack (Live crashes on load)", where)
		}
		if m := trackRouting.FindStringSubmatch(out); m != nil {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			if _, ok := byID[id]; !ok {
				c.add(High, "routing_to_missing_track", t.Node.Path(), "%s routes to %s, which does not exist", where, out)
			}
		}
		if t.Kind() != "ReturnTrack" && c.s.LiveSetNode().Child("Scenes") != nil {
			if n := len(t.ClipSlots()); n != scenes {
				c.add(High, "clipslots_vs_scenes", t.Node.Path(), "%s has %d clip slots but the set has %d scenes", where, n, scenes)
			}
		}
		if n := len(t.Sends()); n != returns {
			c.add(High, "sends_vs_returns", t.Node.Path(), "%s has %d sends but the set has %d return tracks", where, n, returns)
		}
	}
}

// timelines checks what Live always kept in order in the sets seen:
// arrangement clips of a lane do not overlap, notes of one pitch do not
// overlap, each pitch has one KeyTrack, and envelope events are in time order.
// slots checks that every list holding one slot per scene has one slot per
// scene. Live refuses the set otherwise ("Slot count mismatch"), confirmed
// by opening a set whose freeze-sequencer slots were one short.
func (c *checker) slots() {
	scenes := len(c.s.Scenes())
	if scenes == 0 { // Live 8 keeps scenes elsewhere (SceneNames)
		return
	}
	for _, t := range c.s.Tracks() {
		var lists []string
		switch t.Kind() {
		case "GroupTrack":
			lists = []string{"Slots"}
		case "MidiTrack", "AudioTrack":
			lists = []string{"DeviceChain/MainSequencer/ClipSlotList", "DeviceChain/FreezeSequencer/ClipSlotList"}
		}
		for _, p := range lists {
			l := t.Node.Find(p)
			if l == nil {
				continue
			}
			if n := len(l.Children); n != scenes {
				c.add(High, "slot_count_mismatch", l.Path(), "track %q has %d slots in %s for %d scenes (Live refuses the set: Slot count mismatch)", t.Name(), n, p, scenes)
			}
		}
	}
}

func (c *checker) timelines() {
	num := func(n *xmltree.Node, path string) float64 {
		f, _ := strconv.ParseFloat(n.Find(path).Value(), 64)
		return f
	}
	attr := func(n *xmltree.Node, a string) float64 {
		v, _ := n.Attr(a)
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	const eps = 1e-3 // Live leaves sub-millibeat gaps and overlaps from float rounding
	nOverlap, nNotes, nKeys, nEnv := 0, 0, 0, 0
	c.s.Doc.Root.Walk(func(n *xmltree.Node) bool {
		switch n.Name {
		case "ArrangerAutomation":
			ev := n.Child("Events")
			if ev == nil {
				return false
			}
			var prevEnd float64
			var prev *xmltree.Node
			for _, cl := range ev.Children {
				if cl.Child("CurrentStart") == nil {
					continue
				}
				st := num(cl, "CurrentStart")
				if prev != nil && st < prevEnd-eps {
					if nOverlap < 10 {
						c.add(High, "arrangement_clips_overlap", cl.Path(), "clip %q starts at beat %g, before clip %q ends at %g (Live never stores overlapping clips on one lane)", cl.Find("Name").Value(), st, prev.Find("Name").Value(), prevEnd)
					}
					nOverlap++
				}
				prev, prevEnd = cl, num(cl, "CurrentEnd")
			}
			return true
		case "KeyTracks":
			keys := map[string]bool{}
			for _, kt := range n.Children {
				k := kt.Find("MidiKey").Value()
				if keys[k] {
					if nKeys < 10 {
						c.add(High, "duplicate_key_track", n.Path(), "two KeyTracks hold MIDI key %s", k)
					}
					nKeys++
				}
				keys[k] = true
				evs := kt.FindAll("Notes/MidiNoteEvent")
				for i := 1; i < len(evs); i++ {
					a, b := evs[i-1], evs[i]
					if attr(a, "Time")+attr(a, "Duration") > attr(b, "Time")+eps || attr(b, "Time") < attr(a, "Time") {
						if nNotes < 10 {
							c.add(Medium, "notes_overlap", kt.Path(), "notes of MIDI key %s overlap or are out of order at beat %g", k, attr(b, "Time"))
						}
						nNotes++
						break
					}
				}
			}
			return false
		case "AutomationEnvelope", "ClipEnvelope":
			ev := n.Find("Automation/Events")
			if ev == nil {
				return false
			}
			for i := 1; i < len(ev.Children); i++ {
				if attr(ev.Children[i], "Time") < attr(ev.Children[i-1], "Time") {
					if nEnv < 10 {
						c.add(High, "envelope_events_unsorted", ev.Path(), "automation events are not in time order (at event %d)", i)
					}
					nEnv++
					break
				}
			}
			return false
		}
		return true
	})
	for _, x := range []struct {
		n    int
		sev  Severity
		code string
	}{{nOverlap, High, "arrangement_clips_overlap"}, {nKeys, High, "duplicate_key_track"}, {nNotes, Medium, "notes_overlap"}, {nEnv, High, "envelope_events_unsorted"}} {
		if x.n > 10 {
			c.add(x.sev, x.code, "", "%d more", x.n-10)
		}
	}
}

// mainEnvelopes: in Live 12 sets the main track always carries automation
// envelopes for Tempo and TimeSignature; sets without them crashed Live on load.
func (c *checker) mainEnvelopes(ix *ids.Index) {
	m := c.s.MainTrack()
	if m == nil || m.Find("DeviceChain/Mixer/Tempo/AutomationTarget") == nil {
		return
	}
	if m.Child("AutomationEnvelopes") == nil {
		return // Live 8 keeps automation inline in each parameter
	}
	have := map[string]bool{}
	for _, e := range m.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope") {
		if p := e.Find("EnvelopeTarget/PointeeId"); p != nil {
			have[p.Value()] = true
		}
	}
	for _, p := range []string{"Tempo", "TimeSignature"} {
		at := m.Find("DeviceChain/Mixer/" + p + "/AutomationTarget")
		if at == nil {
			continue
		}
		if id, _ := at.AttrRaw("Id"); !have[id] {
			c.add(High, "main_envelope_missing", m.Path(), "the main track has no %s automation envelope (Live 12 crashed loading such sets)", p)
		}
	}
}

func (c *checker) samples(opt Options) {
	docs, missing := 0, 0
	var firstMissing string
	c.s.Doc.Root.Walk(func(n *xmltree.Node) bool {
		if n.Name != "FileRef" {
			return true
		}
		p := n.Child("Path")
		if p == nil {
			return false
		}
		v := p.Value()
		if v == "" {
			return false
		}
		if strings.Contains(v, "/Documents/") {
			docs++
		}
		if opt.CheckFiles {
			if _, err := os.Stat(v); err != nil {
				if missing == 0 {
					firstMissing = v
				}
				missing++
			}
		}
		return false
	})
	if docs > 0 {
		c.add(Low, "samples_under_documents", "", "%d sample references are under ~/Documents: on macOS Live needs permission for that folder or the samples will not load", docs)
	}
	if missing > 0 {
		c.add(Info, "sample_paths_missing", "", "%d sample paths do not exist on this machine (first: %s)", missing, firstMissing)
	}
}
