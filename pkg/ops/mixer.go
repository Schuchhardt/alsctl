package ops

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// DBToGain converts decibels to the linear gain Live stores for volume and
// send faders (0 dB = 1). Minus infinity maps to 0.
func DBToGain(db float64) float64 {
	if math.IsInf(db, -1) {
		return 0
	}
	return math.Pow(10, db/20)
}

// GainToDB is the inverse of DBToGain.
func GainToDB(g float64) float64 { return 20 * math.Log10(g) }

// paramRange reads a parameter's MidiControllerRange (the fader's limits).
func paramRange(p *xmltree.Node) (lo, hi float64, ok bool) {
	r := p.Child("MidiControllerRange")
	if r == nil {
		return 0, 0, false
	}
	lo, e1 := strconv.ParseFloat(valueOf(r, "Min"), 64)
	hi, e2 := strconv.ParseFloat(valueOf(r, "Max"), 64)
	return lo, hi, e1 == nil && e2 == nil
}

// setFader sets a gain parameter from dB, clamped at the bottom to the
// fader's minimum (Live's -inf) and refused above its maximum.
func setFader(r *Result, track, p *xmltree.Node, what string, db float64) error {
	g := DBToGain(db)
	if lo, hi, ok := paramRange(p); ok {
		if g > hi*(1+1e-9) {
			return fmt.Errorf("%s %+.2f dB is above the fader's maximum %+.2f dB", what, db, GainToDB(hi))
		}
		if g < lo {
			g = lo
		}
	}
	old, _ := strconv.ParseFloat(valueOf(p, "Manual"), 64)
	if err := setParam(r, track, p, what, ftoa(g)); err != nil {
		return err
	}
	r.changef("%s %s -> %s", what, fmtDB(old), fmtDB(g))
	return nil
}

func fmtDB(g float64) string {
	if g <= 0.0003162277571*(1+1e-6) {
		return "-inf dB"
	}
	return fmt.Sprintf("%+.2f dB", GainToDB(g))
}

// MixerChange lists what SetMixer changes; nil fields stay.
type MixerChange struct {
	VolumeDB *float64
	// Pan from -1 (left) to 1 (right).
	Pan *float64
	// Mute is the track activator (Speaker) switched off.
	Mute *bool
	// SendsDB maps a return track selector (name or 0-based return index) to
	// a send level in dB.
	SendsDB map[string]float64
}

// MixerState is a track's mixer as SetMixer sees it.
type MixerState struct {
	Track    string             `json:"track"`
	VolumeDB float64            `json:"volume_db"`
	Pan      float64            `json:"pan"`
	Mute     bool               `json:"mute"`
	SendsDB  map[string]float64 `json:"sends_db,omitempty"`
	Output   string             `json:"output"`
	Input    string             `json:"input,omitempty"`
}

func returns(s *als.LiveSet) []als.Track {
	var out []als.Track
	for _, t := range s.Tracks() {
		if t.Kind() == "ReturnTrack" {
			out = append(out, t)
		}
	}
	return out
}

func findReturn(rets []als.Track, sel string) (int, error) {
	hit := -1
	for i, t := range rets {
		if t.Name() == sel {
			if hit >= 0 {
				return 0, fmt.Errorf("several return tracks are named %q; use its return index", sel)
			}
			hit = i
		}
	}
	if hit >= 0 {
		return hit, nil
	}
	if i, err := strconv.Atoi(sel); err == nil && i >= 0 && i < len(rets) {
		return i, nil
	}
	return 0, fmt.Errorf("no return track %q (there are %d)", sel, len(rets))
}

// ReadMixer reports a track's mixer and routing.
func ReadMixer(s *als.LiveSet, sel string) (MixerState, error) {
	t, err := FindTrack(s, sel)
	if err != nil {
		return MixerState{}, err
	}
	m := t.Node.Find("DeviceChain/Mixer")
	if m == nil {
		return MixerState{}, fmt.Errorf("track %q has no mixer", t.Name())
	}
	st := MixerState{Track: t.Name(), Output: t.OutputRouting()}
	if t.Kind() == "AudioTrack" {
		st.Input = valueOf(t.Node, "DeviceChain/AudioInputRouting/Target")
	}
	if g, err := strconv.ParseFloat(valueOf(m, "Volume/Manual"), 64); err == nil {
		st.VolumeDB = GainToDB(g)
	}
	st.Pan, _ = strconv.ParseFloat(valueOf(m, "Pan/Manual"), 64)
	st.Mute = valueOf(m, "Speaker/Manual") == "false"
	rets := returns(s)
	for i, h := range t.Sends() {
		if i < len(rets) {
			if g, err := strconv.ParseFloat(valueOf(h, "Send/Manual"), 64); err == nil {
				if st.SendsDB == nil {
					st.SendsDB = map[string]float64{}
				}
				st.SendsDB[rets[i].Name()] = GainToDB(g)
			}
		}
	}
	return st, nil
}

