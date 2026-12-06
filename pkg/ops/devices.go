package ops

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/schema"
	"github.com/Schuchhardt/alsctl/pkg/templates"
)

// chain is a track whose device chain is edited: a track of LiveSet/Tracks,
// or the main track (selector "main" when no track has that name).
type chain struct {
	Kind, Name string
	Node       *xmltree.Node
}

func findChain(s *als.LiveSet, sel string) (chain, error) {
	t, err := FindTrack(s, sel)
	if err == nil {
		return chain{Kind: t.Kind(), Name: t.Name(), Node: t.Node}, nil
	}
	if strings.EqualFold(sel, "main") || strings.EqualFold(sel, "master") {
		if m := s.MainTrack(); m != nil {
			return chain{Kind: m.Name, Name: "Main", Node: m}, nil
		}
	}
	return chain{}, err
}

func (c chain) devicesNode() (*xmltree.Node, error) {
	d := c.Node.Find("DeviceChain/DeviceChain/Devices")
	if d == nil {
		return nil, fmt.Errorf("track %q has no device chain", c.Name)
	}
	return d, nil
}

// DeviceInfo describes a device on a track's chain.
type DeviceInfo struct {
	Index    int    `json:"index"`
	ID       int64  `json:"id"`
	Tag      string `json:"tag"`
	Name     string `json:"name"`
	Category string `json:"category"`
	On       bool   `json:"on"`
	Plugin   string `json:"plugin,omitempty"`
	// Configured counts plug-in parameters configured in Live.
	Configured int `json:"configured_params,omitempty"`
}

// ListDevices lists the devices of a track's own chain (not inside racks).
func ListDevices(s *als.LiveSet, trackSel string) ([]DeviceInfo, error) {
	c, err := findChain(s, trackSel)
	if err != nil {
		return nil, err
	}
	d, err := c.devicesNode()
	if err != nil {
		return nil, err
	}
	cats := templates.ChainCategories(c.Kind, d.Children)
	out := []DeviceInfo{}
	for i, dev := range d.Children {
		id, _ := dev.Int("Id")
		info := DeviceInfo{Index: i, ID: id, Tag: dev.Name, Name: templates.DeviceName(dev), Category: cats[i],
			On: dev.Find("On/Manual").Value() != "false", Plugin: dev.Find("PluginDesc/VstPluginInfo/PlugName").Value()}
		info.Configured = len(pluginParams(dev))
		out = append(out, info)
	}
	return out, nil
}

// FindDevice resolves a device selector on a chain: "id:N" (the device's
// list Id), an exact unique name (as ListDevices names it), or a 0-based index.
func findDevice(c chain, sel string) (*xmltree.Node, int, error) {
	d, err := c.devicesNode()
	if err != nil {
		return nil, 0, err
	}
	devs := d.Children
	if rest, ok := strings.CutPrefix(sel, "id:"); ok {
		for i, dev := range devs {
			if v, _ := dev.Attr("Id"); v == rest {
				return dev, i, nil
			}
		}
		return nil, 0, fmt.Errorf("track %q has no device with id %s", c.Name, rest)
	}
	hit := -1
	for i, dev := range devs {
		if templates.DeviceName(dev) == sel || dev.Name == sel {
			if hit >= 0 {
				return nil, 0, fmt.Errorf("several devices on %q match %q: use its index or id:N", c.Name, sel)
			}
			hit = i
		}
	}
	if hit >= 0 {
		return devs[hit], hit, nil
	}
	if i, err := strconv.Atoi(sel); err == nil {
		if i < 0 || i >= len(devs) {
			return nil, 0, fmt.Errorf("device index %d out of range (track %q has %d devices)", i, c.Name, len(devs))
		}
		return devs[i], i, nil
	}
	return nil, 0, fmt.Errorf("no device %q on track %q", sel, c.Name)
}

// ---- parameters ----

