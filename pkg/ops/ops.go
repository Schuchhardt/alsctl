// Package ops edits Live sets offline: tracks, mixer, routing, scenes, tempo,
// time signature, locators, devices, device parameters, VST2 presets, MIDI
// clips and notes, and arrangement automation.
//
// Every operation changes the in-memory document only. Check runs one under
// the structural validator: it refuses changes that introduce a high or
// critical finding, and checks that the serialized result parses back to a
// valid set. New elements are always cloned from elements of the same set
// (with pointee ids remapped), never written from scratch, except locators,
// whose five children are known from every Live 12 set seen, MIDI notes and
// key tracks (their attributes and children are the same in every clip
// seen), automation events, and a MIDI clip in a set that has none (the one
// layout every Live 12.0 clip seen had).
package ops

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

// Result describes what an operation did.
type Result struct {
	Changes  []string `json:"changes"`
	Warnings []string `json:"warnings,omitempty"`
}

func (r *Result) changef(format string, args ...any) {
	r.Changes = append(r.Changes, fmt.Sprintf(format, args...))
}

func (r *Result) warnf(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

// Op is one edit.
type Op func(s *als.LiveSet) (Result, error)

// Check applies op and refuses the result when it adds a high or critical
// validator finding, or when the serialized document does not parse back
// into a set with the same findings.
func Check(s *als.LiveSet, op Op) (Result, error) {
	before := counts(validate.Run(s, validate.Options{}))
	res, err := op(s)
	if err != nil {
		return res, err
	}
	after := validate.Run(s, validate.Options{})
	if bad := worse(before, after); len(bad) > 0 {
		return res, fmt.Errorf("refused: the edit would add %s", strings.Join(bad, "; "))
	}
	back, err := als.Parse(s.Doc.Bytes())
	if err != nil {
		return res, fmt.Errorf("refused: the edited set does not parse back: %w", err)
	}
	if bad := worse(before, validate.Run(back, validate.Options{})); len(bad) > 0 {
		return res, fmt.Errorf("refused after re-reading: %s", strings.Join(bad, "; "))
	}
	return res, nil
}

func counts(r validate.Report) map[string]int {
	m := map[string]int{}
	for _, f := range r.Findings {
		if f.Severity >= validate.High {
			m[f.Code]++
		}
	}
	return m
}

func worse(before map[string]int, after validate.Report) []string {
	var out []string
	seen := map[string]bool{}
	now := counts(after)
	for _, f := range after.Findings {
		if f.Severity >= validate.High && now[f.Code] > before[f.Code] && !seen[f.Code] {
			seen[f.Code] = true
			out = append(out, f.Code+": "+f.Message)
		}
	}
	sort.Strings(out)
	return out
}

// FindTrack resolves a track selector: "id:N" (the track's Id), an exact
// name, or else a 0-based index into LiveSet/Tracks (as Live's API counts).
// An ambiguous name is an error.
func FindTrack(s *als.LiveSet, sel string) (als.Track, error) {
	tracks := s.Tracks()
	if rest, ok := strings.CutPrefix(sel, "id:"); ok {
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return als.Track{}, fmt.Errorf("bad track id %q", rest)
		}
		for _, t := range tracks {
			if t.ID() == id {
				return t, nil
			}
		}
		return als.Track{}, fmt.Errorf("no track with id %d", id)
	}
	var hits []als.Track
	for _, t := range tracks {
		if t.Name() == sel {
			hits = append(hits, t)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
	default:
		var where []string
		for _, h := range hits {
			where = append(where, fmt.Sprintf("index %d (id:%d)", h.Index, h.ID()))
		}
		return als.Track{}, fmt.Errorf("%d tracks are named %q: %s; select one with id:N", len(hits), sel, strings.Join(where, ", "))
	}
	if i, err := strconv.Atoi(sel); err == nil {
		if i < 0 || i >= len(tracks) {
			return als.Track{}, fmt.Errorf("track index %d out of range (0..%d)", i, len(tracks)-1)
		}
		return tracks[i], nil
	}
	return als.Track{}, fmt.Errorf("no track named %q", sel)
}

// value helpers ------------------------------------------------------------

func setValue(n *xmltree.Node, path, v string) error {
	c := n.Find(path)
	if c == nil {
		return fmt.Errorf("%s: no <%s>", n.Path(), path)
	}
	c.SetValue(v)
	return nil
}

func valueOf(n *xmltree.Node, path string) string {
	if c := n.Find(path); c != nil {
		return c.Value()
	}
	return ""
}

func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// renumber gives children of parent named tag the Ids 0..n-1 in order, as
// Live writes scenes and clip slots.
func renumber(nodes []*xmltree.Node) {
	for i, n := range nodes {
		n.SetAttr("Id", strconv.Itoa(i))
	}
}

func maxID(nodes []*xmltree.Node) int64 {
	var mx int64 = -1
	for _, n := range nodes {
		if id, ok := n.Int("Id"); ok && id > mx {
			mx = id
		}
	}
	return mx
}

// clone deep-copies n with fresh pointee ids (references inside the copy
// follow) and stores the new NextPointeeId.
func clone(s *als.LiveSet, n *xmltree.Node) (*xmltree.Node, error) {
	a := ids.NewAllocator(ids.Build(s.Doc.Root))
	c, _, err := ids.CloneSubtree(n, a, ids.CloneOptions{})
	if err != nil {
		return nil, err
	}
	a.Commit()
	return c, nil
}

// insertAt puts c among parent's children at index i (len appends).
func insertAt(parent, c *xmltree.Node, i int) {
	if i >= len(parent.Children) {
		parent.AppendChild(c)
		return
	}
	parent.InsertChild(i, c)
}
