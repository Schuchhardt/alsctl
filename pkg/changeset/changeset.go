// Package changeset reads a list of edits from YAML or JSON and applies them
// to a Live set as one transaction.
//
//	version: 1
//	steps:
//	  - op: tempo
//	    bpm: 128
//	  - op: mixer
//	    track: Bass
//	    volume_db: -6
//	  - op: clip.add
//	    track: Bass
//	    start: 64
//	    notes_file: riff.mid
//
// Every step names an op and that op's fields; an unknown op or field is an
// error. Files a step reads are resolved against the changeset's folder, and
// their SHA-256 is recorded so a plan can tell they changed.
package changeset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
	"github.com/Schuchhardt/alsctl/pkg/schema"
	"github.com/Schuchhardt/alsctl/pkg/templates"
)

// File is a changeset as written.
type File struct {
	Version int `json:"version,omitempty"`
	// Templates is the template folder (default: alsctl's).
	Templates string `json:"templates,omitempty"`
	// Schema is a schema inferred from your sets, for choice parameters.
	Schema string            `json:"schema,omitempty"`
	Steps  []json.RawMessage `json:"steps"`
}

// Step is one parsed edit.
type Step struct {
	Index int    `json:"index"`
	Op    string `json:"op"`
	// What describes the step's target, e.g. `track "Bass"`.
	What string `json:"what,omitempty"`
	op   ops.Op
}

// Changeset is a parsed changeset, ready to run.
type Changeset struct {
	Path  string
	Steps []Step
	// Files maps every file the steps read (absolute path) to its SHA-256.
	Files map[string]string
	// Warnings come from reading files (a .mid without note-offs, say).
	Warnings []string
}

// Load reads a changeset file (.yaml, .yml or .json).
func Load(path string) (*Changeset, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(path)
	cs, err := Parse(b, filepath.Dir(abs))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cs.Path = abs
	return cs, nil
}

// ToJSON converts YAML (or JSON, which is YAML) to JSON.
func ToJSON(b []byte) ([]byte, error) {
	t := bytes.TrimSpace(b)
	if bytes.HasPrefix(t, []byte("{")) || bytes.HasPrefix(t, []byte("[")) {
		return t, nil
	}
	var v any
	if err := yaml.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	v, err := jsonable(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func jsonable(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			j, err := jsonable(e)
			if err != nil {
				return nil, err
			}
			x[k] = j
		}
		return x, nil
	case map[any]any:
		m := map[string]any{}
		for k, e := range x {
			j, err := jsonable(e)
			if err != nil {
				return nil, err
			}
			m[fmt.Sprint(k)] = j
		}
		return m, nil
	case []any:
		for i, e := range x {
			j, err := jsonable(e)
			if err != nil {
				return nil, err
			}
			x[i] = j
		}
		return x, nil
	}
	return v, nil
}

