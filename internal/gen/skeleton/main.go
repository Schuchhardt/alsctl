// Command skeleton writes a synthetic Live set fragment from a locally
// inferred schema: for each requested element tag, one instance with every
// child seen (values "A") and one with only the children always present
// (values "B"). Values are neutral (false/true, 0/1, 0.5/1.25, empty strings),
// so the output carries the format's structure and nothing from the sets the
// schema came from. pkg/model's wrappers are generated from this fixture.
//
//	alsctl schema infer -o /tmp/s ~/my-als-copies
//	go run ./internal/gen/skeleton -schema /tmp/s/live-12.0_12049.json -out testdata/fixtures/skeleton12.xml
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/schema"
)

// Tags must match internal/gen/wrappers.DefaultTags.
var Tags = []string{
	"LiveSet", "MidiTrack", "AudioTrack", "ReturnTrack", "GroupTrack", "MainTrack",
	"DeviceChain", "Mixer", "Name", "Scene", "Locator", "ClipSlot", "MidiClip", "AudioClip",
	"Loop", "KeyTrack", "MidiNoteEvent", "TrackSendHolder",
}

func main() {
	in := flag.String("schema", "", "schema inferred locally")
	out := flag.String("out", "", "fixture to write")
	flag.Parse()
	sc, err := schema.Load(*in)
	if err != nil {
		log.Fatal(err)
	}
	doc, err := Build(sc, Tags)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, doc, 0o644); err != nil {
		log.Fatal(err)
	}
}

// maxDepth only guards against a schema whose always-present children
// recurse; Live's own structures end long before.
const maxDepth = 20

type builder struct {
	sc      *schema.Schema
	wrapped map[string]bool
	pointee int64
}

// Build returns the fixture XML.
func Build(sc *schema.Schema, tags []string) ([]byte, error) {
	b := &builder{sc: sc, wrapped: map[string]bool{}, pointee: 1}
	for _, t := range tags {
		if sc.Elements[t] == nil {
			return nil, fmt.Errorf("element %s is not in the schema", t)
		}
		b.wrapped[t] = true
	}
	root := &xmltree.Node{Name: "Ableton", Attrs: []xmltree.Attr{
		{Name: "MajorVersion", Raw: sc.Live.Major}, {Name: "MinorVersion", Raw: sc.Live.Minor},
		{Name: "Creator", Raw: "alsctl skeleton"},
	}}
	root.AppendChild(b.instance("LiveSet", true, 0))
	holder := &xmltree.Node{Name: "AlsctlSkeleton"}
	for _, t := range tags {
		if t != "LiveSet" {
			holder.AppendChild(b.instance(t, true, 0))
		}
		holder.AppendChild(b.instance(t, false, 0))
	}
	// Distinct list ids among the holder's children, and a NextPointeeId above
	// every pointee, so the fixture passes alsctl validate.
	for i, c := range holder.Children {
		for j, a := range c.Attrs {
			if a.Name == "Id" {
				c.Attrs[j].Raw = strconv.Itoa(i)
			}
		}
	}
	root.AppendChild(holder)
	root.Walk(func(n *xmltree.Node) bool {
		if n.Name == "NextPointeeId" {
			n.SetValue(strconv.FormatInt(b.pointee, 10))
		}
		return true
	})
	doc := &xmltree.Document{Prolog: []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"), Root: root, Epilog: []byte("\n"), Newline: "\n"}
	root.Walk(func(n *xmltree.Node) bool { n.ResetLayout(); return true })
	return doc.Bytes(), nil
}

func value(kind string, full bool) string {
	switch kind {
	case schema.KindBool:
		return strconv.FormatBool(!full)
	case schema.KindInt:
		if full {
			return "0"
		}
		return "1"
	case schema.KindFloat:
		if full {
			return "0.5"
		}
		return "1.25"
	}
	return ""
}

// instance builds one element. full includes optional children and
// attributes; depth stops runaway nesting of optional structures.
func (b *builder) instance(tag string, full bool, depth int) *xmltree.Node {
	e := b.sc.Elements[tag]
	n := &xmltree.Node{Name: tag}
	names := make([]string, 0, len(e.Attrs))
	for a := range e.Attrs {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		at := e.Attrs[a]
		if at.Presence < 1 && !full {
			continue
		}
		v := value(schema.ValueKind(a, at.Kind, at.Enum), full)
		if at.Kind == schema.KindString {
			v = ""
		}
		n.Attrs = append(n.Attrs, xmltree.Attr{Name: a, Raw: v})
	}
	for _, name := range e.Order {
		c := e.Children[name]
		if !c.Always() && (!full || depth > 0) {
			continue
		}
		n.AppendChild(b.child(name, c, full, depth))
	}
	return n
}

func (b *builder) child(name string, c *schema.Child, full bool, depth int) *xmltree.Node {
	kind := schema.ValueKind(name, c.Kind, c.Enum)
	switch {
	case c.Shape == schema.ShapeScalar:
		return &xmltree.Node{Name: name, Attrs: []xmltree.Attr{{Name: "Value", Raw: value(kind, full)}}}
	case c.Shape == schema.ShapeParam:
		p := &xmltree.Node{Name: name}
		p.AppendChild(&xmltree.Node{Name: "Manual", Attrs: []xmltree.Attr{{Name: "Value", Raw: value(kind, full)}}})
		t := &xmltree.Node{Name: "AutomationTarget", Attrs: []xmltree.Attr{{Name: "Id", Raw: strconv.FormatInt(b.pointee, 10)}}}
		b.pointee++
		t.AppendChild(&xmltree.Node{Name: "LockEnvelope", Attrs: []xmltree.Attr{{Name: "Value", Raw: "0"}}})
		p.AppendChild(t)
		return p
	case c.Shape == schema.ShapeList:
		l := &xmltree.Node{Name: name}
		var item *xmltree.Node
		if b.wrapped[c.Item] && depth < maxDepth {
			item = b.instance(c.Item, false, depth+1)
		} else {
			item = &xmltree.Node{Name: c.Item}
		}
		setID(item)
		l.AppendChild(item)
		return l
	case b.wrapped[name] && depth < maxDepth:
		return b.instance(name, false, depth+1)
	}
	return &xmltree.Node{Name: name}
}

func setID(n *xmltree.Node) {
	for i, a := range n.Attrs {
		if a.Name == "Id" {
			n.Attrs[i].Raw = "0"
			return
		}
	}
	n.Attrs = append([]xmltree.Attr{{Name: "Id", Raw: "0"}}, n.Attrs...)
}