// Param is one automatable parameter of a device.
type Param struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"` // bool, float or int
	Value string   `json:"value"`
	Min   *float64 `json:"min,omitempty"`
	Max   *float64 `json:"max,omitempty"`
	// Plugin marks a plug-in parameter configured in Live; its value is 0..1.
	Plugin    bool `json:"plugin,omitempty"`
	Automated bool `json:"automated,omitempty"`

	node *xmltree.Node
}

func isParam(n *xmltree.Node) bool {
	return n.Child("Manual") != nil && n.Child("AutomationTarget") != nil
}

// pluginParams returns the configured parameters of a plug-in device
// (ParameterId other than -1), named by ParameterName.
func pluginParams(dev *xmltree.Node) []Param {
	var out []Param
	for _, p := range dev.FindAll("ParameterList/PluginFloatParameter") {
		if p.Find("ParameterId").Value() == "-1" {
			continue
		}
		if pv := p.Child("ParameterValue"); pv != nil && isParam(pv) {
			out = append(out, Param{Name: p.Find("ParameterName").Value(), Plugin: true, node: pv})
		}
	}
	return out
}

// deviceParams lists a device's parameters: native ones by their element
// path inside the device (as every set names them, e.g. Bands.0/ParameterA/Gain),
// not descending into rack chains, then configured plug-in parameters.
func deviceParams(track, dev *xmltree.Node) []Param {
	var out []Param
	var walk func(n *xmltree.Node, prefix string)
	walk = func(n *xmltree.Node, prefix string) {
		for _, c := range n.Children {
			switch c.Name {
			case "Branches", "ParameterList", "PluginDesc":
				continue
			}
			name := prefix + c.Name
			if isParam(c) {
				out = append(out, Param{Name: name, node: c})
				continue
			}
			walk(c, name+"/")
		}
	}
	walk(dev, "")
	out = append(out, pluginParams(dev)...)
	seen := map[string]int{}
	for i := range out {
		p := &out[i]
		seen[p.Name]++
		if n := seen[p.Name]; n > 1 {
			p.Name = fmt.Sprintf("%s[%d]", p.Name, n)
		}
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
		p.Automated = len(envelopeEvents(track, p.node)) > 1
	}
	return out
}

// DeviceParams lists the parameters of a device.
func DeviceParams(s *als.LiveSet, trackSel, devSel string) ([]Param, error) {
	c, err := findChain(s, trackSel)
	if err != nil {
		return nil, err
	}
	dev, _, err := findDevice(c, devSel)
	if err != nil {
		return nil, err
	}
	return deviceParams(c.Node, dev), nil
}

// ParamOptions controls SetDeviceParams.
type ParamOptions struct {
	// Schema, inferred from the user's sets, gives the values seen for
	// integer parameters without a range (modes, enums).
	Schema *schema.Schema
	// Unverified accepts integer values the schema cannot confirm.
	Unverified bool
}

func parseBool(v string) (string, bool) {
	switch strings.ToLower(v) {
	case "true", "on", "1", "yes":
		return "true", true
	case "false", "off", "0", "no":
		return "false", true
	}
	return "", false
}

// SetDeviceParams sets parameters of a device by name. Values are checked
// against each parameter's MidiControllerRange; integer parameters without a
// range (modes) against the values the schema saw, or need Unverified.
func SetDeviceParams(trackSel, devSel string, values map[string]string, opt ParamOptions) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		c, err := findChain(s, trackSel)
		if err != nil {
			return r, err
		}
		dev, _, err := findDevice(c, devSel)
		if err != nil {
			return r, err
		}
		params := deviceParams(c.Node, dev)
		byName := map[string]Param{}
		for _, p := range params {
			byName[p.Name] = p
		}
		names := make([]string, 0, len(values))
		for k := range values {
			names = append(names, k)
		}
		sort.Strings(names)
		who := fmt.Sprintf("%q on track %q", templates.DeviceName(dev), c.Name)
		for _, name := range names {
			raw := values[name]
			p, ok := byName[name]
			if !ok {
				return r, fmt.Errorf("device %s has no parameter %q (alsctl device params lists them)", who, name)
			}
			v, err := parseParamValue(p, raw, opt)
			if err != nil {
				return r, err
			}
			if err := setParam(&r, c.Node, p.node, who+" "+name, v); err != nil {
				return r, err
			}
			r.changef("%s %s: %s -> %s", who, name, p.Value, v)
			if p.Plugin {
				r.warnf("%s is a plug-in parameter: Live applies this value over the plug-in's preset when it loads the set", name)
			}
		}
		if len(r.Changes) == 0 {
			return r, fmt.Errorf("nothing to change")
		}
		return r, nil
	}
}

