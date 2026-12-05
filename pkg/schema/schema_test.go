package schema

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/validate"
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

func infer(t *testing.T, sets ...*als.LiveSet) *Schema {
	t.Helper()
	in := NewInferrer(VersionOf(sets[0]))
	for _, s := range sets {
		if err := in.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	return in.Schema()
}

func TestInferShapesAndKinds(t *testing.T) {
	sc := infer(t, fixture(t))
	if sc.Live.Minor != "12.0_12049" || sc.Sets != 1 {
		t.Fatalf("version/sets: %+v %d", sc.Live, sc.Sets)
	}
	mixer := sc.Elements["Mixer"]
	if mixer == nil {
		t.Fatal("no Mixer")
	}
	vol := mixer.Children["Volume"]
	if vol == nil || vol.Shape != ShapeParam || vol.Kind != KindFloat {
		t.Fatalf("Volume: %+v", vol)
	}
	sends := mixer.Children["Sends"]
	if sends.Shape != ShapeList || sends.Item != "TrackSendHolder" {
		t.Fatalf("Sends: %+v (an empty <Sends/> must not hide the list shape)", sends)
	}
	name := sc.Elements["Name"].Children["EffectiveName"]
	if name.Shape != ShapeScalar || name.Kind != KindString || len(name.Enum) != 0 {
		t.Fatalf("EffectiveName: %+v", name)
	}
	ev := sc.Elements["FloatEvent"]
	if ev.Attrs["Time"].Kind != KindInt || ev.Attrs["Value"].Kind != KindFloat {
		t.Fatalf("FloatEvent attrs: %+v %+v", ev.Attrs["Time"], ev.Attrs["Value"])
	}
	if tempo := mixer.Children["Tempo"]; tempo.Kind != KindInt {
		t.Fatalf("Tempo held only 120: %+v", tempo)
	}
	if got := mixer.Children["Tempo"]; got.Presence >= 1 || got.Min != 0 {
		t.Fatalf("Tempo is only in the main mixer: %+v", got)
	}
}

// An inferred schema records structure only: no user text may survive.
func TestInferRecordsNoStrings(t *testing.T) {
	sc := infer(t, fixture(t))
	b, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Drums", "Bass", "AudioOut/Main", "AudioOut/External"} {
		if strings.Contains(string(b), s) {
			t.Errorf("schema contains user text %q", s)
		}
	}
	pub, _ := json.Marshal(sc.Public())
	if strings.Contains(string(pub), `"count"`) || strings.Contains(string(pub), `"sets"`) {
		t.Error("Public kept occurrence counts")
	}
}

func TestSetMatchesOwnSchema(t *testing.T) {
	s := fixture(t)
	sc := infer(t, s)
	if f := Check(s, sc); len(f) != 0 {
		t.Fatalf("findings on the source set: %+v", f)
	}
	// Round trip through JSON, as the CLI does.
	path := filepath.Join(t.TempDir(), "s.json")
	if err := sc.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if f := Check(s, loaded); len(f) != 0 {
		t.Fatalf("findings after reload: %+v", f)
	}
}

func codes(fs []validate.Finding) map[string]validate.Severity {
	m := map[string]validate.Severity{}
	for _, f := range fs {
		m[f.Code] = f.Severity
	}
	return m
}

func TestCheckFindsDeviations(t *testing.T) {
	sc := infer(t, fixture(t))
	s := fixture(t)
	root := s.Doc.Root
	main := s.MainTrack()
	mixer := main.Find("DeviceChain/Mixer")
	// a child never seen in <Mixer>
	mixer.AppendChild(&xmltree.Node{Name: "Crossfader", Attrs: []xmltree.Attr{{Name: "Value", Raw: "0"}}})
	// a required child removed: the LiveSet always had it
	ls := root.Child("LiveSet")
	ls.RemoveChild(ls.Child("OverwriteProtectionNumber"))
	// a boolean-kind value that is not boolean; Value of TrackGroupId is int
	root.Find("LiveSet/Tracks/MidiTrack/TrackGroupId").SetValue("yes")
	// integer kind written with a decimal part, and a real fraction
	main.Find("DeviceChain/Mixer/Tempo/Manual").SetValue("128.0")
	root.Find("LiveSet/Tracks/GroupTrack/TrackGroupId").SetValue("-1.5")

	got := codes(Check(s, sc))
	want := map[string]validate.Severity{
		"schema_unknown_child": validate.Low,
		"schema_missing_child": validate.Medium,
		"schema_value_kind":    validate.Medium,
		"schema_number_format": validate.Info,
		"schema_fractional":    validate.Low,
	}
	for code, sev := range want {
		if g, ok := got[code]; !ok || g != sev {
			t.Errorf("%s: got %v (present %v), want %v", code, g, ok, sev)
		}
	}
}

