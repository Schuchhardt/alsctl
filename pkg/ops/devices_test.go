package ops

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/schema"
	"github.com/Schuchhardt/alsctl/pkg/templates"
)

func tmpl(t *testing.T, track, name string) templates.Template {
	t.Helper()
	got, _, err := templates.Extract("../../testdata/fixtures/song12.xml", templates.ExtractOptions{Tracks: []string{track}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tp := range got {
		if tp.Name == name {
			return tp
		}
	}
	t.Fatalf("no template %q", name)
	return templates.Template{}
}

func devNames(t *testing.T, s *als.LiveSet, track string) string {
	t.Helper()
	ds, err := ListDevices(s, track)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range ds {
		out = append(out, d.Name+"/"+d.Category)
	}
	return strings.Join(out, ",")
}

func TestListDevicesAndParams(t *testing.T) {
	s := song(t)
	if got := devNames(t, s, "Kick"); got != "MidiPitcher/midi_effect,Synth/instrument,Limiter/audio_effect" {
		t.Fatal(got)
	}
	if got := devNames(t, s, "Vox"); got != "Eq8/audio_effect,Compressor2/audio_effect" {
		t.Fatal(got)
	}
	ps, err := DeviceParams(s, "Vox", "Eq8")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, p := range ps {
		kinds[p.Name] = p.Kind
	}
	if kinds["On"] != "bool" || kinds["Bands.0/ParameterA/Gain"] != "float" || kinds["Bands.0/ParameterA/Mode"] != "int" {
		t.Fatalf("%v", kinds)
	}
	ps, _ = DeviceParams(s, "Kick", "Synth")
	var plug []string
	for _, p := range ps {
		if p.Plugin {
			plug = append(plug, p.Name)
		}
	}
	if strings.Join(plug, ",") != "Cutoff" {
		t.Fatalf("configured plug-in params %v", plug)
	}
	ps, _ = DeviceParams(s, "Kick", "2")
	for _, p := range ps {
		if p.Name == "Ceiling" && !p.Automated {
			t.Fatal("Ceiling has an envelope")
		}
	}
}

func TestSetDeviceParams(t *testing.T) {
	s := song(t)
	run(t, s, SetDeviceParams("Vox", "Eq8", map[string]string{"Bands.0/ParameterA/Gain": "-6.5", "Bands.0/ParameterA/IsOn": "off"}, ParamOptions{}))
	ps, _ := DeviceParams(s, "Vox", "Eq8")
	for _, p := range ps {
		if p.Name == "Bands.0/ParameterA/Gain" && p.Value != "-6.5" || p.Name == "Bands.0/ParameterA/IsOn" && p.Value != "false" {
			t.Fatalf("%s = %s", p.Name, p.Value)
		}
	}
	for _, bad := range []map[string]string{{"Bands.0/ParameterA/Gain": "20"}, {"Nope": "1"}, {"On": "maybe"}, {"Bands.0/ParameterA/Mode": "2"}} {
		if _, err := Check(s, SetDeviceParams("Vox", "Eq8", bad, ParamOptions{})); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	sch := &schema.Schema{Elements: map[string]*schema.Element{"ParameterA": {Children: map[string]*schema.Child{"Mode": {Enum: []string{"0", "1", "2", "3"}}}}}}
	run(t, s, SetDeviceParams("Vox", "Eq8", map[string]string{"Bands.0/ParameterA/Mode": "2"}, ParamOptions{Schema: sch}))
	if _, err := Check(s, SetDeviceParams("Vox", "Eq8", map[string]string{"Bands.0/ParameterA/Mode": "9"}, ParamOptions{Schema: sch})); err == nil {
		t.Fatal("mode outside the values seen accepted")
	}
	run(t, s, SetDeviceParams("Vox", "Eq8", map[string]string{"Bands.0/ParameterA/Mode": "9"}, ParamOptions{Schema: sch, Unverified: true}))
	r := run(t, s, SetDeviceParams("Kick", "Limiter", map[string]string{"Ceiling": "0.5"}, ParamOptions{}))
	if len(r.Warnings) == 0 {
		t.Fatal("automated parameter: expected a warning")
	}
	r = run(t, s, SetDeviceParams("Kick", "Synth", map[string]string{"Cutoff": "0.75"}, ParamOptions{}))
	if len(r.Warnings) == 0 {
		t.Fatal("plug-in parameter: expected a warning")
	}
}

func TestAddDevice(t *testing.T) {
	s := song(t)
	before := ids.Build(s.Doc.Root).Max
	comp := tmpl(t, "Vox", "Vox - Compressor2")
	r := run(t, s, AddDevice("Hat", comp, AddDeviceOptions{At: -1}))
	if len(r.Warnings) == 0 {
		t.Fatal("side-chain from the source set: expected a warning")
	}
	hat, _ := FindTrack(s, "Hat")
	dev := hat.Devices()[0]
	if dev.Find("SideChain/RoutedInput/Routable/Target").Value() != "AudioIn/None" || dev.Find("LastSelectedTimeableIndex").Value() != "0" {
		t.Fatal("side-chain or UI index not reset")
	}
	if p, _ := dev.Find("Pointee").Int("Id"); p <= before {
		t.Fatalf("pointee %d not fresh (max was %d)", p, before)
	}
	// A MIDI effect goes after the existing ones, before the instrument.
	run(t, s, AddDevice("Kick", tmpl(t, "Kick", "Kick - MidiPitcher"), AddDeviceOptions{At: -1}))
	if got := devNames(t, s, "Kick"); got != "MidiPitcher/midi_effect,MidiPitcher/midi_effect,Synth/instrument,Limiter/audio_effect" {
		t.Fatal(got)
	}
	ds, _ := ListDevices(s, "Kick")
	if ds[1].ID != 3 {
		t.Fatalf("new device list id %d, want 3", ds[1].ID)
	}
	if _, err := Check(s, AddDevice("Kick", comp, AddDeviceOptions{At: 0})); err == nil {
		t.Fatal("audio effect before the instrument accepted")
	}
	synth := tmpl(t, "Kick", "Kick - Synth")
	if _, err := Check(s, AddDevice("Kick", synth, AddDeviceOptions{At: -1, Unverified: true})); err == nil {
		t.Fatal("second instrument accepted")
	}
	if _, err := Check(s, AddDevice("Vox", tmpl(t, "Kick", "Kick - MidiPitcher"), AddDeviceOptions{At: -1})); err == nil {
		t.Fatal("MIDI effect on an audio track accepted")
	}
	s2 := song(t)
	if _, err := Check(s2, AddDevice("Hat", synth, AddDeviceOptions{At: -1})); err == nil {
		t.Fatal("plug-in added without --unverified")
	}
	run(t, s2, AddDevice("Hat", synth, AddDeviceOptions{At: -1, Unverified: true}))
	old := synth.Node.Find("PluginDesc/VstPluginInfo/Preset/VstPreset/Buffer")
	nw := s2.Doc.Root.Find("LiveSet/Tracks").Children[3].Find("DeviceChain/DeviceChain/Devices/PluginDevice/PluginDesc/VstPluginInfo/Preset/VstPreset/Buffer")
	if nw == nil || strings.Join(strings.Fields(nw.Text), "") != strings.Join(strings.Fields(old.Text), "") || !strings.HasSuffix(nw.Text, "\n"+strings.Repeat("\t", 12)) {
		t.Fatalf("buffer not reflowed: %q", nw.Text[len(nw.Text)-20:])
	}
	other := comp
	other.Live = "12.1_12345"
	if _, err := Check(s, AddDevice("Hat", other, AddDeviceOptions{At: -1})); err == nil {
		t.Fatal("template of another Live version accepted")
	}
}

func TestRemoveDevice(t *testing.T) {
	s := song(t)
	if _, err := Check(s, RemoveDevice("Kick", "Limiter", false)); err == nil || !strings.Contains(err.Error(), "automation") {
		t.Fatalf("got %v", err)
	}
	k, _ := FindTrack(s, "Kick")
	n := len(k.Node.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope"))
	r := run(t, s, RemoveDevice("Kick", "Limiter", true))
	if len(r.Warnings) == 0 || len(k.Node.FindAll("AutomationEnvelopes/Envelopes/AutomationEnvelope")) != n-1 {
		t.Fatal("envelope not removed with the device")
	}
	run(t, s, RemoveDevice("Main", "0", false))
}

func fxp(id uint32, magic, name string, chunk []byte) []byte {
	b := make([]byte, 60+len(chunk))
	copy(b, "CcnK")
	binary.BigEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], magic)
	binary.BigEndian.PutUint32(b[12:], 1)
	binary.BigEndian.PutUint32(b[16:], id)
	binary.BigEndian.PutUint32(b[20:], 1)
	copy(b[28:56], name)
	binary.BigEndian.PutUint32(b[56:], uint32(len(chunk)))
	copy(b[60:], chunk)
	return b
}

func TestVst2Preset(t *testing.T) {
	chunk := []byte(strings.Repeat("preset bytes ", 20))
	f, err := ParseFXP(fxp(1179014196, "FPCh", "Lead Pluck", chunk))
	if err != nil || f.Name != "Lead Pluck" {
		t.Fatal(err, f.Name)
	}
	for _, bad := range [][]byte{fxp(1, "FxCk", "x", nil), fxp(1, "FBCh", "x", nil), []byte("nope"), fxp(1, "FPCh", "x", chunk)[:70]} {
		if _, err := ParseFXP(bad); err == nil {
			t.Fatalf("accepted %q", bad[:12])
		}
	}
	s := song(t)
	k, _ := FindTrack(s, "Kick")
	k.Devices()[1].Child("UserName").SetValue("Synth - Old Pad")
	r := run(t, s, SetVst2Preset("Kick", "Synth - Old Pad", f))
	if got := k.Devices()[1].Child("UserName").Value(); got != "Synth - Lead Pluck" {
		t.Fatalf("device name %q", got)
	}
	if len(r.Warnings) != 1 {
		t.Fatalf("configured parameter warning: %v", r.Warnings)
	}
	buf := s.Doc.Root.Find("LiveSet/Tracks").Children[2].Find("DeviceChain/DeviceChain/Devices/PluginDevice/PluginDesc/VstPluginInfo/Preset/VstPreset/Buffer")
	if want := hexText(strings.ToUpper(hex.EncodeToString(chunk)), 12); buf.Text != want {
		t.Fatalf("buffer\n%q\nwant\n%q", buf.Text, want)
	}
	wrong, _ := ParseFXP(fxp(42, "FPCh", "x", chunk))
	if _, err := Check(s, SetVst2Preset("Kick", "Synth", wrong)); err == nil {
		t.Fatal("preset of another plug-in accepted")
	}
	if _, err := Check(s, SetVst2Preset("Kick", "Limiter", f)); err == nil {
		t.Fatal("preset on a native device accepted")
	}
}

func TestAddTrack(t *testing.T) {
	s := song(t)
	run(t, s, AddScene(-1, "Outro"))
	kick := tmpl(t, "Kick", "Kick")
	r := run(t, s, AddTrack(kick, AddTrackOptions{At: -1, Name: "Kick 2"}))
	if got := names(s); got != "Vox,Drums,Kick,Hat,Kick 2,A-Reverb" {
		t.Fatal(got)
	}
	n, _ := FindTrack(s, "Kick 2")
	if n.ID() != 15 || n.GroupID() != -1 || n.OutputRouting() != "AudioOut/Main" || len(n.ClipSlots()) != 3 || len(n.Sends()) != 1 {
		t.Fatalf("id %d group %d out %s slots %d sends %d", n.ID(), n.GroupID(), n.OutputRouting(), len(n.ClipSlots()), len(n.Sends()))
	}
	if len(r.Warnings) == 0 {
		t.Fatal("group output: expected a warning")
	}
	if _, err := Check(s, AddTrack(kick, AddTrackOptions{At: 2})); err == nil {
		t.Fatal("track added inside a group")
	}
	if _, err := Check(s, AddTrack(tmpl(t, "Kick", "Kick - Limiter"), AddTrackOptions{At: -1})); err == nil {
		t.Fatal("device template added as a track")
	}
	// A template with more sends than this set has returns loses the extra.
	two := kick
	two.Node = kick.Node.Clone()
	sends := two.Node.Find("DeviceChain/Mixer/Sends")
	h := sends.Children[0].Clone()
	h.Walk(func(x *xmltree.Node) bool {
		if v, ok := x.Int("Id"); ok && x.Name == "AutomationTarget" {
			x.SetAttr("Id", itoa(v+5000))
		}
		return true
	})
	sends.AppendChild(h)
	run(t, s, AddTrack(two, AddTrackOptions{At: 0, Name: "Two"}))
	if tr, _ := FindTrack(s, "Two"); len(tr.Sends()) != 1 {
		t.Fatal("extra send kept")
	}
}

// TestCorpusDevices checks, on copies of the sets under $ALSCTL_CORPUS (in
// memory), that alsctl writes plug-in buffers exactly as Live lays them out
// and that templates taken from each set go back into it cleanly.
func TestCorpusDevices(t *testing.T) {
	dir := os.Getenv("ALSCTL_CORPUS")
	if dir == "" {
		t.Skip("ALSCTL_CORPUS not set")
	}
	var paths []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".als") {
			paths = append(paths, p)
		}
		return nil
	})
	counts := map[string]int{}
	var prev []templates.Template
	for _, p := range paths {
		s, err := als.Open(p)
		if err != nil || s.Version.Live() != "12.0" || s.Info.Origin != "live" {
			continue
		}
		s.Doc.Root.Walk(func(n *xmltree.Node) bool {
			if n.Name == "Buffer" && n.HasText {
				h := strings.Join(strings.Fields(n.Text), "")
				if _, err := decodeHex(h); err == nil && h != "" {
					counts["buffers"]++
					if hexText(h, depth(n)) != n.Text {
						t.Errorf("%s: Buffer layout differs from Live's at %s", filepath.Base(p), n.Path())
					}
				}
			}
			return true
		})
		tps, _, err := templates.Extract(p, templates.ExtractOptions{All: true})
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(p), err)
			continue
		}
		var target string
		for _, tr := range s.Tracks() {
			if tr.Kind() == "AudioTrack" || tr.Kind() == "MidiTrack" {
				target = "id:" + itoa(tr.ID())
				break
			}
		}
		addedTrack, addedDev := false, false
		for _, tp := range tps {
			switch {
			case tp.Kind == templates.KindTrack && !addedTrack:
				if _, err := Check(s, AddTrack(tp, AddTrackOptions{At: -1, Name: "alsctl track"})); err != nil {
					t.Errorf("%s: track %q: %v", filepath.Base(p), tp.Name, err)
				}
				addedTrack = true
				counts["tracks"]++
			case tp.Kind == templates.KindDevice && tp.Category == templates.AudioEffect && tp.Tag != "PluginDevice" && !addedDev && target != "":
				if _, err := Check(s, AddDevice(target, tp, AddDeviceOptions{At: -1})); err != nil {
					t.Errorf("%s: device %q: %v", filepath.Base(p), tp.Name, err)
				}
				addedDev = true
				counts["devices"]++
			}
		}
		// Templates from the previous set go into this one.
		for _, tp := range prev {
			var op Op
			if tp.Kind == templates.KindTrack {
				op = AddTrack(tp, AddTrackOptions{At: -1, Name: "alsctl foreign"})
			} else if target != "" {
				op = AddDevice(target, tp, AddDeviceOptions{At: -1})
			} else {
				continue
			}
			if _, err := Check(s, op); err != nil {
				t.Errorf("%s: %s %q from another set: %v", filepath.Base(p), tp.Kind, tp.Name, err)
			}
			counts["foreign"]++
		}
		prev = prev[:0]
		for _, tp := range tps {
			if (tp.Kind == templates.KindTrack || tp.Category == templates.AudioEffect && tp.Tag != "PluginDevice") && len(prev) < 3 {
				prev = append(prev, tp)
			}
		}
		// Every parameter of every device can be listed and set to its own value.
		for _, tr := range s.Tracks() {
			for i := range tr.Devices() {
				sel := "id:" + itoa(tr.ID())
				ps, err := DeviceParams(s, sel, itoa(int64(i)))
				if err != nil {
					t.Errorf("%s: %v", filepath.Base(p), err)
					continue
				}
				counts["params"] += len(ps)
				for _, prm := range ps {
					if prm.Min != nil && !prm.Plugin && counts["set"] < 200 {
						if _, err := Check(s, SetDeviceParams(sel, itoa(int64(i)), map[string]string{prm.Name: prm.Value}, ParamOptions{})); err != nil {
							t.Errorf("%s: set %s: %v", filepath.Base(p), prm.Name, err)
						}
						counts["set"]++
						break
					}
				}
			}
		}
		counts["sets"]++
	}
	t.Logf("%v", counts)
}