// Parse reads a changeset from YAML or JSON; dir resolves relative paths.
func Parse(b []byte, dir string) (*Changeset, error) {
	j, err := ToJSON(b)
	if err != nil {
		return nil, err
	}
	var f File
	if err := ops.StrictJSON(j, &f); err != nil {
		return nil, err
	}
	if f.Version > 1 {
		return nil, fmt.Errorf("changeset version %d is newer than this alsctl knows (1)", f.Version)
	}
	if len(f.Steps) == 0 {
		return nil, errors.New("the changeset has no steps")
	}
	c := &ctx{dir: dir, files: map[string]string{}}
	if f.Templates != "" {
		c.templates = c.resolve(f.Templates)
	}
	if f.Schema != "" {
		p := c.resolve(f.Schema)
		sch, err := schema.Load(p)
		if err != nil {
			return nil, err
		}
		c.schema = sch
		if err := c.hash(p); err != nil {
			return nil, err
		}
	}
	cs := &Changeset{Files: c.files}
	for i, raw := range f.Steps {
		var head struct {
			Op string `json:"op"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		b := builders[head.Op]
		if b == nil {
			return nil, fmt.Errorf("step %d: unknown op %q (known: %s)", i+1, head.Op, strings.Join(Ops(), ", "))
		}
		op, what, err := b(raw, c)
		if err != nil {
			return nil, fmt.Errorf("step %d (%s): %w", i+1, head.Op, err)
		}
		cs.Steps = append(cs.Steps, Step{Index: i + 1, Op: head.Op, What: what, op: op})
	}
	cs.Warnings = c.warnings
	return cs, nil
}

// Ops lists the op names a changeset may use.
func Ops() []string {
	out := make([]string, 0, len(builders))
	for k := range builders {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type ctx struct {
	dir, templates string
	schema         *schema.Schema
	files          map[string]string
	warnings       []string
}

func (c *ctx) resolve(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.dir, p)
	}
	return filepath.Clean(p)
}

func (c *ctx) hash(abs string) error {
	b, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	c.files[abs] = hex.EncodeToString(sum[:])
	return nil
}

// read reads a file a step names and records its hash.
func (c *ctx) read(p string) ([]byte, string, error) {
	abs := c.resolve(p)
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, abs, err
	}
	sum := sha256.Sum256(b)
	c.files[abs] = hex.EncodeToString(sum[:])
	return b, abs, nil
}

func (c *ctx) template(name string) (templates.Template, error) {
	dir := c.templates
	if dir == "" {
		dir = templates.Dir()
	}
	if strings.HasSuffix(name, ".xml") {
		name = c.resolve(name)
	}
	t, err := templates.Find(dir, name)
	if err != nil {
		return t, err
	}
	if t.File != "" {
		if err := c.hash(t.File); err != nil {
			return t, err
		}
	}
	return t, nil
}

func (c *ctx) notes(inline []ops.Note, file string, midiTrack *int, channel int) ([]ops.Note, float64, error) {
	if file == "" {
		if inline == nil {
			inline = []ops.Note{}
		}
		return inline, 0, nil
	}
	if inline != nil {
		return nil, 0, errors.New("give notes or notes_file, not both")
	}
	b, abs, err := c.read(file)
	if err != nil {
		return nil, 0, err
	}
	m := ops.MIDIOptions{Track: -1, Channel: channel}
	if midiTrack != nil {
		m.Track = *midiTrack
	}
	ns, length, warns, err := ops.LoadNotes(b, abs, m)
	for _, w := range warns {
		c.warnings = append(c.warnings, file+": "+w)
	}
	return ns, length, err
}

// value turns a JSON scalar into the string ops parse (numbers as written).
func value(v json.RawMessage) (string, error) {
	t := strings.TrimSpace(string(v))
	if t == "" || t == "null" {
		return "", errors.New("missing value")
	}
	if strings.HasPrefix(t, `"`) {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return "", err
		}
		return s, nil
	}
	if t == "true" || t == "false" {
		return t, nil
	}
	if _, err := strconv.ParseFloat(t, 64); err != nil {
		return "", fmt.Errorf("value %s is not a number, string or boolean", t)
	}
	return t, nil
}

func need(fields map[string]string) error {
	var miss []string
	for k, v := range fields {
		if v == "" {
			miss = append(miss, k)
		}
	}
	sort.Strings(miss)
	if len(miss) > 0 {
		return fmt.Errorf("missing %s", strings.Join(miss, ", "))
	}
	return nil
}

// decode reads a step's fields (without "op" and the keys in drop) into T,
// refusing unknown fields.
func decode[T any](raw json.RawMessage, drop ...string) (T, error) {
	var v T
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return v, err
	}
	delete(m, "op")
	for _, k := range drop {
		delete(m, k)
	}
	b, err := json.Marshal(m)
	if err != nil {
		return v, err
	}
	err = ops.StrictJSON(b, &v)
	return v, err
}

type builder func(raw json.RawMessage, c *ctx) (ops.Op, string, error)

func intOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

