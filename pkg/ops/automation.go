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
	"github.com/Schuchhardt/alsctl/pkg/schema"
	"github.com/Schuchhardt/alsctl/pkg/templates"
)

// Point is one automation breakpoint: a time in beats on the arrangement and
// a value in the parameter's own units (linear gain for volume and sends,
// true/false for switches).
type Point struct {
	Time  float64 `json:"time"`
	Value string  `json:"value"`
}

// Envelope is a parameter's arrangement automation.
type Envelope struct {
	Track  string `json:"track"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
	// Default is the value of the envelope's default event, which Live shows
	// before the first point.
	Default string  `json:"default"`
	Points  []Point `json:"points"`
	// Curved counts points that carry curve handles (kept by alsctl only
	// when it does not rewrite the envelope).
	Curved int `json:"curved,omitempty"`
}

// target is a parameter that can be automated, with its track.
type target struct {
	chain chain
	param Param
	label string
}

// mixerParam resolves a mixer parameter name: volume, pan, mute (the track
// activator), send:RETURN, tempo (main track), or the element name.
func mixerParam(s *als.LiveSet, c chain, name string) (target, error) {
	m := c.Node.Find("DeviceChain/Mixer")
	if m == nil {
		return target{}, fmt.Errorf("track %q has no mixer", c.Name)
	}
	var n *xmltree.Node
	label := strings.ToLower(name)
	switch label {
	case "volume":
		n = m.Child("Volume")
	case "pan":
		n = m.Child("Pan")
	case "mute", "speaker", "activator":
		n, label = m.Child("Speaker"), "mute"
	case "tempo":
		n = m.Child("Tempo")
	case "timesignature", "time-signature":
		return target{}, fmt.Errorf("automating the time signature is not supported (Live encodes it as one integer; see docs/format.md)")
	default:
		if rest, ok := strings.CutPrefix(name, "send:"); ok {
			rets := returns(s)
			i, err := findReturn(rets, rest)
			if err != nil {
				return target{}, err
			}
			holders := c.Node.FindAll("DeviceChain/Mixer/Sends/TrackSendHolder")
			if i >= len(holders) {
				return target{}, fmt.Errorf("track %q has %d sends, not %d", c.Name, len(holders), i+1)
			}
			n, label = holders[i].Child("Send"), "send:"+rets[i].Name()
			break
		}
		n = m.Child(name)
		label = name
	}
	if n == nil || !isParam(n) {
		return target{}, fmt.Errorf("track %q has no mixer parameter %q (volume, pan, mute, send:RETURN, tempo on main)", c.Name, name)
	}
	p := Param{Name: label, node: n}
	fillKind(&p)
	if n.Name == "Tempo" {
		lo, hi := 20.0, 999.0 // Live's tempo range; MidiControllerRange is only the MIDI-map range
		p.Min, p.Max = &lo, &hi
	}
	return target{chain: c, param: p, label: label}, nil
}

func fillKind(p *Param) {
	p.Value = p.node.Child("Manual").Value()
	switch {
	case p.Value == "true" || p.Value == "false":
		p.Kind = schema.KindBool
	default:
		if lo, hi, ok := paramRange(p.node); ok {
			p.Kind, p.Min, p.Max = schema.KindFloat, &lo, &hi
		} else if _, err := strconv.ParseInt(p.Value, 10, 64); err == nil {
			p.Kind = schema.KindInt
		} else {
			p.Kind = schema.KindFloat
		}
	}
}

// findTarget resolves a parameter on a track: a mixer parameter when devSel
// is empty, else a device parameter by the name alsctl device params shows.
func findTarget(s *als.LiveSet, trackSel, devSel, param string) (target, error) {
	c, err := findChain(s, trackSel)
	if err != nil {
		return target{}, err
	}
	if devSel == "" {
		return mixerParam(s, c, param)
	}
	dev, _, err := findDevice(c, devSel)
	if err != nil {
		return target{}, err
	}
	for _, p := range deviceParams(c.Node, dev) {
		if p.Name == param {
			return target{chain: c, param: p, label: templates.DeviceName(dev) + "/" + p.Name}, nil
		}
	}
	return target{}, fmt.Errorf("device %q on track %q has no parameter %q (alsctl device params lists them)", templates.DeviceName(dev), c.Name, param)
}

func envelopeOf(track, param *xmltree.Node) *xmltree.Node {
	id, ok := param.Child("AutomationTarget").Int("Id")
	if !ok {
		return nil
	}
	for _, env := range track.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope") {
		if valueOf(env, "EnvelopeTarget/PointeeId") == itoa(id) {
			return env
		}
	}
	return nil
}

func readEnvelope(t target, env *xmltree.Node) Envelope {
	e := Envelope{Track: t.chain.Name, Target: t.label, Kind: t.param.Kind, Points: []Point{}}
	var evs []*xmltree.Node
	if n := env.Find("Automation/Events"); n != nil {
		evs = n.Children
	}
	for _, ev := range evs {
		tm, _ := ev.Attr("Time")
		v, _ := ev.Attr("Value")
		f, _ := strconv.ParseFloat(tm, 64)
		if isDefaultTime(tm) {
			e.Default = v
			continue
		}
		if _, ok := ev.Attr("CurveControl1X"); ok {
			e.Curved++
		}
		e.Points = append(e.Points, Point{Time: f, Value: v})
	}
	return e
}

// ReadEnvelope returns a parameter's automation (no points when it has none).
func ReadEnvelope(s *als.LiveSet, trackSel, devSel, param string) (Envelope, error) {
	t, err := findTarget(s, trackSel, devSel, param)
	if err != nil {
		return Envelope{}, err
	}
	env := envelopeOf(t.chain.Node, t.param.node)
	if env == nil {
		return Envelope{Track: t.chain.Name, Target: t.label, Kind: t.param.Kind, Default: t.param.Value, Points: []Point{}}, nil
	}
	return readEnvelope(t, env), nil
}

// ListEnvelopes lists the automation envelopes of a track.
func ListEnvelopes(s *als.LiveSet, trackSel string) ([]Envelope, error) {
	c, err := findChain(s, trackSel)
	if err != nil {
		return nil, err
	}
	byID := map[string]*xmltree.Node{}
	c.Node.Walk(func(n *xmltree.Node) bool {
		if n.Name == "AutomationTarget" && n.Parent != nil && n.Parent.Child("Manual") != nil {
			if id, ok := n.AttrRaw("Id"); ok {
				byID[id] = n.Parent
			}
		}
		return true
	})
	out := []Envelope{}
	for _, env := range c.Node.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope") {
		pid := valueOf(env, "EnvelopeTarget/PointeeId")
		pn := byID[pid]
		t := target{chain: c, label: "pointee " + pid}
		if pn != nil {
			t.param = Param{node: pn}
			fillKind(&t.param)
			t.label = paramLabel(s, c, pn)
		}
		out = append(out, readEnvelope(t, env))
	}
	return out, nil
}

// paramLabel names a parameter the way the automation commands select it.
func paramLabel(s *als.LiveSet, c chain, p *xmltree.Node) string {
	if p.Parent != nil && p.Parent.Name == "Mixer" {
		switch p.Name {
		case "Volume", "Pan", "Tempo":
			return strings.ToLower(p.Name)
		case "Speaker":
			return "mute"
		}
		return p.Name
	}
	if p.Name == "Send" && p.Parent != nil && p.Parent.Name == "TrackSendHolder" {
		rets := returns(s)
		if i := p.Parent.Index(); i >= 0 && i < len(rets) {
			return "send:" + rets[i].Name()
		}
	}
	// the nearest enclosing device
	var dev *xmltree.Node
	for x := p; x != nil && x != c.Node; x = x.Parent {
		if x.Parent != nil && x.Parent.Name == "Devices" {
			dev = x
			break
		}
	}
	if dev == nil {
		return p.Path()
	}
	nested := dev.Parent != c.Node.Find("DeviceChain/DeviceChain/Devices")
	for _, q := range deviceParams(c.Node, dev) {
		if q.node == p {
			name := templates.DeviceName(dev) + "/" + q.Name
			if nested {
				name += " (in a rack)"
			}
			return name
		}
	}
	// a parameter of a rack's chain (its mixer, say), not of the device itself
	return templates.DeviceName(dev) + "/" + p.Name + " (in a rack)"
}

// AutomationOptions controls SetEnvelope.
type AutomationOptions struct {
	ParamOptions
}

var eventTag = map[string]string{schema.KindFloat: "FloatEvent", schema.KindBool: "BoolEvent", schema.KindInt: "EnumEvent"}

// parsePointValue accepts the parameter's own units, and dB (e.g. "-6dB")
// for volume and send faders.
func parsePointValue(t target, raw string, opt ParamOptions) (string, error) {
	low := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasSuffix(low, "db") {
		if n := t.param.node.Name; n != "Volume" && n != "Send" {
			return "", fmt.Errorf("%s: dB values are only for volume and send faders", t.label)
		}
		db, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(low, "db")), 64)
		if err != nil && strings.TrimSuffix(low, "db") != "-inf" {
			return "", fmt.Errorf("%s: %q is not a dB value", t.label, raw)
		}
		if strings.TrimSuffix(low, "db") == "-inf" {
			db = math.Inf(-1)
		}
		g := DBToGain(db)
		if t.param.Min != nil && g < *t.param.Min {
			g = *t.param.Min
		}
		raw = ftoa(g)
	}
	return parseParamValue(t.param, raw, opt)
}

// SetEnvelope replaces a parameter's arrangement automation with points (in
// time order; two points at one time make a step). The default event keeps
// its value. An envelope is created when the parameter has none, copied from
// an envelope of the same set.
func SetEnvelope(trackSel, devSel, param string, points []Point, opt AutomationOptions) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := findTarget(s, trackSel, devSel, param)
		if err != nil {
			return r, err
		}
		if len(points) == 0 {
			return r, fmt.Errorf("no points: use automation rm to clear an envelope")
		}
		tag := eventTag[t.param.Kind]
		pts := append([]Point(nil), points...)
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].Time < pts[j].Time })
		for i := range pts {
			p := &pts[i]
			if math.IsNaN(p.Time) || math.IsInf(p.Time, 0) || p.Time < 0 {
				return r, fmt.Errorf("%s: point time %v must be 0 or later", t.label, p.Time)
			}
			v, err := parsePointValue(t, p.Value, opt.ParamOptions)
			if err != nil {
				return r, err
			}
			p.Value = v
		}
		track := t.chain.Node
		env := envelopeOf(track, t.param.node)
		created := false
		if env == nil {
			env, err = newEnvelope(s, track, t.param.node)
			if err != nil {
				return r, err
			}
			created = true
		}
		events := env.Find("Automation/Events")
		if events == nil {
			return r, fmt.Errorf("%s: the envelope has no Automation/Events", t.label)
		}
		def := t.param.Value
		for _, ev := range events.Children {
			if tm, _ := ev.Attr("Time"); isDefaultTime(tm) {
				def, _ = ev.Attr("Value")
			}
		}
		old := len(events.Children) - 1
		events.Children = nil
		add := func(tm, v string) {
			e := &xmltree.Node{Name: tag}
			e.SetAttr("Id", strconv.Itoa(len(events.Children)))
			e.SetAttr("Time", tm)
			e.SetAttr("Value", v)
			events.AppendChild(e)
		}
		add(defaultEventTime, def)
		for _, p := range pts {
			add(ftoa(p.Time), p.Value)
		}
		if tv := env.Find("Automation/AutomationTransformViewState/TimeAndValueTransforms"); tv != nil {
			tv.Children = nil
		}
		if created {
			r.changef("%s on track %q: automation created with %d points", t.label, t.chain.Name, len(pts))
		} else {
			r.changef("%s on track %q: %d automation points replaced by %d", t.label, t.chain.Name, max(old, 0), len(pts))
		}
		if t.param.Plugin {
			r.warnf("%s is a plug-in parameter: the plug-in must expose it to Live for the automation to play", t.label)
		}
		return r, nil
	}
}

// newEnvelope adds an empty envelope for param to track, copied from an
// envelope of the set (every Live 12 set has the main track's Tempo one).
func newEnvelope(s *als.LiveSet, track, param *xmltree.Node) (*xmltree.Node, error) {
	list := track.Find("AutomationEnvelopes/Envelopes")
	if list == nil {
		return nil, fmt.Errorf("track has no AutomationEnvelopes/Envelopes (Live 8 sets keep automation inline; not supported)")
	}
	var src *xmltree.Node
	s.Doc.Root.Walk(func(n *xmltree.Node) bool {
		if src != nil {
			return false
		}
		if n.Name == "AutomationEnvelope" {
			src = n
			return false
		}
		return true
	})
	if src == nil {
		return nil, fmt.Errorf("the set has no automation envelope to copy the layout from")
	}
	env := src.Clone()
	env.ResetLayout()
	if env.Find("EnvelopeTarget/PointeeId") == nil || env.Find("Automation/Events") == nil {
		return nil, fmt.Errorf("the set's automation envelopes lack EnvelopeTarget/PointeeId or Automation/Events")
	}
	id, _ := param.Child("AutomationTarget").Int("Id")
	env.Find("EnvelopeTarget/PointeeId").SetValue(itoa(id))
	env.Find("Automation/Events").Children = nil
	if v := env.Find("Automation/AutomationTransformViewState/IsTransformPending"); v != nil {
		v.SetValue("false")
	}
	env.SetAttr("Id", itoa(ids.NextListID(list)))
	list.AppendChild(env)
	return env, nil
}

// RemoveEnvelope deletes a parameter's automation. The main track's Tempo
// envelope is kept with only its default event: Live 12 crashed loading sets
// without it.
func RemoveEnvelope(trackSel, devSel, param string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := findTarget(s, trackSel, devSel, param)
		if err != nil {
			return r, err
		}
		env := envelopeOf(t.chain.Node, t.param.node)
		if env == nil {
			return r, fmt.Errorf("%s on track %q has no automation", t.label, t.chain.Name)
		}
		events := env.Find("Automation/Events")
		n := 0
		if events != nil {
			n = len(events.Children) - 1
		}
		if t.param.node.Name == "Tempo" && t.param.node.Parent != nil && t.param.node.Parent.Name == "Mixer" && events != nil {
			var keep []*xmltree.Node
			for _, ev := range events.Children {
				if tm, _ := ev.Attr("Time"); isDefaultTime(tm) {
					ev.SetAttr("Id", "0")
					keep = append(keep, ev)
				}
			}
			events.Children = keep
			r.changef("tempo automation cleared (%d points); the envelope stays, as Live requires", n)
			return r, nil
		}
		env.Parent.RemoveChild(env)
		r.changef("%s on track %q: automation removed (%d points)", t.label, t.chain.Name, max(n, 0))
		return r, nil
	}
}
