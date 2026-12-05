package xmltree

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundTripFixture(t *testing.T) {
	in := fixture(t)
	doc, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.Bytes(); !bytes.Equal(out, in) {
		t.Fatalf("round trip differs:\n%s", out)
	}
}

func TestRoundTripNonCanonicalLayout(t *testing.T) {
	// Whitespace written by other tools (here: an element inserted without
	// indentation, CRLF line endings) must survive untouched.
	cases := []string{
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<A>\n\t<B><C Value=\"1\" /></B>\n\t<D />\n</A>\n",
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\r\n<A>\r\n\t<B>\r\n\t\t<C />\r\n\t</B>\r\n</A>\r\n",
		"<?xml version='1.0' encoding='utf-8'?>\n<A><B /><C></C><D>  text\n\t</D></A>",
	}
	for _, in := range cases {
		doc, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if out := string(doc.Bytes()); out != in {
			t.Errorf("round trip differs\n got %q\nwant %q", out, in)
		}
	}
}

func TestNewNodesUseLiveLayout(t *testing.T) {
	doc, err := Parse([]byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<A><B /></A>\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := &Node{Name: "C"}
	c.SetAttr("Value", `say "hi" & <go>`+"\n")
	doc.Root.AppendChild(c)
	doc.Root.ResetLayout()
	want := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<A>\n\t<B />\n\t<C Value=\"say &quot;hi&quot; &amp; &lt;go&gt;&#x0A;\" />\n</A>\n"
	if got := string(doc.Bytes()); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if v, _ := c.Attr("Value"); v != `say "hi" & <go>`+"\n" {
		t.Fatalf("Attr decoded %q", v)
	}
}

func TestUnescape(t *testing.T) {
	cases := map[string]string{
		"a&amp;b":           "a&b",
		"&quot;x&quot;":     `"x"`,
		"line&#x0A;two":     "line\ntwo",
		"line&#10;two":      "line\ntwo",
		"&lt;&gt;&apos;":    "<>'",
		"&unknown; & alone": "&unknown; & alone",
	}
	for in, want := range cases {
		if got := Unescape(in); got != want {
			t.Errorf("Unescape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRejectsUnsupportedSyntax(t *testing.T) {
	for _, in := range []string{
		"<A><!-- c --></A>",
		"<A><![CDATA[x]]></A>",
		"<!DOCTYPE A><A />",
		"<A>text<B /></A>",
		"<A><B></C></A>",
		"<A>",
		"<A /><B />",
		"<A x='1' />",
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) succeeded, want an error", in)
		}
	}
}

func TestNavigationAndEditing(t *testing.T) {
	doc, err := Parse(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	ls := doc.Root.Child("LiveSet")
	if got := len(ls.FindAll("Tracks/MidiTrack")); got != 1 {
		t.Fatalf("FindAll MidiTrack = %d", got)
	}
	tempo := ls.Find("MainTrack/DeviceChain/Mixer/Tempo/Manual")
	if tempo == nil || tempo.Value() != "120" {
		t.Fatalf("tempo = %v", tempo)
	}
	if p := tempo.Path(); p != "Ableton/LiveSet/MainTrack/DeviceChain/Mixer/Tempo/Manual" {
		t.Fatalf("Path = %s", p)
	}
	name := ls.Find("Tracks/MidiTrack/DeviceChain/MainSequencer/ClipTimeable/ArrangerAutomation/Events/MidiClip/Name")
	if v := name.Value(); v != "Line \"A\"\ntwo" {
		t.Fatalf("clip name = %q", v)
	}
	tempo.SetValue("128")
	out := string(doc.Bytes())
	if !strings.Contains(out, "<Manual Value=\"128\" />") {
		t.Fatal("tempo edit not serialized")
	}
	if len(out) != len(fixture(t)) {
		t.Fatal("a one-value edit changed the document length")
	}

	// Clone and insert: the copy is independent and laid out canonically.
	scenes := ls.Child("Scenes")
	s2 := scenes.Children[1].Clone()
	s2.SetAttr("Id", "2")
	scenes.AppendChild(s2)
	s2.Child("Name").SetValue("Outro")
	if scenes.Children[1].Child("Name").Value() != "Drop" {
		t.Fatal("clone shares state with the original")
	}
	if !strings.Contains(string(doc.Bytes()), "\t\t\t<Scene Id=\"2\">\n\t\t\t\t<Name Value=\"Outro\" />\n\t\t\t</Scene>\n\t\t</Scenes>") {
		t.Fatal("inserted clone not in Live layout")
	}
	if !scenes.RemoveChild(s2) || len(scenes.Children) != 2 {
		t.Fatal("RemoveChild")
	}
}

func BenchmarkParseFixture(b *testing.B) {
	in, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(in)))
	for i := 0; i < b.N; i++ {
		if _, err := Parse(in); err != nil {
			b.Fatal(err)
		}
	}
}
