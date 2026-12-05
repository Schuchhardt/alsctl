// Package templates keeps track and device subtrees taken from the user's own
// Live sets and .adv presets, exactly as Live saved them, so that alsctl adds
// tracks and devices by cloning them instead of writing device XML.
//
// Templates live in a local folder ($ALSCTL_TEMPLATES, else
// $XDG_CONFIG_HOME/alsctl/templates, else ~/.config/alsctl/templates) and are
// never distributed: they can hold presets and sample paths.
//
// A template file is XML: an <AlsctlTemplate> element whose attributes record
// the provenance (source file and its SHA-256, Live version, path inside the
// source) and whose only child is the subtree, with pointee ids renumbered
// from 1 and its list Id set to 0. Nothing else is changed.
package templates

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Schuchhardt/alsctl/internal/container"
	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// Kinds and device categories.
const (
	KindTrack  = "track"
	KindDevice = "device"

	MidiEffect  = "midi_effect"
	Instrument  = "instrument"
	AudioEffect = "audio_effect"
	Unknown     = "unknown"
)

// Template is one stored subtree.
type Template struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Tag      string `json:"tag"`
	Category string `json:"category,omitempty"`
	// Live is the MinorVersion of the source (e.g. 12.0_12049); templates
	// are only added to sets of the same version.
	Live         string `json:"live"`
	Creator      string `json:"creator,omitempty"`
	Source       string `json:"source"`
	SourceSHA256 string `json:"source_sha256"`
	SourcePath   string `json:"source_path"`
	Imported     string `json:"imported"`
	File         string `json:"file,omitempty"`

	Node *xmltree.Node `json:"-"`
}

// Dir is the template folder.
func Dir() string {
	if d := os.Getenv("ALSCTL_TEMPLATES"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "alsctl", "templates")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".alsctl", "templates")
	}
	return filepath.Join(home, ".config", "alsctl", "templates")
}

// instruments are the device tags seen as the first non-MIDI device of MIDI
// tracks in the sets alsctl learned from, plus Live 12 instruments known by
// name. PluginDevice is decided by the plug-in's own category.
var instruments = map[string]bool{
	"OriginalSimpler": true, "MultiSampler": true, "UltraAnalog": true, "Collision": true,
	"StringStudio": true, "Operator": true, "InstrumentVector": true, "Drift": true,
	"LoungeLizard": true, "InstrumentImpulse": true, "InstrumentMeld": true,
	"DrumGroupDevice": true, "InstrumentGroupDevice": true,
}

// Category tells where a device belongs in a chain from its tag and content:
// MIDI effects (tags starting with "Midi"), instruments, audio effects. ok is
// false when the tag alone does not tell.
func Category(dev *xmltree.Node) (string, bool) {
	switch {
	case strings.HasPrefix(dev.Name, "Midi"):
		return MidiEffect, true
	case instruments[dev.Name]:
		return Instrument, true
	case dev.Name == "AudioEffectGroupDevice":
		return AudioEffect, true
	case dev.Name == "PluginDevice":
		// VstPluginInfo/Category is the VST2 plug-in category: 1 effect,
		// 2 synth (Serum, Sylenth1 in the corpus are 2).
		switch dev.Find("PluginDesc/VstPluginInfo/Category").Value() {
		case "1":
			return AudioEffect, true
		case "2":
			return Instrument, true
		}
	}
	return Unknown, false
}

// ChainCategories classifies every device of a track's chain. On non-MIDI
// tracks everything is an audio effect. On MIDI tracks the first device that
// is not a MIDI effect is the instrument (true of every MIDI track seen) and
// the ones after it are audio effects.
func ChainCategories(trackKind string, devs []*xmltree.Node) []string {
	out := make([]string, len(devs))
	seenInstrument := false
	for i, d := range devs {
		c, ok := Category(d)
		switch {
		case trackKind != "MidiTrack":
			c = AudioEffect
		case c == MidiEffect:
		case !seenInstrument && (c == Instrument || !ok):
			c, seenInstrument = Instrument, true
		case seenInstrument:
			c = AudioEffect
		}
		out[i] = c
	}
	return out
}