// parseParamValue checks a value for a parameter and returns it as Live
// writes it: on/off for bools, within MidiControllerRange for ranged
// parameters, a value the schema saw (or Unverified) for integer choices.
func parseParamValue(p Param, raw string, opt ParamOptions) (string, error) {
	name := p.Name
	var v string
	switch {
	case p.Kind == schema.KindBool:
		var ok bool
		if v, ok = parseBool(raw); !ok {
			return "", fmt.Errorf("%s is on/off: use true or false", name)
		}
	case p.Min != nil:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || f != f {
			return "", fmt.Errorf("%s: %q is not a number", name, raw)
		}
		if f < *p.Min || f > *p.Max {
			return "", fmt.Errorf("%s: %s is outside the parameter's range %s..%s", name, raw, ftoa(*p.Min), ftoa(*p.Max))
		}
		v = ftoa(f)
	case p.Kind == schema.KindInt:
		i, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return "", fmt.Errorf("%s takes an integer (a mode or choice), not %q", name, raw)
		}
		v = strconv.FormatInt(i, 10)
		var enum []string
		if opt.Schema != nil {
			if el := opt.Schema.Elements[p.node.Parent.Name]; el != nil {
				if ch := el.Children[p.node.Name]; ch != nil {
					enum = ch.Enum
				}
			}
		}
		switch {
		case contains(enum, v):
		case len(enum) > 0 && !opt.Unverified:
			return "", fmt.Errorf("%s: %s was never seen in your sets (values seen: %s); --unverified to try it", name, v, strings.Join(enum, ", "))
		case len(enum) == 0 && !opt.Unverified:
			return "", fmt.Errorf("%s is a choice without a known range: pass --schema with a schema inferred from your sets, or --unverified", name)
		}
	default:
		if !opt.Unverified {
			return "", fmt.Errorf("%s has no range in the set: --unverified to set it anyway", name)
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return "", fmt.Errorf("%s: %q is not a number", name, raw)
		}
		v = ftoa(f)
	}
	return v, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ---- adding and removing devices ----

func checkVersion(s *als.LiveSet, t templates.Template) error {
	if t.Live != s.Version.MinorVersion {
		return fmt.Errorf("template %q comes from Live %s, the set is Live %s: import it again from a set of this version", t.Name, t.Live, s.Version.MinorVersion)
	}
	return nil
}

var catRank = map[string]int{templates.MidiEffect: 0, templates.Instrument: 1, templates.AudioEffect: 2}

// AddDeviceOptions controls AddDevice.
type AddDeviceOptions struct {
	// At is the 0-based position in the chain; -1 picks the place the
	// device's category calls for.
	At int
	// Category overrides the template's category.
	Category string
	// Unverified allows plug-in devices: Live crashed restoring a plug-in
	// device built offline (a Serum copied between tracks), so adding one
	// is unconfirmed.
	Unverified bool
}

