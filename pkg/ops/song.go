package ops

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// defaultEventTime is where every envelope keeps its default value.
const defaultEventTime = "-63072000"

// isDefaultTime reports whether an event time is the default event's: Live
// writes -63072000, other tools have written it as -6.3072e+07.
func isDefaultTime(tm string) bool {
	f, err := strconv.ParseFloat(tm, 64)
	return err == nil && f <= -63072000+1
}

func mainMixer(s *als.LiveSet) (*xmltree.Node, error) {
	m := s.MainTrack()
	if m == nil {
		return nil, fmt.Errorf("the set has no main track")
	}
	mx := m.Find("DeviceChain/Mixer")
	if mx == nil {
		return nil, fmt.Errorf("the main track has no mixer")
	}
	return mx, nil
}

// envelopeEvents returns the events of the envelope on track that targets
// param (an element with AutomationTarget), or nil.
func envelopeEvents(track, param *xmltree.Node) []*xmltree.Node {
	id, ok := param.Child("AutomationTarget").Int("Id")
	if !ok {
		return nil
	}
	for _, env := range track.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope") {
		if valueOf(env, "EnvelopeTarget/PointeeId") == itoa(id) {
			if ev := env.Find("Automation/Events"); ev != nil {
				return ev.Children
			}
		}
	}
	return nil
}

// setParam sets a parameter's Manual value and, when an envelope targets it,
// the envelope's default event, which Live reads back as the value. Further
// events mean the parameter is automated: they are kept, with a warning.
func setParam(r *Result, track, param *xmltree.Node, what, v string) error {
	if err := setValue(param, "Manual", v); err != nil {
		return err
	}
	evs := envelopeEvents(track, param)
	for _, ev := range evs {
		if t, _ := ev.Attr("Time"); isDefaultTime(t) {
			ev.SetAttr("Value", v)
		}
	}
	if n := len(evs) - 1; n > 0 {
		points := "points"
		if n == 1 {
			points = "point"
		}
		r.warnf("%s is automated (%d envelope %s): arrangement playback follows the envelope; only its default value changed", what, n, points)
	}
	return nil
}

// SetTempo sets the song tempo in BPM (Live's range is 20 to 999).
func SetTempo(bpm float64) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if math.IsNaN(bpm) || bpm < 20 || bpm > 999 {
			return r, fmt.Errorf("tempo %v out of Live's range 20..999 BPM", bpm)
		}
		mx, err := mainMixer(s)
		if err != nil {
			return r, err
		}
		p := mx.Child("Tempo")
		if p == nil {
			return r, fmt.Errorf("the main mixer has no Tempo")
		}
		old := valueOf(p, "Manual")
		if err := setParam(&r, s.MainTrack(), p, "tempo", ftoa(bpm)); err != nil {
			return r, err
		}
		r.changef("tempo %s -> %s BPM", old, ftoa(bpm))
		return r, nil
	}
}

// EncodeTimeSignature is Live's single-integer time signature:
// 99*log2(denominator) + numerator - 1. Only 4/4 (201) has been seen in real
// sets; the formula is a hypothesis for anything else.
func EncodeTimeSignature(num, den int) (int, error) {
	if num < 1 || num > 99 {
		return 0, fmt.Errorf("numerator %d out of 1..99", num)
	}
	exp := -1
	for e, d := range []int{1, 2, 4, 8, 16} {
		if d == den {
			exp = e
		}
	}
	if exp < 0 {
		return 0, fmt.Errorf("denominator %d is not 1, 2, 4, 8 or 16", den)
	}
	return 99*exp + num - 1, nil
}

// ParseTimeSignature reads "N/D".
func ParseTimeSignature(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, "/")
	n, e1 := strconv.Atoi(a)
	d, e2 := strconv.Atoi(b)
	if !ok || e1 != nil || e2 != nil {
		return 0, 0, fmt.Errorf("time signature %q is not N/D", s)
	}
	return n, d, nil
}

// SetTimeSignature sets the song time signature. Anything but 4/4 relies on
// the unverified encoding and needs unverified=true.
func SetTimeSignature(num, den int, unverified bool) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		v, err := EncodeTimeSignature(num, den)
		if err != nil {
			return r, err
		}
		if v != 201 && !unverified {
			return r, fmt.Errorf("only 4/4 has been verified against sets Live wrote; %d/%d would be written as %d by an inferred formula (pass --unverified to accept)", num, den, v)
		}
		mx, err := mainMixer(s)
		if err != nil {
			return r, err
		}
		p := mx.Child("TimeSignature")
		if p == nil {
			return r, fmt.Errorf("the main mixer has no TimeSignature")
		}
		on, od, _ := s.TimeSignature()
		if err := setParam(&r, s.MainTrack(), p, "time signature", strconv.Itoa(v)); err != nil {
			return r, err
		}
		r.changef("time signature %d/%d -> %d/%d", on, od, num, den)
		if v != 201 {
			r.warnf("time signature %d/%d written as %d with an unverified encoding: open the set in Live and check it", num, den, v)
		}
		return r, nil
	}
}

