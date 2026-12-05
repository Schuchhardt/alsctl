package model

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/als"
)

func fixture(t *testing.T) *als.LiveSet {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := als.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadThroughWrappers(t *testing.T) {
	s := fixture(t)
	main, ok := AsMainTrack(s.MainTrack())
	if !ok {
		t.Fatal("MainTrack")
	}
	dc, ok := main.DeviceChain()
	if !ok {
		t.Fatal("DeviceChain")
	}
	mixer, ok := AsMixer(dc.N.Child("Mixer"))
	if !ok {
		t.Fatal("Mixer")
	}
	tempo, ok := mixer.Tempo()
	if !ok {
		t.Fatal("Tempo")
	}
	if v, ok := tempo.Float(); !ok || v != 120 {
		t.Fatalf("tempo %v %v", v, ok)
	}
	if id, ok := tempo.AutomationTargetID(); !ok || id != 1007 {
		t.Fatalf("automation target %v", id)
	}
	var group GroupTrack
	for _, tr := range s.Tracks() {
		if g, ok := AsGroupTrack(tr.Node); ok {
			group = g
		}
		if _, ok := AsMidiTrack(tr.Node); ok && tr.Kind() != "MidiTrack" {
			t.Fatal("AsMidiTrack accepted another element")
		}
	}
	name, ok := group.Name()
	if !ok {
		t.Fatal("group Name")
	}
	if v, _ := name.EffectiveName(); v != "Drums & Bass" {
		t.Fatalf("EffectiveName %q (entities must be decoded)", v)
	}
	if id, ok := group.Id(); !ok || id != 10 {
		t.Fatalf("Id %v", id)
	}
}

func TestSettersWriteLiveFormat(t *testing.T) {
	s := fixture(t)
	main, _ := AsMainTrack(s.MainTrack())
	dc, _ := main.DeviceChain()
	mixer, _ := AsMixer(dc.N.Child("Mixer"))
	tempo, _ := mixer.Tempo()
	for v, want := range map[float64]string{128: "128", 128.5: "128.5", 0.0003162277571: "0.0003162277571", 1e-7: "0.0000001"} {
		if err := tempo.SetFloat(v); err != nil {
			t.Fatal(err)
		}
		if got := tempo.N.Child("Manual").Value(); got != want {
			t.Errorf("SetFloat(%v) wrote %q, want %q", v, got, want)
		}
	}
	for _, tr := range s.Tracks() {
		if g, ok := AsGroupTrack(tr.Node); ok {
			name, _ := g.Name()
			if err := name.SetUserName(`Kick "A" & <B>`); err != nil {
				t.Fatal(err)
			}
			if raw, _ := name.N.Child("UserName").AttrRaw("Value"); raw != "Kick &quot;A&quot; &amp; &lt;B&gt;" {
				t.Fatalf("escaped %q", raw)
			}
		}
	}
}

func TestSettersNeverCreate(t *testing.T) {
	s := fixture(t)
	main, _ := AsMainTrack(s.MainTrack())
	dc, _ := main.DeviceChain()
	mixer, _ := AsMixer(dc.N.Child("Mixer"))
	before := len(mixer.N.Children)
	err := mixer.SetIsFolded(true)
	if !errors.Is(err, ErrMissing) || !strings.Contains(err.Error(), "IsFolded") {
		t.Fatalf("want ErrMissing naming the element, got %v", err)
	}
	if len(mixer.N.Children) != before {
		t.Fatal("a setter created an element")
	}
	var nothing Mixer
	if _, ok := nothing.Volume(); ok {
		t.Fatal("zero wrapper reported a child")
	}
	if err := nothing.SetIsFolded(true); !errors.Is(err, ErrMissing) {
		t.Fatalf("zero wrapper setter: %v", err)
	}
}

func TestLiveManagedHaveNoSetters(t *testing.T) {
	b, err := os.ReadFile("model_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{") SetLomId(", ") SetLomIdView(", ") SetId("} {
		if strings.Contains(string(b), s) {
			t.Errorf("generated %s", s)
		}
	}
}