// AddDevice clones a device template onto a track's chain, with fresh
// pointee ids, the chain's next list id and the UI selection indexes reset.
// Side-chain inputs that pointed at tracks of the source set are cleared.
func AddDevice(trackSel string, t templates.Template, opt AddDeviceOptions) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if t.Kind != templates.KindDevice {
			return r, fmt.Errorf("template %q is a %s template", t.Name, t.Kind)
		}
		if err := checkVersion(s, t); err != nil {
			return r, err
		}
		c, err := findChain(s, trackSel)
		if err != nil {
			return r, err
		}
		devs, err := c.devicesNode()
		if err != nil {
			return r, err
		}
		cat := t.Category
		if opt.Category != "" {
			cat = opt.Category
		}
		rank, ok := catRank[cat]
		if !ok {
			return r, fmt.Errorf("template %q: unknown device category %q; pass --category midi_effect, instrument or audio_effect", t.Name, cat)
		}
		if cat != templates.AudioEffect && c.Kind != "MidiTrack" {
			return r, fmt.Errorf("a %s goes on a MIDI track, %q is a %s", strings.ReplaceAll(cat, "_", " "), c.Name, c.Kind)
		}
		if t.Tag == "PluginDevice" && !opt.Unverified {
			return r, fmt.Errorf("adding a plug-in device offline is unverified (Live crashed restoring one built this way): pass --unverified and open the set in Live to check, or load the plug-in in Live")
		}
		cats := templates.ChainCategories(c.Kind, devs.Children)
		for i, k := range cats {
			if cat == templates.Instrument && k == templates.Instrument {
				return r, fmt.Errorf("track %q already has an instrument (%s): remove it first", c.Name, templates.DeviceName(devs.Children[i]))
			}
		}
		at := opt.At
		if at < 0 {
			at = 0
			for i, k := range cats {
				if catRank[k] <= rank {
					at = i + 1
				}
			}
		}
		if at > len(cats) {
			return r, fmt.Errorf("position %d out of range (the chain has %d devices)", at, len(cats))
		}
		order := append(append(append([]string{}, cats[:at]...), cat), cats[at:]...)
		for i := 1; i < len(order); i++ {
			if catRank[order[i]] < catRank[order[i-1]] {
				return r, fmt.Errorf("position %d puts a %s after a %s: MIDI effects, then the instrument, then audio effects", at, order[i], order[i-1])
			}
		}
		dev, err := clone(s, t.Node)
		if err != nil {
			return r, err
		}
		dev.SetAttr("Id", itoa(ids.NextListID(devs)))
		dev.Walk(func(n *xmltree.Node) bool {
			if n.Name == "LastSelectedTimeableIndex" || n.Name == "LastSelectedClipEnvelopeIndex" {
				n.SetValue("0")
			}
			return true
		})
		clearTrackRefs(&r, dev, "device "+t.Name)
		insertAt(devs, dev, at)
		reflowBuffers(dev)
		r.changef("device %q (%s) added to track %q at position %d", t.Name, t.Tag, c.Name, at)
		missingSamples(&r, dev)
		if t.Tag == "PluginDevice" {
			r.warnf("plug-in devices added offline are unverified: open the set in Live and check it loads")
		}
		return r, nil
	}
}

// clearTrackRefs resets routings inside n that point at tracks (side-chain
// inputs): track ids differ between sets.
func clearTrackRefs(r *Result, n *xmltree.Node, what string) {
	n.Walk(func(x *xmltree.Node) bool {
		if x.Name != "Target" || !strings.Contains(x.Value(), "/Track.") || x.Parent == nil {
			return true
		}
		p := x.Parent
		old := x.Value()
		switch {
		case strings.HasPrefix(old, "AudioIn/"):
			x.SetValue("AudioIn/None")
			if u := p.Child("UpperDisplayString"); u != nil {
				u.SetValue("No Output")
			}
		case strings.HasPrefix(old, "MidiIn/"):
			x.SetValue("MidiIn/None")
			if u := p.Child("UpperDisplayString"); u != nil {
				u.SetValue("No Output")
			}
		default:
			return true
		}
		if l := p.Child("LowerDisplayString"); l != nil {
			l.SetValue("")
		}
		r.warnf("%s: input %s pointed at a track of the source set; cleared", what, old)
		return true
	})
}

