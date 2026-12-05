// Package ids knows the two identifier spaces of a Live document and hands out
// new identifiers without collisions.
//
// Discovered from real sets (Live 8.1 to 12.0), not from Ableton documentation:
//
//   - Pointee space: Id attributes on elements whose name ends in "Target"
//     (AutomationTarget, ModulationTarget, VolumeModulationTarget, ...), on
//     "Pointee" and on "ControllerTargets.N". They are unique across the whole
//     document and referenced from elsewhere by <PointeeId Value="..."/>.
//     LiveSet/NextPointeeId (Live 9+) must be greater than all of them.
//   - List-local space: every other Id attribute (tracks, clip slots, clips,
//     automation envelopes, events, locators, scenes, devices...). They only
//     need to be unique among siblings; Live reports "Non-unique list ids"
//     otherwise.
//   - MIDI notes: MidiNoteEvent@NoteId is unique within a MidiClip and below
//     the clip's Notes/NoteIdGenerator/NextId.
package ids

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// IsPointeeTag reports whether an element's Id attribute lives in the global
// pointee space.
func IsPointeeTag(name string) bool {
	if strings.HasSuffix(name, "Target") || name == "Pointee" {
		return true
	}
	if rest, ok := strings.CutPrefix(name, "ControllerTargets."); ok {
		_, err := strconv.Atoi(rest)
		return err == nil
	}
	return false
}

// Index maps pointee ids to the elements that carry them.
type Index struct {
	Pointees map[int64][]*xmltree.Node
	Max      int64
	// NextPointeeID is the LiveSet/NextPointeeId element, or nil (Live 8,
	// presets).
	NextPointeeID *xmltree.Node
	// Refs are every PointeeId element in the document.
	Refs []*xmltree.Node
}

// Build scans a document.
func Build(root *xmltree.Node) *Index {
	ix := &Index{Pointees: make(map[int64][]*xmltree.Node)}
	root.Walk(func(n *xmltree.Node) bool {
		if n.Name == "PointeeId" {
			ix.Refs = append(ix.Refs, n)
		} else if n.Name == "NextPointeeId" && n.Parent != nil && n.Parent.Name == "LiveSet" {
			ix.NextPointeeID = n
		}
		if IsPointeeTag(n.Name) {
			if id, ok := n.Int("Id"); ok {
				ix.Pointees[id] = append(ix.Pointees[id], n)
				if id > ix.Max {
					ix.Max = id
				}
			}
		}
		return true
	})
	return ix
}

// Duplicates returns pointee ids carried by more than one element.
func (ix *Index) Duplicates() map[int64][]*xmltree.Node {
	out := map[int64][]*xmltree.Node{}
	for id, ns := range ix.Pointees {
		if len(ns) > 1 {
			out[id] = ns
		}
	}
	return out
}

// Target returns the element a PointeeId element refers to, or nil.
func (ix *Index) Target(ref *xmltree.Node) *xmltree.Node {
	v, err := strconv.ParseInt(ref.Value(), 10, 64)
	if err != nil {
		return nil
	}
	if ns := ix.Pointees[v]; len(ns) > 0 {
		return ns[0]
	}
	return nil
}

// Allocator hands out new pointee ids. Call Commit to store the new
// NextPointeeId in the document.
type Allocator struct {
	ix   *Index
	next int64
}

// NewAllocator starts after both the largest pointee id and NextPointeeId.
func NewAllocator(ix *Index) *Allocator {
	next := ix.Max + 1
	if ix.NextPointeeID != nil {
		if v, err := strconv.ParseInt(ix.NextPointeeID.Value(), 10, 64); err == nil && v > next {
			next = v
		}
	}
	return &Allocator{ix: ix, next: next}
}

// Pointee returns a fresh pointee id.
func (a *Allocator) Pointee() int64 {
	id := a.next
	a.next++
	return id
}

// Peek returns the id the next call to Pointee would return.
func (a *Allocator) Peek() int64 { return a.next }

// Commit writes NextPointeeId (when the document has one).
func (a *Allocator) Commit() {
	if a.ix.NextPointeeID != nil {
		a.ix.NextPointeeID.SetValue(strconv.FormatInt(a.next, 10))
	}
}

// NextListID returns max(sibling Id)+1 among parent's children that are in the
// list-local space. Never use len(children): ids need not be contiguous.
func NextListID(parent *xmltree.Node) int64 {
	var mx int64 = -1
	for _, c := range parent.Children {
		if IsPointeeTag(c.Name) {
			continue
		}
		if id, ok := c.Int("Id"); ok && id > mx {
			mx = id
		}
	}
	return mx + 1
}

// NextNoteID returns the next free NoteId of a MidiClip and advances its
// NoteIdGenerator.
func NextNoteID(clip *xmltree.Node) (int64, error) {
	gen := clip.Find("Notes/NoteIdGenerator/NextId")
	var mx int64
	clip.Walk(func(n *xmltree.Node) bool {
		if n.Name == "MidiNoteEvent" {
			if id, ok := n.Int("NoteId"); ok && id > mx {
				mx = id
			}
		}
		return true
	})
	next := mx + 1
	if gen != nil {
		if v, err := strconv.ParseInt(gen.Value(), 10, 64); err == nil && v > next {
			next = v
		}
		gen.SetValue(strconv.FormatInt(next+1, 10))
		return next, nil
	}
	return 0, fmt.Errorf("MidiClip has no Notes/NoteIdGenerator/NextId")
}

// CloneOptions controls CloneSubtree.
type CloneOptions struct {
	// AllowExternalRefs keeps PointeeId references that point outside the
	// cloned subtree unchanged. Without it such a reference is an error,
	// because the clone would automate the original's parameters.
	AllowExternalRefs bool
}

// CloneSubtree deep-copies n, gives every pointee in the copy a new id from a,
// and rewrites PointeeId references inside the copy that pointed at the
// original's pointees. It returns the copy and the old→new id map.
func CloneSubtree(n *xmltree.Node, a *Allocator, opt CloneOptions) (*xmltree.Node, map[int64]int64, error) {
	c := n.Clone()
	remap := map[int64]int64{}
	var refs []*xmltree.Node
	c.Walk(func(x *xmltree.Node) bool {
		if x.Name == "PointeeId" {
			refs = append(refs, x)
		}
		if IsPointeeTag(x.Name) {
			if old, ok := x.Int("Id"); ok {
				nw := a.Pointee()
				remap[old] = nw
				x.SetAttr("Id", strconv.FormatInt(nw, 10))
			}
		}
		return true
	})
	for _, r := range refs {
		old, err := strconv.ParseInt(r.Value(), 10, 64)
		if err != nil {
			return nil, nil, fmt.Errorf("PointeeId %q is not a number", r.Value())
		}
		if nw, ok := remap[old]; ok {
			r.SetValue(strconv.FormatInt(nw, 10))
		} else if !opt.AllowExternalRefs {
			return nil, nil, fmt.Errorf("clone of <%s>: PointeeId %d points outside the cloned subtree", n.Name, old)
		}
	}
	return c, remap, nil
}