// locators -----------------------------------------------------------------

func locatorList(s *als.LiveSet) (*xmltree.Node, error) {
	l := s.LiveSetNode().Find("Locators/Locators")
	if l == nil {
		return nil, fmt.Errorf("the set has no Locators/Locators list")
	}
	return l, nil
}

// FindLocator resolves "id:N" or an exact, unique locator name.
func FindLocator(s *als.LiveSet, sel string) (als.Locator, error) {
	locs := s.Locators()
	if rest, ok := strings.CutPrefix(sel, "id:"); ok {
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return als.Locator{}, fmt.Errorf("bad locator id %q", rest)
		}
		for _, l := range locs {
			if l.ID == id {
				return l, nil
			}
		}
		return als.Locator{}, fmt.Errorf("no locator with id %d", id)
	}
	var hits []als.Locator
	for _, l := range locs {
		if l.Name == sel {
			hits = append(hits, l)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return als.Locator{}, fmt.Errorf("no locator named %q", sel)
	}
	return als.Locator{}, fmt.Errorf("%d locators are named %q; select one with id:N", len(hits), sel)
}

func checkBeats(t float64) error {
	if math.IsNaN(t) || math.IsInf(t, 0) || t < 0 {
		return fmt.Errorf("time %v must be a beat position >= 0", t)
	}
	return nil
}

// sortLocators keeps the list ordered by time, as Live writes it.
func sortLocators(list *xmltree.Node) {
	time := func(n *xmltree.Node) float64 {
		f, _ := strconv.ParseFloat(valueOf(n, "Time"), 64)
		return f
	}
	sort.SliceStable(list.Children, func(i, j int) bool { return time(list.Children[i]) < time(list.Children[j]) })
}

// AddLocator adds a locator at a beat position. It clones an existing
// locator when there is one; otherwise it writes the five children every
// Live 12 locator has (LomId, Time, Name, Annotation, IsSongStart).
func AddLocator(beats float64, name string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if err := checkBeats(beats); err != nil {
			return r, err
		}
		list, err := locatorList(s)
		if err != nil {
			return r, err
		}
		for _, l := range s.Locators() {
			if l.Time == beats {
				r.warnf("locator %q is already at beat %s", l.Name, ftoa(beats))
			}
		}
		var loc *xmltree.Node
		if len(list.Children) > 0 {
			loc, err = clone(s, list.Children[0])
			if err != nil {
				return r, err
			}
			for _, c := range []struct{ path, v string }{{"LomId", "0"}, {"Annotation", ""}, {"IsSongStart", "false"}} {
				if n := loc.Child(c.path); n != nil {
					n.SetValue(c.v)
				}
			}
		} else {
			loc = &xmltree.Node{Name: "Locator"}
			for _, c := range []struct{ name, v string }{{"LomId", "0"}, {"Time", "0"}, {"Name", ""}, {"Annotation", ""}, {"IsSongStart", "false"}} {
				loc.AppendChild(&xmltree.Node{Name: c.name, Attrs: []xmltree.Attr{{Name: "Value", Raw: xmltree.Escape(c.v)}}})
			}
		}
		id := maxID(list.Children) + 1
		loc.SetAttr("Id", itoa(id))
		if err := setValue(loc, "Time", ftoa(beats)); err != nil {
			return r, err
		}
		if err := setValue(loc, "Name", name); err != nil {
			return r, err
		}
		list.AppendChild(loc)
		sortLocators(list)
		r.changef("locator %q added at beat %s (id %d)", name, ftoa(beats), id)
		return r, nil
	}
}

// RenameLocator renames a locator.
func RenameLocator(sel, name string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		l, err := FindLocator(s, sel)
		if err != nil {
			return r, err
		}
		if err := setValue(l.Node, "Name", name); err != nil {
			return r, err
		}
		r.changef("locator %q renamed to %q", l.Name, name)
		return r, nil
	}
}

// MoveLocator moves a locator to another beat.
func MoveLocator(sel string, beats float64) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if err := checkBeats(beats); err != nil {
			return r, err
		}
		l, err := FindLocator(s, sel)
		if err != nil {
			return r, err
		}
		if err := setValue(l.Node, "Time", ftoa(beats)); err != nil {
			return r, err
		}
		sortLocators(l.Node.Parent)
		r.changef("locator %q moved from beat %s to %s", l.Name, ftoa(l.Time), ftoa(beats))
		return r, nil
	}
}

// RemoveLocator deletes a locator.
func RemoveLocator(sel string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		l, err := FindLocator(s, sel)
		if err != nil {
			return r, err
		}
		l.Node.Parent.RemoveChild(l.Node)
		r.changef("locator %q at beat %s removed", l.Name, ftoa(l.Time))
		return r, nil
	}
}