// missingSamples warns about sample files the added subtree refers to that
// are not on this disk.
func missingSamples(r *Result, n *xmltree.Node) {
	var missing []string
	n.Walk(func(x *xmltree.Node) bool {
		if x.Name == "FileRef" {
			if p := x.Find("Path").Value(); p != "" && (strings.HasSuffix(strings.ToLower(p), ".wav") || strings.HasSuffix(strings.ToLower(p), ".aif") || strings.HasSuffix(strings.ToLower(p), ".aiff") || strings.HasSuffix(strings.ToLower(p), ".mp3") || strings.HasSuffix(strings.ToLower(p), ".flac")) {
				if _, err := os.Stat(p); err != nil {
					missing = append(missing, p)
				}
			}
		}
		return true
	})
	if len(missing) > 0 {
		r.warnf("%d sample files it uses are not on this disk (first: %s)", len(missing), missing[0])
	}
}

func depth(n *xmltree.Node) int {
	d := 0
	for p := n.Parent; p != nil; p = p.Parent {
		d++
	}
	return d
}

// reflowBuffers rewrites hex Buffer texts in Live's layout for their new
// depth: 80 upper-case hex digits per line, each line indented one tab
// deeper than the element.
func reflowBuffers(n *xmltree.Node) {
	n.Walk(func(x *xmltree.Node) bool {
		if x.Name == "Buffer" && x.HasText {
			h := strings.Join(strings.Fields(x.Text), "")
			if _, err := decodeHex(h); err == nil && h != "" {
				x.Text = hexText(h, depth(x))
			}
		}
		return true
	})
}

func hexText(h string, d int) string {
	ind := "\n" + strings.Repeat("\t", d+1)
	var b strings.Builder
	for i := 0; i < len(h); i += 80 {
		b.WriteString(ind)
		b.WriteString(h[i:min(i+80, len(h))])
	}
	b.WriteString("\n" + strings.Repeat("\t", d))
	return b.String()
}

// RemoveDevice deletes a device from a track's chain. Automation that targets
// its parameters (track or clip envelopes) makes it refuse, unless
// deleteAutomation, which removes those envelopes too.
func RemoveDevice(trackSel, devSel string, deleteAutomation bool) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		c, err := findChain(s, trackSel)
		if err != nil {
			return r, err
		}
		dev, i, err := findDevice(c, devSel)
		if err != nil {
			return r, err
		}
		inside := map[string]bool{}
		dev.Walk(func(n *xmltree.Node) bool {
			if ids.IsPointeeTag(n.Name) {
				if v, ok := n.Attr("Id"); ok {
					inside[v] = true
				}
			}
			return true
		})
		var envs []*xmltree.Node
		var other []string
		within := func(n *xmltree.Node) bool {
			for p := n; p != nil; p = p.Parent {
				if p == dev {
					return true
				}
			}
			return false
		}
		for _, ref := range ids.Build(s.Doc.Root).Refs {
			if !inside[ref.Value()] || within(ref) {
				continue
			}
			if et := ref.Parent; et != nil && et.Name == "EnvelopeTarget" && et.Parent != nil &&
				(et.Parent.Name == "AutomationEnvelope" || et.Parent.Name == "ClipEnvelope") {
				envs = append(envs, et.Parent)
				continue
			}
			other = append(other, ref.Path())
		}
		name := templates.DeviceName(dev)
		if len(other) > 0 {
			return r, fmt.Errorf("device %q is referenced from %s", name, strings.Join(other, ", "))
		}
		if len(envs) > 0 && !deleteAutomation {
			return r, fmt.Errorf("device %q has %d automation envelopes on its parameters: pass --delete-automation to remove them with it", name, len(envs))
		}
		for _, e := range envs {
			e.Parent.RemoveChild(e)
		}
		dev.Parent.RemoveChild(dev)
		r.changef("device %d %q (%s) removed from track %q", i, name, dev.Name, c.Name)
		if len(envs) > 0 {
			r.warnf("removed %d automation envelopes with it", len(envs))
		}
		return r, nil
	}
}

