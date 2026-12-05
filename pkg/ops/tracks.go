package ops

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// RenameTrack sets the name Live shows (UserName and EffectiveName).
func RenameTrack(sel, name string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if name == "" {
			return r, fmt.Errorf("a track name cannot be empty (Live would recompute the default name)")
		}
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		old := t.Name()
		for _, p := range []string{"Name/UserName", "Name/EffectiveName"} {
			if err := setValue(t.Node, p, name); err != nil {
				return r, err
			}
		}
		r.changef("track %d renamed %q -> %q", t.Index, old, name)
		return r, nil
	}
}

// SetTrackColor sets a track's color index (0..69, Live's palette).
func SetTrackColor(sel string, color int) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if color < 0 || color > 69 {
			return r, fmt.Errorf("color %d out of Live's palette 0..69", color)
		}
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		old := valueOf(t.Node, "Color")
		if err := setValue(t.Node, "Color", strconv.Itoa(color)); err != nil {
			return r, err
		}
		r.changef("track %q color %s -> %d", t.Name(), old, color)
		return r, nil
	}
}

// references lists what points at a track: group members and routings
// (including device side-chains) of other elements.
func references(s *als.LiveSet, t als.Track) []string {
	var out []string
	id := t.ID()
	for _, o := range s.Tracks() {
		if o.Node != t.Node && o.GroupID() == id {
			out = append(out, fmt.Sprintf("track %q is in this group", o.Name()))
		}
	}
	needle := "/Track." + itoa(id) + "/"
	s.LiveSetNode().Walk(func(n *xmltree.Node) bool {
		if n == t.Node {
			return false
		}
		if n.Name == "Target" && strings.Contains(n.Value(), needle) {
			out = append(out, fmt.Sprintf("%s routes from or to it (%s)", n.Path(), n.Value()))
		}
		return true
	})
	return out
}

// RemoveTrack deletes an audio, MIDI or empty group track. It refuses when
// something still refers to the track. Return tracks are refused: their
// sends live on every other track.
func RemoveTrack(sel string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		if t.Kind() == "ReturnTrack" {
			return r, fmt.Errorf("removing return tracks is not supported yet (every track holds a send to it)")
		}
		if refs := references(s, t); len(refs) > 0 {
			return r, fmt.Errorf("track %q is still referenced: %s", t.Name(), strings.Join(refs, "; "))
		}
		t.Node.Parent.RemoveChild(t.Node)
		r.changef("%s %q (id %d) removed", t.Kind(), t.Name(), t.ID())
		if n := len(t.ArrangementClips()); n > 0 {
			r.warnf("it held %d arrangement clips", n)
		}
		return r, nil
	}
}

// DuplicateTrack copies an audio or MIDI track (devices, clips, automation)
// right after the original, in the same group. Pointee ids are renumbered
// and the copy's automation follows its own parameters.
func DuplicateTrack(sel, name string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		if k := t.Kind(); k != "AudioTrack" && k != "MidiTrack" {
			return r, fmt.Errorf("duplicating a %s is not supported yet (only audio and MIDI tracks)", k)
		}
		c, err := clone(s, t.Node)
		if err != nil {
			return r, fmt.Errorf("track %q: %w", t.Name(), err)
		}
		var nodes []*xmltree.Node
		for _, o := range s.Tracks() {
			nodes = append(nodes, o.Node)
		}
		id := maxID(nodes) + 1
		c.SetAttr("Id", itoa(id))
		if name == "" {
			name = t.Name()
		}
		for _, p := range []string{"Name/UserName", "Name/EffectiveName"} {
			if err := setValue(c, p, name); err != nil {
				return r, err
			}
		}
		insertAt(t.Node.Parent, c, t.Index+1)
		r.changef("%s %q duplicated as %q (id %d) at index %d", t.Kind(), t.Name(), name, id, t.Index+1)
		return r, nil
	}
}