// DeviceName is how alsctl names a device: its UserName, else the plug-in
// name, else its tag.
func DeviceName(dev *xmltree.Node) string {
	if v := dev.Find("UserName").Value(); v != "" {
		return v
	}
	if v := dev.Find("PluginDesc/VstPluginInfo/PlugName").Value(); v != "" {
		return v
	}
	return dev.Name
}

// normalize clones n with pointee ids from 1 and list Id 0.
func normalize(n *xmltree.Node) (*xmltree.Node, error) {
	a := ids.NewAllocator(&ids.Index{})
	c, _, err := ids.CloneSubtree(n, a, ids.CloneOptions{})
	if err != nil {
		return nil, err
	}
	if _, ok := c.Attr("Id"); ok {
		c.SetAttr("Id", "0")
	}
	c.Parent = nil
	c.ResetLayout()
	return c, nil
}

// ExtractOptions selects what Extract takes from a set.
type ExtractOptions struct {
	// Tracks selects tracks by exact name or 0-based index; empty with All
	// false takes nothing from a set.
	Tracks []string
	All    bool
	// NoTracks skips track templates, NoDevices device templates.
	NoTracks, NoDevices bool
}

// Extract reads templates from a .als set or an .adv device preset.
func Extract(path string, opt ExtractOptions) ([]Template, []string, error) {
	if strings.EqualFold(filepath.Ext(path), ".adg") {
		return nil, nil, errors.New(".adg rack presets are not supported yet: their layout has not been seen in a set Live wrote; import the rack from a set that uses it")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(raw)
	xml, _, err := container.Read(path)
	if err != nil {
		return nil, nil, err
	}
	doc, err := xmltree.Parse(xml)
	if err != nil {
		return nil, nil, err
	}
	if doc.Root.Name != "Ableton" {
		return nil, nil, fmt.Errorf("%s: not a Live document", path)
	}
	abs, _ := filepath.Abs(path)
	base := Template{Source: abs, SourceSHA256: hex.EncodeToString(sum[:]), Imported: time.Now().UTC().Format(time.RFC3339)}
	base.Live, _ = doc.Root.Attr("MinorVersion")
	base.Creator, _ = doc.Root.Attr("Creator")
	var out []Template
	var warns []string
	add := func(n *xmltree.Node, kind, name, cat string) {
		c, err := normalize(n)
		if err != nil {
			warns = append(warns, fmt.Sprintf("%s skipped: %v", n.Path(), err))
			return
		}
		t := base
		t.Name, t.Kind, t.Tag, t.Category, t.SourcePath, t.Node = name, kind, n.Name, cat, n.Path(), c
		out = append(out, t)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".adv":
		if len(doc.Root.Children) != 1 {
			return nil, nil, fmt.Errorf("%s: expected one device in the preset, found %d elements", path, len(doc.Root.Children))
		}
		dev := doc.Root.Children[0]
		cat, ok := Category(dev)
		if !ok {
			// The User Library sorts presets by category.
			switch p := filepath.ToSlash(abs); {
			case strings.Contains(p, "/Audio Effects/"):
				cat = AudioEffect
			case strings.Contains(p, "/Instruments/"):
				cat = Instrument
			case strings.Contains(p, "/MIDI Effects/"):
				cat = MidiEffect
			}
		}
		add(dev, KindDevice, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), cat)
	default:
		ls := doc.Root.Child("LiveSet")
		if ls == nil {
			return nil, nil, fmt.Errorf("%s: no LiveSet", path)
		}
		tracks := ls.Child("Tracks")
		if tracks == nil {
			return nil, nil, fmt.Errorf("%s: no tracks", path)
		}
		if !opt.All && len(opt.Tracks) == 0 {
			return nil, nil, errors.New("say which tracks to import from a set (--track NAME, repeatable) or --all")
		}
		want := map[string]bool{}
		for _, s := range opt.Tracks {
			want[s] = true
		}
		matched := map[string]bool{}
		for i, tr := range tracks.Children {
			name := tr.Find("Name/EffectiveName").Value()
			idx := fmt.Sprint(i)
			if !opt.All && !want[name] && !want[idx] {
				continue
			}
			matched[name], matched[idx] = true, true
			if !opt.NoTracks && (tr.Name == "AudioTrack" || tr.Name == "MidiTrack") {
				add(tr, KindTrack, name, "")
			}
			if opt.NoDevices {
				continue
			}
			devs := tr.Find("DeviceChain/DeviceChain/Devices")
			if devs == nil {
				continue
			}
			cats := ChainCategories(tr.Name, devs.Children)
			for j, d := range devs.Children {
				add(d, KindDevice, name+" - "+DeviceName(d), cats[j])
			}
		}
		for _, s := range opt.Tracks {
			if !matched[s] {
				return nil, nil, fmt.Errorf("no track named %q (or with that index) in %s", s, path)
			}
		}
	}
	return out, warns, nil
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9 ._()\[\]-]+`)

func fileName(name string) string {
	s := strings.TrimSpace(unsafe.ReplaceAllString(name, "_"))
	if s == "" {
		s = "template"
	}
	return s + ".xml"
}

// Save stores t in dir. An existing template with the same name is an error
// unless overwrite.
func Save(dir string, t Template, overwrite bool) (string, error) {
	if t.Node == nil {
		return "", errors.New("template has no content")
	}
	sub := filepath.Join(dir, t.Kind+"s")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(sub, fileName(t.Name))
	if _, err := os.Stat(path); err == nil && !overwrite {
		return "", fmt.Errorf("template %q already exists (%s): pass --overwrite or --name", t.Name, path)
	}
	root := &xmltree.Node{Name: "AlsctlTemplate"}
	for _, a := range [][2]string{
		{"Format", "1"}, {"Name", t.Name}, {"Kind", t.Kind}, {"Tag", t.Tag}, {"Category", t.Category},
		{"Live", t.Live}, {"Creator", t.Creator}, {"Source", t.Source}, {"SourceSHA256", t.SourceSHA256},
		{"SourcePath", t.SourcePath}, {"Imported", t.Imported},
	} {
		root.SetAttr(a[0], a[1])
	}
	node := t.Node.Clone()
	node.ResetLayout()
	root.AppendChild(node)
	doc := &xmltree.Document{Prolog: []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"), Root: root, Epilog: []byte("\n"), Newline: "\n"}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, doc.Bytes(), 0o644); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// Read loads one template file.
func Read(path string) (Template, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Template{}, err
	}
	doc, err := xmltree.Parse(b)
	if err != nil {
		return Template{}, fmt.Errorf("%s: %w", path, err)
	}
	r := doc.Root
	if r.Name != "AlsctlTemplate" || len(r.Children) != 1 {
		return Template{}, fmt.Errorf("%s: not an alsctl template", path)
	}
	get := func(k string) string { v, _ := r.Attr(k); return v }
	t := Template{
		Name: get("Name"), Kind: get("Kind"), Tag: get("Tag"), Category: get("Category"), Live: get("Live"),
		Creator: get("Creator"), Source: get("Source"), SourceSHA256: get("SourceSHA256"),
		SourcePath: get("SourcePath"), Imported: get("Imported"), File: path, Node: r.Children[0],
	}
	t.Node.Parent = nil
	return t, nil
}

// List reads every template in dir, sorted by kind and name.
func List(dir string) ([]Template, error) {
	var out []Template
	for _, k := range []string{KindDevice, KindTrack} {
		files, _ := filepath.Glob(filepath.Join(dir, k+"s", "*.xml"))
		for _, f := range files {
			t, err := Read(f)
			if err != nil {
				return nil, err
			}
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Find returns the template named name (exact, or a file path).
func Find(dir, name string) (Template, error) {
	if strings.HasSuffix(name, ".xml") {
		if _, err := os.Stat(name); err == nil {
			return Read(name)
		}
	}
	all, err := List(dir)
	if err != nil {
		return Template{}, err
	}
	var hits []Template
	for _, t := range all {
		if t.Name == name {
			hits = append(hits, t)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return Template{}, fmt.Errorf("no template named %q in %s (alsctl templates list)", name, dir)
	}
	return Template{}, fmt.Errorf("a track and a device template are both named %q: pass the file path", name)
}