// ---- tracks from templates ----

// AddTrackOptions controls AddTrack.
type AddTrackOptions struct {
	// At is the 0-based position among LiveSet/Tracks; -1 is after the last
	// track that is not a return.
	At   int
	Name string
}

// AddTrack clones a track template into the set, ungrouped, and fits it to
// this set: a new track id, output to the main bus unless it was sends-only,
// inputs and side-chains that named tracks of the source set cleared, one
// send per return track of this set and one clip slot per scene.
func AddTrack(t templates.Template, opt AddTrackOptions) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		if t.Kind != templates.KindTrack {
			return r, fmt.Errorf("template %q is a %s template", t.Name, t.Kind)
		}
		if err := checkVersion(s, t); err != nil {
			return r, err
		}
		tracks := s.Tracks()
		firstReturn := len(tracks)
		for i, tr := range tracks {
			if tr.Kind() == "ReturnTrack" {
				firstReturn = i
				break
			}
		}
		at := opt.At
		if at < 0 {
			at = firstReturn
		}
		if at > firstReturn {
			return r, fmt.Errorf("position %d is among the return tracks (they start at %d)", at, firstReturn)
		}
		if at < len(tracks) && tracks[at].GroupID() >= 0 {
			return r, fmt.Errorf("position %d is inside group %d: add the track elsewhere and use alsctl track group", at, tracks[at].GroupID())
		}
		var nodes []*xmltree.Node
		for _, o := range tracks {
			nodes = append(nodes, o.Node)
		}
		n, err := clone(s, t.Node)
		if err != nil {
			return r, err
		}
		id := maxID(nodes) + 1
		n.SetAttr("Id", itoa(id))
		name := t.Name
		if opt.Name != "" {
			name = opt.Name
			for _, p := range []string{"Name/UserName", "Name/EffectiveName"} {
				if err := setValue(n, p, name); err != nil {
					return r, err
				}
			}
		}
		if err := setValue(n, "TrackGroupId", "-1"); err != nil {
			return r, err
		}
		if ro := n.Find("DeviceChain/AudioOutputRouting"); ro != nil {
			if tg := ro.Child("Target").Value(); tg != "AudioOut/Main" && tg != "AudioOut/None" {
				setValue(ro, "Target", "AudioOut/Main")
				setValue(ro, "UpperDisplayString", mainDisplay(s))
				setValue(ro, "LowerDisplayString", "")
				r.warnf("output %s did not exist in this set: routed to the main bus", tg)
			}
		}
		if ro := n.Find("DeviceChain/MidiOutputRouting"); ro != nil && strings.Contains(ro.Child("Target").Value(), "/Track.") {
			r.warnf("MIDI output %s pointed at a track of the source set: set to none", ro.Child("Target").Value())
			setValue(ro, "Target", "MidiOut/None")
			setValue(ro, "UpperDisplayString", "None")
			setValue(ro, "LowerDisplayString", "")
		}
		if ri := n.Find("DeviceChain/AudioInputRouting"); ri != nil && strings.Contains(ri.Child("Target").Value(), "/Track.") {
			r.warnf("audio input %s pointed at a track of the source set: set to no input", ri.Child("Target").Value())
			setValue(ri, "Target", "AudioIn/None")
			setValue(ri, "UpperDisplayString", "No Input")
			setValue(ri, "LowerDisplayString", "")
		}
		if ri := n.Find("DeviceChain/MidiInputRouting"); ri != nil && strings.Contains(ri.Child("Target").Value(), "/Track.") {
			r.warnf("MIDI input %s pointed at a track of the source set: set to no input", ri.Child("Target").Value())
			setValue(ri, "Target", "MidiIn/None")
			setValue(ri, "UpperDisplayString", "No Input")
			setValue(ri, "LowerDisplayString", "")
		}
		if devs := n.Find("DeviceChain/DeviceChain/Devices"); devs != nil {
			clearTrackRefs(&r, devs, "track "+name)
		}
		if err := fitSends(s, &r, n); err != nil {
			return r, err
		}
		if err := fitSlots(s, &r, n); err != nil {
			return r, err
		}
		if v := n.Find("SavedPlayingSlot"); v != nil {
			v.SetValue("-1")
		}
		insertAt(tracks[0].Node.Parent, n, at)
		reflowBuffers(n)
		r.changef("%s %q added from template %q (id %d) at index %d", n.Name, name, t.Name, id, at)
		missingSamples(&r, n)
		return r, nil
	}
}

