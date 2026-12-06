// Package diff compares two versions of a Live set by meaning rather than by
// XML: tempo, locators, scenes, tracks, mixer, devices and their parameters,
// MIDI clips and notes, and automation.
//
// Tracks, devices and locators are matched by their ids, which edits keep, so
// a renamed track shows as a rename. Two unrelated sets compare poorly.
package diff

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
)

// Change is one difference.
type Change struct {
	// Kind is "added", "removed" or "changed".
	Kind string `json:"kind"`
	// Scope is what holds the item: "song", or `track "Kick"`.
	Scope string `json:"scope"`
	Item  string `json:"item"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	// Added and Removed count members of a collection that changed (notes of
	// a clip, points of an envelope).
	Added   int `json:"added,omitempty"`
	Removed int `json:"removed,omitempty"`
}

// String renders a change on one line.
func (c Change) String() string {
	var b strings.Builder
	b.WriteString(c.Scope)
	b.WriteString(": ")
	switch c.Kind {
	case "added":
		b.WriteString("+ " + c.Item)
		if c.To != "" {
			b.WriteString(" (" + c.To + ")")
		}
	case "removed":
		b.WriteString("- " + c.Item)
		if c.From != "" {
			b.WriteString(" (" + c.From + ")")
		}
	default:
		b.WriteString(c.Item)
		if c.Added > 0 || c.Removed > 0 {
			fmt.Fprintf(&b, " +%d -%d", c.Added, c.Removed)
		} else {
			b.WriteString(" " + show(c.From) + " -> " + show(c.To))
		}
	}
	return b.String()
}

func show(v string) string {
	if v == "" {
		return `""`
	}
	return v
}

// entry is one comparable fact of a set.
type entry struct {
	key     string // segments joined by sep; a parent's key is a prefix
	scope   string
	item    string
	value   string
	summary string   // shown when the entry is added or removed
	set     []string // compared as a multiset when not nil
}

const sep = "\x1f"

type snap struct {
	order   []string
	entries map[string]entry
}

func (s *snap) add(e entry) {
	if _, ok := s.entries[e.key]; !ok {
		s.order = append(s.order, e.key)
	}
	s.entries[e.key] = e
}

func key(parts ...string) string { return strings.Join(parts, sep) }

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func db(v float64) string { return fmt.Sprintf("%+.2f dB", v) }

func snapshot(s *als.LiveSet) *snap {
	sn := &snap{entries: map[string]entry{}}
	song := "song"
	if v, ok := s.Tempo(); ok {
		sn.add(entry{key: key("song", "tempo"), scope: song, item: "tempo", value: num(v)})
	}
	if n, d, ok := s.TimeSignature(); ok {
		sn.add(entry{key: key("song", "timesig"), scope: song, item: "time signature", value: fmt.Sprintf("%d/%d", n, d)})
	}
	for _, l := range s.Locators() {
		sn.add(entry{key: key("locator", strconv.FormatInt(l.ID, 10)), scope: song, item: fmt.Sprintf("locator id:%d", l.ID),
			value: fmt.Sprintf("%q at beat %s", l.Name, num(l.Time)), summary: fmt.Sprintf("%q at beat %s", l.Name, num(l.Time))})
	}
	names := map[string]int{}
	for _, sc := range s.Scenes() {
		names[sc.Find("Name").Value()]++
	}
	for i, sc := range s.Scenes() {
		name := sc.Find("Name").Value()
		k := "name:" + name
		if names[name] > 1 || name == "" {
			k = "index:" + strconv.Itoa(i)
		}
		tempo := "none"
		if sc.Find("IsTempoEnabled").Value() == "true" {
			tempo = sc.Find("Tempo").Value() + " BPM"
		}
		item := fmt.Sprintf("scene %q", name)
		if name == "" {
			item = fmt.Sprintf("scene %d", i)
		}
		sn.add(entry{key: key("scene", k), scope: song, item: item, summary: "position " + strconv.Itoa(i)})
		sn.add(entry{key: key("scene", k, "tempo"), scope: song, item: item + " tempo", value: tempo})
	}
	byID := map[int64]string{}
	for _, t := range s.Tracks() {
		byID[t.ID()] = t.Name()
	}
	for _, t := range s.Tracks() {
		sel := "id:" + strconv.FormatInt(t.ID(), 10)
		tk := key("track", sel)
		scope := fmt.Sprintf("track %q", t.Name())
		sn.add(entry{key: tk, scope: "song", item: fmt.Sprintf("track %q", t.Name()), summary: fmt.Sprintf("%s, %s", t.Kind(), sel)})
		sn.add(entry{key: key(tk, "name"), scope: scope, item: "name", value: t.Name()})
		sn.add(entry{key: key(tk, "color"), scope: scope, item: "color", value: t.Node.Find("Color").Value()})
		group := "none"
		if g := t.GroupID(); g >= 0 {
			group = fmt.Sprintf("%q", byID[g])
		}
		sn.add(entry{key: key(tk, "group"), scope: scope, item: "group", value: group})
		if m, err := ops.ReadMixer(s, sel); err == nil {
			sn.add(entry{key: key(tk, "output"), scope: scope, item: "output", value: m.Output})
			if m.Input != "" {
				sn.add(entry{key: key(tk, "input"), scope: scope, item: "input", value: m.Input})
			}
			sn.add(entry{key: key(tk, "volume"), scope: scope, item: "volume", value: db(m.VolumeDB)})
			sn.add(entry{key: key(tk, "pan"), scope: scope, item: "pan", value: num(m.Pan)})
			sn.add(entry{key: key(tk, "mute"), scope: scope, item: "muted", value: strconv.FormatBool(m.Mute)})
			sends := make([]string, 0, len(m.SendsDB))
			for r := range m.SendsDB {
				sends = append(sends, r)
			}
			sort.Strings(sends)
			for _, r := range sends {
				sn.add(entry{key: key(tk, "send", r), scope: scope, item: "send to " + strconv.Quote(r), value: db(m.SendsDB[r])})
			}
		}
		devices(sn, s, t.Node, sel, tk, scope)
		if t.Kind() == "MidiTrack" {
			clips(sn, s, sel, tk, scope)
		}
		automation(sn, s, sel, tk, scope)
	}
	if m := s.MainTrack(); m != nil {
		tk := key("track", "main")
		scope := "main track"
		if v, err := strconv.ParseFloat(m.Find("DeviceChain/Mixer/Volume/Manual").Value(), 64); err == nil {
			sn.add(entry{key: key(tk, "volume"), scope: scope, item: "volume", value: db(ops.GainToDB(v))})
		}
		devices(sn, s, m, "main", tk, scope)
		automation(sn, s, "main", tk, scope)
	}
	return sn
}

func short(text string) string {
	h := sha256.Sum256([]byte(strings.Join(strings.Fields(text), "")))
	return hex.EncodeToString(h[:6])
}

func devices(sn *snap, s *als.LiveSet, track *xmltree.Node, sel, tk, scope string) {
	ds, err := ops.ListDevices(s, sel)
	if err != nil {
		return
	}
	nodes := map[string]*xmltree.Node{}
	if d := track.Find("DeviceChain/DeviceChain/Devices"); d != nil {
		for _, n := range d.Children {
			id, _ := n.Attr("Id")
			nodes[id] = n
		}
	}
	for _, d := range ds {
		id := strconv.FormatInt(d.ID, 10)
		dk := key(tk, "device", id)
		item := fmt.Sprintf("device %q", d.Name)
		sn.add(entry{key: dk, scope: scope, item: item, summary: fmt.Sprintf("%s, id:%s, position %d", d.Tag, id, d.Index)})
		sn.add(entry{key: key(dk, "position"), scope: scope, item: item + " position", value: strconv.Itoa(d.Index)})
		sn.add(entry{key: key(dk, "on"), scope: scope, item: item + " on", value: strconv.FormatBool(d.On)})
		if n := nodes[id]; n != nil {
			if b := n.Find("PluginDesc/VstPluginInfo/Preset/VstPreset/Buffer"); b != nil {
				sn.add(entry{key: key(dk, "preset"), scope: scope, item: item + " plug-in state", value: "sha256:" + short(b.Text)})
			}
		}
		ps, err := ops.DeviceParams(s, sel, "id:"+id)
		if err != nil {
			continue
		}
		for _, p := range ps {
			sn.add(entry{key: key(dk, "param", p.Name), scope: scope, item: item + " " + p.Name, value: p.Value})
		}
	}
}

func clips(sn *snap, s *als.LiveSet, sel, tk, scope string) {
	song, err := ops.ExportClips(s, sel)
	if err != nil {
		return
	}
	for _, c := range song.Clips {
		var where string
		if c.Start != nil {
			where = "arr@" + num(*c.Start)
		} else {
			where = "slot " + *c.Scene
		}
		ck := key(tk, "clip", where)
		item := fmt.Sprintf("clip %s %q", where, c.Name)
		notes := make([]string, 0, len(c.Notes))
		for _, n := range c.Notes {
			m := ""
			if n.Mute {
				m = " muted"
			}
			notes = append(notes, fmt.Sprintf("%d@%s+%s v%s%s", n.Pitch, num(n.StartTime), num(n.Duration), num(n.Velocity), m))
		}
		sn.add(entry{key: ck, scope: scope, item: item, summary: fmt.Sprintf("%s beats, %d notes", num(c.Length), len(c.Notes))})
		sn.add(entry{key: key(ck, "name"), scope: scope, item: item + " name", value: c.Name})
		sn.add(entry{key: key(ck, "length"), scope: scope, item: item + " length", value: num(c.Length)})
		loop := "off"
		if c.Loop.On {
			loop = "on"
		}
		sn.add(entry{key: key(ck, "loop"), scope: scope, item: item + " loop", value: fmt.Sprintf("%s %s..%s", loop, num(c.Loop.Start), num(c.Loop.End))})
		sn.add(entry{key: key(ck, "color"), scope: scope, item: item + " color", value: strconv.Itoa(*c.Color)})
		sn.add(entry{key: key(ck, "notes"), scope: scope, item: item + " notes", set: notes})
	}
}

func automation(sn *snap, s *als.LiveSet, sel, tk, scope string) {
	es, err := ops.ListEnvelopes(s, sel)
	if err != nil {
		return
	}
	for _, e := range es {
		ak := key(tk, "automation", e.Target)
		item := "automation of " + e.Target
		pts := make([]string, 0, len(e.Points))
		for _, p := range e.Points {
			v := p.Value
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				v = num(f)
			}
			pts = append(pts, num(p.Time)+"="+v)
		}
		sn.add(entry{key: ak, scope: scope, item: item, summary: fmt.Sprintf("%d points", len(pts))})
		sn.add(entry{key: key(ak, "points"), scope: scope, item: item + " points", set: pts})
	}
}

// Compare lists what changed from a to b, in b's order (removals in a's).
func Compare(a, b *als.LiveSet) []Change {
	sa, sb := snapshot(a), snapshot(b)
	gone := map[string]bool{} // keys added or removed as a whole
	under := func(k string) bool {
		for p := k; ; {
			i := strings.LastIndex(p, sep)
			if i < 0 {
				return false
			}
			p = p[:i]
			if gone[p] {
				return true
			}
		}
	}
	out := []Change{}
	for _, k := range sa.order {
		if _, ok := sb.entries[k]; !ok {
			gone[k] = true
			if under(k) {
				continue
			}
			e := sa.entries[k]
			if e.summary == "" && e.set == nil && e.value != "" {
				e.summary = e.value
			}
			out = append(out, Change{Kind: "removed", Scope: e.scope, Item: e.item, From: e.summary})
		}
	}
	for _, k := range sb.order {
		e := sb.entries[k]
		old, ok := sa.entries[k]
		if !ok {
			gone[k] = true
			if under(k) {
				continue
			}
			sum := e.summary
			if sum == "" && e.set == nil {
				sum = e.value
			}
			out = append(out, Change{Kind: "added", Scope: e.scope, Item: e.item, To: sum})
			continue
		}
		if e.set != nil || old.set != nil {
			add, rm := multiset(old.set, e.set)
			if add+rm > 0 {
				out = append(out, Change{Kind: "changed", Scope: e.scope, Item: e.item, Added: add, Removed: rm})
			}
			continue
		}
		if old.value != e.value {
			out = append(out, Change{Kind: "changed", Scope: e.scope, Item: e.item, From: old.value, To: e.value})
		}
	}
	return out
}

func multiset(a, b []string) (added, removed int) {
	n := map[string]int{}
	for _, x := range a {
		n[x]++
	}
	for _, x := range b {
		n[x]--
	}
	for _, v := range n {
		if v > 0 {
			removed += v
		} else {
			added -= v
		}
	}
	return
}
