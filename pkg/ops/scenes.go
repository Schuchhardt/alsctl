package ops

import (
	"fmt"
	"math"
	"strconv"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// FindScene resolves a scene selector: an exact, unique scene name, or a
// 0-based index.
func FindScene(s *als.LiveSet, sel string) (int, error) {
	scenes := s.Scenes()
	hit := -1
	for i, sc := range scenes {
		if valueOf(sc, "Name") == sel {
			if hit >= 0 {
				return 0, fmt.Errorf("several scenes are named %q; select one by index", sel)
			}
			hit = i
		}
	}
	if hit >= 0 {
		return hit, nil
	}
	if i, err := strconv.Atoi(sel); err == nil {
		if i < 0 || i >= len(scenes) {
			return 0, fmt.Errorf("scene index %d out of range (0..%d)", i, len(scenes)-1)
		}
		return i, nil
	}
	return 0, fmt.Errorf("no scene named %q", sel)
}

func slotHasClip(slot *xmltree.Node) bool {
	v := slot.Find("ClipSlot/Value")
	return v != nil && len(v.Children) > 0
}

// emptySlot returns a new empty slot for a track, cloned from one of its own
// slots: an empty one when there is one, otherwise any with its clip removed.
func emptySlot(s *als.LiveSet, slots []*xmltree.Node) (*xmltree.Node, error) {
	src := slots[0]
	for _, sl := range slots {
		if !slotHasClip(sl) {
			src = sl
			break
		}
	}
	tmp := src.Clone()
	if v := tmp.Find("ClipSlot/Value"); v != nil {
		v.Children = nil
	}
	c, err := clone(s, tmp)
	if err != nil {
		return nil, err
	}
	if l := c.Child("LomId"); l != nil {
		l.SetValue("0")
	}
	return c, nil
}

// sceneLists returns a track's lists that hold one slot per scene: its
// session clip slots and, on audio and MIDI tracks, the freeze sequencer's
// slots. Live refuses a set where any of them has another length ("Slot count
// mismatch"); group and return tracks keep an empty freeze list.
func sceneLists(track *xmltree.Node) []*xmltree.Node {
	var out []*xmltree.Node
	switch track.Name {
	case "GroupTrack":
		if l := track.Child("Slots"); l != nil {
			out = append(out, l)
		}
	case "MidiTrack", "AudioTrack":
		for _, p := range []string{"DeviceChain/MainSequencer/ClipSlotList", "DeviceChain/FreezeSequencer/ClipSlotList"} {
			if l := track.Find(p); l != nil {
				out = append(out, l)
			}
		}
	}
	return out
}

// AddScene inserts a scene at index at (-1 appends), cloned from the scene
// it is inserted after (or the first one) with name, annotation, color,
// tempo and follow action reset, and an empty slot on every track.
func AddScene(at int, name string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		scenes := s.Scenes()
		if len(scenes) == 0 {
			return r, fmt.Errorf("the set has no scenes to clone from")
		}
		if at < 0 || at > len(scenes) {
			at = len(scenes)
		}
		src := scenes[0]
		if at > 0 {
			src = scenes[at-1]
		}
		sc, err := clone(s, src)
		if err != nil {
			return r, err
		}
		for _, c := range []struct{ path, v string }{
			{"Name", name}, {"Annotation", ""}, {"Color", "-1"}, {"LomId", "0"},
			{"IsTempoEnabled", "false"}, {"IsTimeSignatureEnabled", "false"},
			{"FollowAction/FollowActionEnabled", "false"},
		} {
			if n := sc.Find(c.path); n != nil {
				n.SetValue(c.v)
			}
		}
		list := src.Parent
		insertAt(list, sc, at)
		renumber(list.Children)
		for _, t := range s.Tracks() {
			for _, list := range sceneLists(t.Node) {
				if len(list.Children) == 0 {
					continue
				}
				ns, err := emptySlot(s, list.Children)
				if err != nil {
					return r, fmt.Errorf("track %q: %w", t.Name(), err)
				}
				insertAt(list, ns, at)
				renumber(list.Children)
			}
		}
		r.changef("scene %q added at index %d", name, at)
		return r, nil
	}
}

// RemoveScene deletes a scene and the slot of every track in its row.
// Clips in that row are deleted only with force.
func RemoveScene(sel string, force bool) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		i, err := FindScene(s, sel)
		if err != nil {
			return r, err
		}
		scenes := s.Scenes()
		if len(scenes) == 1 {
			return r, fmt.Errorf("a set needs at least one scene")
		}
		var clips []string
		for _, t := range s.Tracks() {
			if slots := t.ClipSlots(); i < len(slots) && slotHasClip(slots[i]) {
				clips = append(clips, t.Name())
			}
		}
		if len(clips) > 0 && !force {
			return r, fmt.Errorf("scene %d holds clips on %d tracks (%v): pass --force to delete them", i, len(clips), clips)
		}
		name := valueOf(scenes[i], "Name")
		list := scenes[i].Parent
		list.RemoveChild(scenes[i])
		renumber(list.Children)
		for _, t := range s.Tracks() {
			for _, list := range sceneLists(t.Node) {
				if i < len(list.Children) {
					list.RemoveChild(list.Children[i])
					renumber(list.Children)
				}
			}
		}
		r.changef("scene %d %q removed", i, name)
		if len(clips) > 0 {
			r.warnf("deleted the clips of %d tracks in that row: %v", len(clips), clips)
		}
		return r, nil
	}
}

// SceneChange lists what SetScene changes; nil fields stay.
type SceneChange struct {
	Name *string
	// Tempo enables the scene tempo; a NaN disables it.
	Tempo *float64
}

// SetScene renames a scene or sets its tempo. A scene tempo has never been
// seen enabled in the corpus: Live's behavior with it is a hypothesis until
// the set is opened.
func SetScene(sel string, ch SceneChange) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		i, err := FindScene(s, sel)
		if err != nil {
			return r, err
		}
		sc := s.Scenes()[i]
		if ch.Name != nil {
			old := valueOf(sc, "Name")
			if err := setValue(sc, "Name", *ch.Name); err != nil {
				return r, err
			}
			r.changef("scene %d renamed %q -> %q", i, old, *ch.Name)
		}
		if ch.Tempo != nil {
			if math.IsNaN(*ch.Tempo) {
				if err := setValue(sc, "IsTempoEnabled", "false"); err != nil {
					return r, err
				}
				r.changef("scene %d tempo disabled", i)
			} else {
				if *ch.Tempo < 20 || *ch.Tempo > 999 {
					return r, fmt.Errorf("tempo %v out of Live's range 20..999 BPM", *ch.Tempo)
				}
				if err := setValue(sc, "Tempo", ftoa(*ch.Tempo)); err != nil {
					return r, err
				}
				if err := setValue(sc, "IsTempoEnabled", "true"); err != nil {
					return r, err
				}
				r.changef("scene %d tempo %s BPM", i, ftoa(*ch.Tempo))
				r.warnf("scene tempos were never enabled in the sets alsctl learned from: check the scene in Live")
			}
		}
		return r, nil
	}
}