// fitSends keeps one TrackSendHolder per return track of s: extra sends are
// dropped (with automation on them), missing ones cloned from an existing
// send and set to -inf.
func fitSends(s *als.LiveSet, r *Result, n *xmltree.Node) error {
	sends := n.Find("DeviceChain/Mixer/Sends")
	if sends == nil {
		return fmt.Errorf("the template has no Mixer/Sends")
	}
	want := len(returns(s))
	holders := sends.ChildrenNamed("TrackSendHolder")
	for len(holders) > want {
		h := holders[len(holders)-1]
		dropEnvelopes(n, h)
		sends.RemoveChild(h)
		holders = holders[:len(holders)-1]
		r.warnf("dropped a send: this set has %d return tracks", want)
	}
	if len(holders) < want {
		src := (*xmltree.Node)(nil)
		if len(holders) > 0 {
			src = holders[0]
		} else {
			for _, t := range s.Tracks() {
				if h := t.Sends(); len(h) > 0 {
					src = h[0]
					break
				}
			}
		}
		if src == nil {
			return fmt.Errorf("no send to copy: no track of this set has one")
		}
		for len(holders) < want {
			h, err := clone(s, src)
			if err != nil {
				return err
			}
			if p := h.Child("Send"); p != nil {
				if lo, _, ok := paramRange(p); ok {
					setValue(p, "Manual", ftoa(lo))
				}
			}
			sends.AppendChild(h)
			holders = append(holders, h)
		}
		r.warnf("added sends at -inf for the return tracks the template's set did not have")
	}
	renumber(holders)
	return nil
}

// dropEnvelopes removes the track's envelopes that target pointees in sub.
func dropEnvelopes(track, sub *xmltree.Node) {
	in := map[string]bool{}
	sub.Walk(func(x *xmltree.Node) bool {
		if ids.IsPointeeTag(x.Name) {
			if v, ok := x.Attr("Id"); ok {
				in[v] = true
			}
		}
		return true
	})
	for _, env := range track.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope") {
		if in[env.Find("EnvelopeTarget/PointeeId").Value()] {
			env.Parent.RemoveChild(env)
		}
	}
}

// fitSlots gives the track one clip slot per scene of s, in its session
// slots and its freeze sequencer's.
func fitSlots(s *als.LiveSet, r *Result, n *xmltree.Node) error {
	lists := sceneLists(n)
	if len(lists) == 0 {
		return fmt.Errorf("the template has no clip slot list")
	}
	want := len(s.Scenes())
	for _, list := range lists {
		slots := list.Children
		if len(slots) == 0 {
			return fmt.Errorf("the template has no %s slots to copy", list.Parent.Name)
		}
		dropped := 0
		for len(list.Children) > want {
			sl := list.Children[len(list.Children)-1]
			if slotHasClip(sl) {
				dropped++
			}
			list.RemoveChild(sl)
		}
		if dropped > 0 {
			r.warnf("dropped %d session clips in slots past this set's %d scenes", dropped, want)
		}
		for len(list.Children) < want {
			ns, err := emptySlot(s, list.Children)
			if err != nil {
				return err
			}
			list.AppendChild(ns)
		}
		renumber(list.Children)
	}
	return nil
}