// SetMixer changes a track's volume, pan, mute and sends. Solo is not
// offered: the corpus never had a soloed track, so where Live stores it is
// unconfirmed.
func SetMixer(sel string, ch MixerChange) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		m := t.Node.Find("DeviceChain/Mixer")
		if m == nil {
			return r, fmt.Errorf("track %q has no mixer", t.Name())
		}
		who := fmt.Sprintf("track %q", t.Name())
		if ch.VolumeDB != nil {
			p := m.Child("Volume")
			if p == nil {
				return r, fmt.Errorf("%s has no Volume", who)
			}
			if err := setFader(&r, t.Node, p, who+" volume", *ch.VolumeDB); err != nil {
				return r, err
			}
		}
		if ch.Pan != nil {
			if math.IsNaN(*ch.Pan) || *ch.Pan < -1 || *ch.Pan > 1 {
				return r, fmt.Errorf("pan %v out of -1..1", *ch.Pan)
			}
			p := m.Child("Pan")
			if p == nil {
				return r, fmt.Errorf("%s has no Pan", who)
			}
			old := valueOf(p, "Manual")
			if err := setParam(&r, t.Node, p, who+" pan", ftoa(*ch.Pan)); err != nil {
				return r, err
			}
			r.changef("%s pan %s -> %s", who, old, ftoa(*ch.Pan))
		}
		if ch.Mute != nil {
			p := m.Child("Speaker")
			if p == nil {
				return r, fmt.Errorf("%s has no Speaker (track activator)", who)
			}
			if err := setParam(&r, t.Node, p, who+" mute", strconv.FormatBool(!*ch.Mute)); err != nil {
				return r, err
			}
			r.changef("%s %s", who, map[bool]string{true: "muted", false: "unmuted"}[*ch.Mute])
		}
		if len(ch.SendsDB) > 0 {
			rets := returns(s)
			holders := t.Sends()
			for sel, db := range ch.SendsDB {
				i, err := findReturn(rets, sel)
				if err != nil {
					return r, err
				}
				if i >= len(holders) {
					return r, fmt.Errorf("%s has %d sends, not %d", who, len(holders), i+1)
				}
				p := holders[i].Child("Send")
				if p == nil {
					return r, fmt.Errorf("%s send %d has no Send parameter", who, i)
				}
				if err := setFader(&r, t.Node, p, fmt.Sprintf("%s send to %q", who, rets[i].Name()), db); err != nil {
					return r, err
				}
			}
		}
		if len(r.Changes) == 0 {
			return r, fmt.Errorf("nothing to change")
		}
		return r, nil
	}
}

// SetOutput routes a track's audio output: "main", "group" (only for a
// track inside a group) or "none" (sends only), the three targets seen in
// sets Live wrote.
func SetOutput(sel, to string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		target := map[string]string{"main": "AudioOut/Main", "group": "AudioOut/GroupTrack", "none": "AudioOut/None"}[strings.ToLower(to)]
		if target == "" {
			return r, fmt.Errorf("output %q: use main, group or none", to)
		}
		if target == "AudioOut/GroupTrack" && t.GroupID() < 0 {
			return r, fmt.Errorf("track %q is not in a group (Live crashes on that routing)", t.Name())
		}
		if target == "AudioOut/None" && t.Kind() != "MidiTrack" && t.Kind() != "AudioTrack" {
			return r, fmt.Errorf("sends-only output is only for audio and MIDI tracks")
		}
		old := t.OutputRouting()
		if err := setOutput(s, t, target); err != nil {
			return r, err
		}
		r.changef("track %q output %s -> %s", t.Name(), old, target)
		return r, nil
	}
}

// SetAudioInput sets an audio track's input: "none", "ext:1/2" style
// stereo pairs or "ext:N" mono inputs, or "track:SELECTOR" (that track's
// output, post mixer), the forms seen in sets Live wrote.
func SetAudioInput(sel, from string) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		t, err := FindTrack(s, sel)
		if err != nil {
			return r, err
		}
		if t.Kind() != "AudioTrack" {
			return r, fmt.Errorf("track %q is a %s; inputs are set on audio tracks", t.Name(), t.Kind())
		}
		var target, upper, lower string
		switch {
		case from == "none":
			target, upper = "AudioIn/None", "No Input"
		case strings.HasPrefix(from, "ext:"):
			ch := strings.TrimPrefix(from, "ext:")
			if a, b, ok := strings.Cut(ch, "/"); ok {
				x, e1 := strconv.Atoi(a)
				y, e2 := strconv.Atoi(b)
				if e1 != nil || e2 != nil || x < 1 || y != x+1 || x%2 != 1 {
					return r, fmt.Errorf("stereo input %q: use an odd/even pair like 1/2 or 3/4", ch)
				}
				target, upper, lower = fmt.Sprintf("AudioIn/External/S%d", (x-1)/2), "Ext. In", ch
			} else {
				x, err := strconv.Atoi(ch)
				if err != nil || x < 1 {
					return r, fmt.Errorf("mono input %q: use a channel number from 1", ch)
				}
				target, upper, lower = fmt.Sprintf("AudioIn/External/M%d", x-1), "Ext. In", ch
			}
		case strings.HasPrefix(from, "track:"):
			src, err := FindTrack(s, strings.TrimPrefix(from, "track:"))
			if err != nil {
				return r, err
			}
			if src.Node == t.Node {
				return r, fmt.Errorf("a track cannot take its own output as input")
			}
			target, upper, lower = fmt.Sprintf("AudioIn/Track.%d/TrackOut", src.ID()), src.Name(), "Post Mixer"
		default:
			return r, fmt.Errorf("input %q: use none, ext:1/2, ext:N or track:NAME", from)
		}
		ri := t.Node.Find("DeviceChain/AudioInputRouting")
		if ri == nil {
			return r, fmt.Errorf("track %q has no AudioInputRouting", t.Name())
		}
		old := valueOf(ri, "Target")
		for _, c := range []struct{ path, v string }{{"Target", target}, {"UpperDisplayString", upper}, {"LowerDisplayString", lower}} {
			if err := setValue(ri, c.path, c.v); err != nil {
				return r, err
			}
		}
		r.changef("track %q input %s -> %s", t.Name(), old, target)
		return r, nil
	}
}