var builders = map[string]builder{
	"tempo": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			BPM *float64 `json:"bpm"`
		}](raw)
		if err == nil && v.BPM == nil {
			err = errors.New("missing bpm")
		}
		if err != nil {
			return nil, "", err
		}
		return ops.SetTempo(*v.BPM), "song", nil
	},
	"timesig": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Numerator   int  `json:"numerator"`
			Denominator int  `json:"denominator"`
			Unverified  bool `json:"unverified"`
		}](raw)
		if err != nil {
			return nil, "", err
		}
		return ops.SetTimeSignature(v.Numerator, v.Denominator, v.Unverified), "song", nil
	},
	"locator.add": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Time *float64 `json:"time"`
			Name string   `json:"name"`
		}](raw)
		if err == nil && v.Time == nil {
			err = errors.New("missing time")
		}
		if err != nil {
			return nil, "", err
		}
		return ops.AddLocator(*v.Time, v.Name), fmt.Sprintf("locator %q", v.Name), nil
	},
	"locator.rename": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Locator string `json:"locator"`
			Name    string `json:"name"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"locator": v.Locator, "name": v.Name})
		}
		if err != nil {
			return nil, "", err
		}
		return ops.RenameLocator(v.Locator, v.Name), fmt.Sprintf("locator %q", v.Locator), nil
	},
	"locator.move": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Locator string   `json:"locator"`
			Time    *float64 `json:"time"`
		}](raw)
		if err == nil && v.Time == nil {
			err = errors.New("missing time")
		}
		if err == nil {
			err = need(map[string]string{"locator": v.Locator})
		}
		if err != nil {
			return nil, "", err
		}
		return ops.MoveLocator(v.Locator, *v.Time), fmt.Sprintf("locator %q", v.Locator), nil
	},
	"locator.rm": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Locator string `json:"locator"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"locator": v.Locator})
		}
		if err != nil {
			return nil, "", err
		}
		return ops.RemoveLocator(v.Locator), fmt.Sprintf("locator %q", v.Locator), nil
	},
	"scene.add": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Name string `json:"name"`
			At   *int   `json:"at"`
		}](raw)
		if err != nil {
			return nil, "", err
		}
		return ops.AddScene(intOr(v.At, -1), v.Name), fmt.Sprintf("scene %q", v.Name), nil
	},
	"scene.rm": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Scene string `json:"scene"`
			Force bool   `json:"force"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"scene": v.Scene})
		}
		if err != nil {
			return nil, "", err
		}
		return ops.RemoveScene(v.Scene, v.Force), fmt.Sprintf("scene %q", v.Scene), nil
	},
	"scene.set": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Scene    string   `json:"scene"`
			Name     *string  `json:"name"`
			Tempo    *float64 `json:"tempo"`
			TempoOff bool     `json:"tempo_off"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"scene": v.Scene})
		}
		if err != nil {
			return nil, "", err
		}
		ch := ops.SceneChange{Name: v.Name, Tempo: v.Tempo}
		if v.TempoOff {
			nan := math.NaN()
			ch.Tempo = &nan
		}
		return ops.SetScene(v.Scene, ch), fmt.Sprintf("scene %q", v.Scene), nil
	},
	"track.rename": trackOp(func(t string, v struct {
		Name string `json:"name"`
	}) (ops.Op, error) {
		return ops.RenameTrack(t, v.Name), nil
	}),
	"track.color": trackOp(func(t string, v struct {
		Color *int `json:"color"`
	}) (ops.Op, error) {
		if v.Color == nil {
			return nil, errors.New("missing color")
		}
		return ops.SetTrackColor(t, *v.Color), nil
	}),
	"track.rm": trackOp(func(t string, v struct{}) (ops.Op, error) { return ops.RemoveTrack(t), nil }),
	"track.dup": trackOp(func(t string, v struct {
		Name string `json:"name"`
	}) (ops.Op, error) {
		return ops.DuplicateTrack(t, v.Name), nil
	}),
	"track.group": trackOp(func(t string, v struct {
		Group string `json:"group"`
	}) (ops.Op, error) {
		if v.Group == "" {
			return nil, errors.New("missing group")
		}
		return ops.GroupTrack(t, v.Group), nil
	}),
	"track.ungroup": trackOp(func(t string, v struct{}) (ops.Op, error) { return ops.UngroupTrack(t), nil }),
	"track.add": func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Template string `json:"template"`
			Name     string `json:"name"`
			At       *int   `json:"at"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"template": v.Template})
		}
		if err != nil {
			return nil, "", err
		}
		t, err := c.template(v.Template)
		if err != nil {
			return nil, "", err
		}
		return ops.AddTrack(t, ops.AddTrackOptions{At: intOr(v.At, -1), Name: v.Name}), fmt.Sprintf("template %q", v.Template), nil
	},
	"mixer": trackOp(func(t string, v struct {
		VolumeDB *float64           `json:"volume_db"`
		Pan      *float64           `json:"pan"`
		Mute     *bool              `json:"mute"`
		SendsDB  map[string]float64 `json:"sends_db"`
	}) (ops.Op, error) {
		return ops.SetMixer(t, ops.MixerChange{VolumeDB: v.VolumeDB, Pan: v.Pan, Mute: v.Mute, SendsDB: v.SendsDB}), nil
	}),
	"routing": trackOp(func(t string, v struct {
		Output string `json:"output"`
		Input  string `json:"input"`
	}) (ops.Op, error) {
		var list []ops.Op
		if v.Output != "" {
			list = append(list, ops.SetOutput(t, v.Output))
		}
		if v.Input != "" {
			list = append(list, ops.SetAudioInput(t, v.Input))
		}
		if len(list) == 0 {
			return nil, errors.New("give output, input or both")
		}
		return seq(list...), nil
	}),
	"device.rm": trackOp(func(t string, v struct {
		Device           string `json:"device"`
		DeleteAutomation bool   `json:"delete_automation"`
	}) (ops.Op, error) {
		if v.Device == "" {
			return nil, errors.New("missing device")
		}
		return ops.RemoveDevice(t, v.Device, v.DeleteAutomation), nil
	}),
	"clip.rm": trackOp(func(t string, v struct {
		Clip string `json:"clip"`
	}) (ops.Op, error) {
		if v.Clip == "" {
			return nil, errors.New("missing clip")
		}
		return ops.RemoveClip(t, v.Clip), nil
	}),
	"automation.rm": trackOp(func(t string, v struct {
		Device string `json:"device"`
		Param  string `json:"param"`
	}) (ops.Op, error) {
		if v.Param == "" {
			return nil, errors.New("missing param")
		}
		return ops.RemoveEnvelope(t, v.Device, v.Param), nil
	}),
}

func init() {
	// ops that read files, templates or the schema need the context
	builders["device.add"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Track      string `json:"track"`
			Template   string `json:"template"`
			At         *int   `json:"at"`
			Category   string `json:"category"`
			Unverified bool   `json:"unverified"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"track": v.Track, "template": v.Template})
		}
		if err != nil {
			return nil, "", err
		}
		t, err := c.template(v.Template)
		if err != nil {
			return nil, "", err
		}
		return ops.AddDevice(v.Track, t, ops.AddDeviceOptions{At: intOr(v.At, -1), Category: v.Category, Unverified: v.Unverified}), fmt.Sprintf("track %q", v.Track), nil
	}
	builders["device.set"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Track      string                     `json:"track"`
			Device     string                     `json:"device"`
			Params     map[string]json.RawMessage `json:"params"`
			Unverified bool                       `json:"unverified"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"track": v.Track, "device": v.Device})
		}
		if err == nil && len(v.Params) == 0 {
			err = errors.New("missing params")
		}
		if err != nil {
			return nil, "", err
		}
		vals := map[string]string{}
		for k, r := range v.Params {
			s, err := value(r)
			if err != nil {
				return nil, "", fmt.Errorf("param %s: %w", k, err)
			}
			vals[k] = s
		}
		return ops.SetDeviceParams(v.Track, v.Device, vals, ops.ParamOptions{Schema: c.schema, Unverified: v.Unverified}), fmt.Sprintf("track %q", v.Track), nil
	}
	builders["device.preset"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Track  string `json:"track"`
			Device string `json:"device"`
			File   string `json:"file"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"track": v.Track, "device": v.Device, "file": v.File})
		}
		if err != nil {
			return nil, "", err
		}
		b, _, err := c.read(v.File)
		if err != nil {
			return nil, "", err
		}
		f, err := ops.ParseFXP(b)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", v.File, err)
		}
		return ops.SetVst2Preset(v.Track, v.Device, f), fmt.Sprintf("track %q", v.Track), nil
	}
	builders["clip.add"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			ops.Clip
			NotesFile string `json:"notes_file"`
			MidiTrack *int   `json:"midi_track"`
			Channel   int    `json:"channel"`
			Replace   bool   `json:"replace"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"track": v.Track})
		}
		if err != nil {
			return nil, "", err
		}
		notes, length, err := c.notes(v.Notes, v.NotesFile, v.MidiTrack, v.Channel)
		if err != nil {
			return nil, "", err
		}
		cl := v.Clip
		cl.Notes = notes
		if cl.Length == 0 && length > 0 && cl.Loop == nil {
			cl.Length = roundUpBar(length)
		}
		return ops.AddClip(cl.Track, cl, ops.AddOptions{Replace: v.Replace}), fmt.Sprintf("track %q", v.Track), nil
	}
	builders["clip.notes"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Track     string     `json:"track"`
			Clip      string     `json:"clip"`
			Notes     []ops.Note `json:"notes"`
			NotesFile string     `json:"notes_file"`
			MidiTrack *int       `json:"midi_track"`
			Channel   int        `json:"channel"`
			Add       bool       `json:"add"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"track": v.Track, "clip": v.Clip})
		}
		if err != nil {
			return nil, "", err
		}
		notes, _, err := c.notes(v.Notes, v.NotesFile, v.MidiTrack, v.Channel)
		if err != nil {
			return nil, "", err
		}
		return ops.SetNotes(v.Track, v.Clip, notes, v.Add), fmt.Sprintf("track %q", v.Track), nil
	}
	builders["clip.import"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			File    string     `json:"file"`
			Clips   []ops.Clip `json:"clips"`
			Replace bool       `json:"replace"`
		}](raw)
		if err != nil {
			return nil, "", err
		}
		song := ops.Song{Clips: v.Clips}
		switch {
		case v.File != "" && v.Clips != nil:
			return nil, "", errors.New("give clips or file, not both")
		case v.File != "":
			b, _, err := c.read(v.File)
			if err != nil {
				return nil, "", err
			}
			j, err := ToJSON(b)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", v.File, err)
			}
			if err := ops.StrictJSON(j, &song); err != nil {
				return nil, "", fmt.Errorf("%s: %w", v.File, err)
			}
		}
		return ops.ImportClips(song, ops.AddOptions{Replace: v.Replace}), fmt.Sprintf("%d clips", len(song.Clips)), nil
	}
	builders["automation.set"] = func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		v, err := decode[struct {
			Track  string `json:"track"`
			Device string `json:"device"`
			Param  string `json:"param"`
			Points []struct {
				Time  *float64        `json:"time"`
				Value json.RawMessage `json:"value"`
			} `json:"points"`
			File       string `json:"file"`
			Unverified bool   `json:"unverified"`
		}](raw)
		if err == nil {
			err = need(map[string]string{"track": v.Track, "param": v.Param})
		}
		if err != nil {
			return nil, "", err
		}
		if v.File != "" {
			if v.Points != nil {
				return nil, "", errors.New("give points or file, not both")
			}
			b, _, err := c.read(v.File)
			if err != nil {
				return nil, "", err
			}
			j, err := ToJSON(b)
			if err != nil {
				return nil, "", err
			}
			if bytes.HasPrefix(bytes.TrimSpace(j), []byte("{")) {
				var env struct {
					Points json.RawMessage `json:"points"`
				}
				if err := json.Unmarshal(j, &env); err != nil {
					return nil, "", err
				}
				j = env.Points
			}
			if err := json.Unmarshal(j, &v.Points); err != nil {
				return nil, "", fmt.Errorf("%s: %w", v.File, err)
			}
		}
		pts := make([]ops.Point, 0, len(v.Points))
		for i, p := range v.Points {
			if p.Time == nil {
				return nil, "", fmt.Errorf("point %d: missing time", i+1)
			}
			s, err := value(p.Value)
			if err != nil {
				return nil, "", fmt.Errorf("point %d: %w", i+1, err)
			}
			pts = append(pts, ops.Point{Time: *p.Time, Value: s})
		}
		opt := ops.AutomationOptions{ParamOptions: ops.ParamOptions{Schema: c.schema, Unverified: v.Unverified}}
		return ops.SetEnvelope(v.Track, v.Device, v.Param, pts, opt), fmt.Sprintf("track %q", v.Track), nil
	}
}

// trackOp builds a step whose fields are "track" plus T's.
func trackOp[T any](f func(track string, v T) (ops.Op, error)) builder {
	return func(raw json.RawMessage, c *ctx) (ops.Op, string, error) {
		var head struct {
			Track string `json:"track"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, "", err
		}
		if head.Track == "" {
			return nil, "", errors.New("missing track")
		}
		v, err := decode[T](raw, "track")
		if err != nil {
			return nil, "", err
		}
		op, err := f(head.Track, v)
		if err != nil {
			return nil, "", err
		}
		return op, fmt.Sprintf("track %q", head.Track), nil
	}
}

func seq(list ...ops.Op) ops.Op {
	return func(s *als.LiveSet) (ops.Result, error) {
		var r ops.Result
		for _, op := range list {
			x, err := op(s)
			r.Changes = append(r.Changes, x.Changes...)
			r.Warnings = append(r.Warnings, x.Warnings...)
			if err != nil {
				return r, err
			}
		}
		return r, nil
	}
}

func roundUpBar(beats float64) float64 {
	b := float64(int64(beats/4)) * 4
	if b < beats {
		b += 4
	}
	return max(b, 4)
}
