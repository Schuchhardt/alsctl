package schema

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

// Change is one difference between two schemas.
type Change struct {
	Element string `json:"element"`
	What    string `json:"what"`
	Detail  string `json:"detail"`
}

func (c Change) String() string {
	if c.Detail == "" {
		return c.Element + ": " + c.What
	}
	return c.Element + ": " + c.What + " " + c.Detail
}

// Diff lists structural differences from a to b. Presence changes are
// reported only when a child or attribute switches between always present and
// optional.
func Diff(a, b *Schema) []Change {
	var out []Change
	add := func(el, what, detail string) { out = append(out, Change{el, what, detail}) }
	for _, tag := range sortedKeys(a.Elements, b.Elements) {
		ea, eb := a.Elements[tag], b.Elements[tag]
		switch {
		case ea == nil:
			add(tag, "element added", "")
			continue
		case eb == nil:
			add(tag, "element removed", "")
			continue
		}
		for _, name := range sortedKeys(ea.Attrs, eb.Attrs) {
			x, y := ea.Attrs[name], eb.Attrs[name]
			switch {
			case x == nil:
				add(tag, "attribute added", name+" ("+y.Kind+")")
			case y == nil:
				add(tag, "attribute removed", name)
			case x.Kind != y.Kind:
				add(tag, "attribute kind", fmt.Sprintf("%s: %s -> %s", name, x.Kind, y.Kind))
			}
		}
		for _, name := range sortedKeys(ea.Children, eb.Children) {
			x, y := ea.Children[name], eb.Children[name]
			switch {
			case x == nil:
				add(tag, "child added", name+" ("+describe(y)+")")
			case y == nil:
				add(tag, "child removed", name)
			default:
				if describe(x) != describe(y) {
					add(tag, "child shape", fmt.Sprintf("%s: %s -> %s", name, describe(x), describe(y)))
				}
				if x.Always() != y.Always() {
					add(tag, "child presence", fmt.Sprintf("%s: %s -> %s", name, presence(x), presence(y)))
				}
			}
		}
	}
	return out
}

func describe(c *Child) string {
	switch c.Shape {
	case ShapeScalar:
		return "scalar " + c.Kind
	case ShapeList:
		return "list of " + c.Item
	case ShapeParam:
		return "param " + c.Kind
	}
	return c.Shape
}

func presence(c *Child) string {
	if c.Always() {
		return "always"
	}
	return "optional"
}

func sortedKeys[V any](a, b map[string]V) []string {
	seen := map[string]bool{}
	var keys []string
	for k := range a {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for k := range b {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// Check compares a set with the schema inferred for its Live version and
// reports elements, children and values the schema has never seen.
//
// A schema only knows what its source sets contained, so findings are leads,
// not proof of corruption: "unknown child" in a set Live wrote itself usually
// means the corpus lacked that feature. Severity is at most medium.
func Check(set *als.LiveSet, s *Schema) []validate.Finding {
	var out []validate.Finding
	const maxPerCode = 50
	counts := map[string]int{}
	add := func(sev validate.Severity, code, msg string, n *xmltree.Node) {
		counts[code]++
		if counts[code] <= maxPerCode {
			out = append(out, validate.Finding{Severity: sev, Code: code, Message: msg, Path: n.Path()})
		}
	}
	if v := VersionOf(set); v.Minor != s.Live.Minor {
		out = append(out, validate.Finding{Severity: validate.Info, Code: "schema_version",
			Message: fmt.Sprintf("set is Live %s, schema is %s", v.Minor, s.Live.Minor)})
	}
	set.Doc.Root.Walk(func(n *xmltree.Node) bool {
		e := s.Elements[n.Name]
		if e == nil {
			add(validate.Low, "schema_unknown_element", "element <"+n.Name+"> not in schema", n)
			return false
		}
		for _, a := range n.Attrs {
			at := e.Attrs[a.Name]
			if at == nil {
				add(validate.Low, "schema_unknown_attr", "attribute "+a.Name+" not in schema for <"+n.Name+">", n)
				continue
			}
			v, _ := n.Attr(a.Name)
			kindFinding(add, n, n.Name+" "+a.Name, v, at.Kind, "schema_attr_kind")
		}
		for name, at := range e.Attrs {
			if at.Presence >= 1 {
				if _, ok := n.Attr(name); !ok {
					add(validate.Medium, "schema_missing_attr", "<"+n.Name+"> lacks attribute "+name, n)
				}
			}
		}
		have := map[string]int{}
		for _, c := range n.Children {
			have[c.Name]++
			ch := e.Children[c.Name]
			if ch == nil {
				add(validate.Low, "schema_unknown_child", "<"+c.Name+"> not seen inside <"+n.Name+">", c)
				continue
			}
			if ch.Shape == ShapeScalar {
				if v, ok := c.Attr("Value"); ok {
					kindFinding(add, c, c.Name+" Value", v, ch.Kind, "schema_value_kind")
				}
			}
		}
		for name, ch := range e.Children {
			if ch.Always() && have[name] == 0 {
				add(validate.Medium, "schema_missing_child", "<"+n.Name+"> lacks <"+name+">", n)
			}
		}
		return true
	})
	for code, n := range counts {
		if n > maxPerCode {
			out = append(out, validate.Finding{Severity: validate.Info, Code: code,
				Message: fmt.Sprintf("%d more %s findings not listed", n-maxPerCode, code)})
		}
	}
	return out
}

// kindFinding reports a value outside the inferred kind. A fractional value
// where the corpus only had integers is low severity: the corpus may simply
// never have held a fractional value there (tempo 120 vs 128.5).
func kindFinding(add func(validate.Severity, string, string, *xmltree.Node), n *xmltree.Node, what, v, kind, code string) {
	if fits(v, kind) {
		return
	}
	if kind == KindInt && fits(v, KindFloat) {
		if f, _ := strconv.ParseFloat(v, 64); f == math.Trunc(f) {
			add(validate.Info, "schema_number_format", fmt.Sprintf("<%s> is written %s; Live writes integral values without a decimal part", what, v), n)
			return
		}
		add(validate.Low, "schema_fractional", fmt.Sprintf("<%s> is %s; the corpus only had integers", what, v), n)
		return
	}
	add(validate.Medium, code, fmt.Sprintf("<%s> is not %s", what, kind), n)
}

func fits(v, kind string) bool {
	switch kind {
	case KindBool:
		return v == "true" || v == "false"
	case KindInt:
		_, err := strconv.ParseInt(v, 10, 64)
		return err == nil
	case KindFloat:
		_, err := strconv.ParseFloat(v, 64)
		return err == nil
	}
	return true
}