func TestDiff(t *testing.T) {
	a := infer(t, fixture(t))
	s := fixture(t)
	s.MainTrack().Find("DeviceChain/Mixer").AppendChild(&xmltree.Node{Name: "Crossfader", Attrs: []xmltree.Attr{{Name: "Value", Raw: "true"}}})
	b := infer(t, s)
	changes := Diff(a, b)
	var found bool
	for _, c := range changes {
		if c.Element == "Mixer" && c.What == "child added" && strings.HasPrefix(c.Detail, "Crossfader") {
			found = true
		}
	}
	if !found {
		t.Fatalf("diff missed the new child: %v", changes)
	}
	if d := Diff(a, a); len(d) != 0 {
		t.Fatalf("self diff: %v", d)
	}
}

func TestMergeOrder(t *testing.T) {
	cases := []struct{ order, seq, want []string }{
		{nil, []string{"A", "B"}, []string{"A", "B"}},
		{[]string{"A", "C"}, []string{"A", "B", "C"}, []string{"A", "B", "C"}},
		{[]string{"A", "B"}, []string{"X"}, []string{"X", "A", "B"}},
		{[]string{"A", "B"}, []string{"B", "Y"}, []string{"A", "B", "Y"}},
	}
	for _, c := range cases {
		if got := mergeOrder(append([]string(nil), c.order...), c.seq); !reflect.DeepEqual(got, c.want) {
			t.Errorf("mergeOrder(%v, %v) = %v, want %v", c.order, c.seq, got, c.want)
		}
	}
}

func TestNumericKind(t *testing.T) {
	if NumericKind(KindInt, []string{"1"}) != KindFloat {
		t.Error("a single integer seen is not evidence of an integer type")
	}
	if NumericKind(KindInt, []string{"0", "1"}) != KindInt || NumericKind(KindInt, nil) != KindInt {
		t.Error("integers with real evidence stay integers")
	}
}

func TestInferAllGroupsByVersion(t *testing.T) {
	a := fixture(t)
	b := fixture(t)
	b.Version.MinorVersion = "11.0_11300"
	b.Doc.Root.SetAttr("MinorVersion", "11.0_11300")
	all := InferAll([]*als.LiveSet{a, b})
	if len(all) != 2 || all[0].Live.Minor != "11.0_11300" || all[1].Live.Minor != "12.0_12049" {
		t.Fatalf("groups: %d", len(all))
	}
	if err := NewInferrer(VersionOf(a)).Add(b); err == nil {
		t.Fatal("mixing versions in one inferrer must fail")
	}
}

// TestCorpus infers a schema from every set under $ALSCTL_CORPUS and checks
// each set against the schema of its own version.
func TestCorpus(t *testing.T) {
	dir := os.Getenv("ALSCTL_CORPUS")
	if dir == "" {
		t.Skip("ALSCTL_CORPUS not set")
	}
	var sets []*als.LiveSet
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".als") {
			if s, err := als.Open(p); err == nil {
				sets = append(sets, s)
			}
		}
		return nil
	})
	if len(sets) == 0 {
		t.Skip("no sets in ALSCTL_CORPUS")
	}
	byMinor := map[string]*Schema{}
	for _, sc := range InferAll(sets) {
		byMinor[sc.Live.Minor] = sc
	}
	for _, s := range sets {
		if f := Check(s, byMinor[s.Version.MinorVersion]); len(f) != 0 {
			t.Errorf("a set does not match the schema inferred from it: %+v", f[0])
		}
	}
	t.Logf("%d sets, %d versions", len(sets), len(byMinor))
}

func BenchmarkInferFixture(b *testing.B) {
	raw, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		b.Fatal(err)
	}
	s, err := als.Parse(raw)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		in := NewInferrer(VersionOf(s))
		_ = in.Add(s)
		_ = in.Schema()
	}
}