// groupEnd returns the index just past a group's last member (direct or
// nested), i.e. where a track joins or leaves the group at its end.
func groupEnd(s *als.LiveSet, g als.Track) int {
	inGroup := map[int64]bool{g.ID(): true}
	end := g.Index + 1
	for _, t := range s.Tracks()[g.Index+1:] {
		if !inGroup[t.GroupID()] {
			break
		}
		if t.Kind() == "GroupTrack" {
			inGroup[t.ID()] = true
		}
		end = t.Index + 1
	}
	return end
}

// mainDisplay is how this set labels AudioOut/Main ("Master" in sets made
// before Live 12, "Main" after), taken from a track that routes there.
func mainDisplay(s *als.LiveSet) string {
	for _, t := range s.Tracks() {
		if t.OutputRouting() == "AudioOut/Main" {
			if v := valueOf(t.Node, "DeviceChain/AudioOutputRouting/UpperDisplayString"); v != "" {
				return v
			}
		}
	}
	return "Main"
}

func setOutput(s *als.LiveSet, t als.Track, target string) error {
	ro := t.Node.Find("DeviceChain/AudioOutputRouting")
	if ro == nil {
		return fmt.Errorf("track %q has no AudioOutputRouting", t.Name())
	}
	upper := map[string]string{"AudioOut/Main": mainDisplay(s), "AudioOut/GroupTrack": "Group", "AudioOut/None": "Sends Only"}[target]
	for _, c := range []struct{ path, v string }{{"Target", target}, {"UpperDisplayString", upper}, {"LowerDisplayString", ""}} {
		if err := setValue(ro, c.path, c.v); err != nil {
			return err
		}
	}
	return nil
}

func move(t als.Track, to int) {
	parent := t.Node.Parent
	parent.RemoveChild(t.Node)
	if to > t.Index {
		to--
	}
	insertAt(parent, t.Node, to)
}

// GroupTrack moves an audio or MIDI track to the end of a group. A track
// routed to the main output is routed to the group.
func GroupTrack(sel, groupSel string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		g, err := FindTrack(s, groupSel)
		if err != nil {
			return r, err
		}
		if g.Kind() != "GroupTrack" {
			return r, fmt.Errorf("%q is a %s, not a group track", g.Name(), g.Kind())
		}
		if k := t.Kind(); k != "AudioTrack" && k != "MidiTrack" {
			return r, fmt.Errorf("moving a %s into a group is not supported yet", k)
		}
		if t.GroupID() == g.ID() {
			return r, fmt.Errorf("track %q is already in group %q", t.Name(), g.Name())
		}
		move(t, groupEnd(s, g))
		if err := setValue(t.Node, "TrackGroupId", itoa(g.ID())); err != nil {
			return r, err
		}
		r.changef("track %q moved into group %q", t.Name(), g.Name())
		if t.OutputRouting() == "AudioOut/Main" {
			if err := setOutput(s, t, "AudioOut/GroupTrack"); err != nil {
				return r, err
			}
			r.changef("track %q output: Main -> Group", t.Name())
		}
		return r, nil
	}
}

// UngroupTrack moves an audio or MIDI track out of its group, to just after
// the group's last member, into the group's own parent (if any). A track
// that leaves every group and was routed to the group goes to Main.
func UngroupTrack(sel string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		if k := t.Kind(); k != "AudioTrack" && k != "MidiTrack" {
			return r, fmt.Errorf("moving a %s out of a group is not supported yet", k)
		}
		if t.GroupID() < 0 {
			return r, fmt.Errorf("track %q is not in a group", t.Name())
		}
		g, err := FindTrack(s, "id:"+itoa(t.GroupID()))
		if err != nil {
			return r, err
		}
		move(t, groupEnd(s, g))
		parent := g.GroupID()
		if err := setValue(t.Node, "TrackGroupId", itoa(parent)); err != nil {
			return r, err
		}
		r.changef("track %q moved out of group %q", t.Name(), g.Name())
		if parent < 0 && t.OutputRouting() == "AudioOut/GroupTrack" {
			if err := setOutput(s, t, "AudioOut/Main"); err != nil {
				return r, err
			}
			r.changef("track %q output: Group -> Main", t.Name())
		}
		return r, nil
	}
}
