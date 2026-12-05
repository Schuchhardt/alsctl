// Package schema infers the structure of Live sets from real files.
//
// Ableton does not publish a schema for .als files. Infer walks sets saved by
// one Live version and records, per element tag: which attributes it carries
// and their value kind, which children it has, how often, in which order and
// with which shape (scalar, automatable parameter, list, struct). It never
// records string values, so an inferred schema contains no track names, clip
// names, sample paths or other user text.
package schema

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// FormatVersion is bumped when the JSON layout changes.
const FormatVersion = 1

// Value kinds.
const (
	KindBool   = "bool"
	KindInt    = "int"
	KindFloat  = "float"
	KindString = "string"
)

// Child shapes.
const (
	ShapeScalar = "scalar" // only a Value attribute; Kind says its type
	ShapeParam  = "param"  // automatable parameter: Manual + AutomationTarget
	ShapeList   = "list"   // children of one tag carrying Id; Item names it
	ShapeStruct = "struct" // other elements
	ShapeEmpty  = "empty"  // no attributes and no children in every occurrence seen
	ShapeMixed  = "mixed"  // shapes differ between occurrences
)

// Schema is the inferred structure of the sets of one Live version.
type Schema struct {
	Format   int                 `json:"format"`
	Live     LiveVersion         `json:"live"`
	Sets     int                 `json:"sets,omitempty"`
	Elements map[string]*Element `json:"elements"`
}

// LiveVersion identifies the writer, from the root <Ableton> element.
type LiveVersion struct {
	Major   string `json:"major"`
	Minor   string `json:"minor"`
	Creator string `json:"creator"`
}

// Key is the file-name-friendly version key, e.g. "12.0_12049".
func (v LiveVersion) Key() string { return v.Minor }

// Element describes every element with a given tag, in any context.
type Element struct {
	Count    int               `json:"count,omitempty"`
	Attrs    map[string]*Attr  `json:"attrs,omitempty"`
	Children map[string]*Child `json:"children,omitempty"`
	// Order is the order children appear in, merged over all occurrences.
	Order []string `json:"order,omitempty"`
	Text  bool     `json:"text,omitempty"`
}

// Attr describes one attribute of an element.
type Attr struct {
	Kind string `json:"kind"`
	// Presence is the fraction of the element's occurrences carrying it.
	Presence float64  `json:"presence"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	// Enum lists the values of small closed integer or boolean sets.
	Enum []string `json:"enum,omitempty"`

	acc kindAcc
}

// Child describes a child tag as seen inside one parent tag.
type Child struct {
	// Presence is the fraction of parents holding at least one.
	Presence float64 `json:"presence"`
	Min      int     `json:"min"`
	Max      int     `json:"max"`
	Shape    string  `json:"shape"`
	// Kind is the Value kind of a scalar child, or of the Manual value of a
	// param child.
	Kind string `json:"kind,omitempty"`
	// Item is the tag of a list child's items.
	Item string `json:"item,omitempty"`
	// Enum lists the values of a scalar or param child with a small closed
	// integer or boolean set, like Attr.Enum.
	Enum []string `json:"enum,omitempty"`

	parents int
	acc     kindAcc
}

// NumericKind is the Go-facing kind of a value: an integer kind seen with a
// single distinct value (Probability="1", VelocityDeviation="0") is not
// evidence of an integer type, so it is widened to float.
func NumericKind(kind string, enum []string) string {
	if kind == KindInt && len(enum) == 1 {
		return KindFloat
	}
	return kind
}

// ValueKind is NumericKind, except for identifiers (Id, LomId, LomIdView,
// NextPointeeId, TrackGroupId, NoteId...), which stay integers even when a
// corpus only ever held one value (LomId is always 0).
func ValueKind(name, kind string, enum []string) string {
	if kind == KindInt && (strings.HasSuffix(name, "Id") || strings.HasSuffix(name, "IdView")) {
		return KindInt
	}
	return NumericKind(kind, enum)
}

// Always reports whether every parent seen had this child.
func (c *Child) Always() bool { return c.Presence >= 1 }

// kindAcc narrows a value kind over observations and collects a small enum.
type kindAcc struct {
	seen            int
	notBool, notInt bool
	notNum          bool
	min, max        float64
	distinct        map[string]bool
	tooManyDistinct bool
}

const maxEnum = 12

func (k *kindAcc) add(v string) {
	k.seen++
	if v != "true" && v != "false" {
		k.notBool = true
	}
	if _, err := strconv.ParseInt(v, 10, 64); err != nil {
		k.notInt = true
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		k.notNum = true
	} else {
		if k.seen == 1 || f < k.min {
			k.min = f
		}
		if k.seen == 1 || f > k.max {
			k.max = f
		}
	}
	// Only integers and booleans can be enum values: never user text.
	if !k.tooManyDistinct && (!k.notInt || !k.notBool) {
		if k.distinct == nil {
			k.distinct = map[string]bool{}
		}
		k.distinct[v] = true
		if len(k.distinct) > maxEnum {
			k.tooManyDistinct, k.distinct = true, nil
		}
	}
}

func (k *kindAcc) kind() string {
	switch {
	case k.seen == 0:
		return ""
	case !k.notBool:
		return KindBool
	case !k.notInt:
		return KindInt
	case !k.notNum:
		return KindFloat
	default:
		return KindString
	}
}

func (k *kindAcc) bounds() (min, max *float64, enum []string) {
	kind := k.kind()
	if kind == KindInt || kind == KindFloat {
		a, b := k.min, k.max
		min, max = &a, &b
	}
	if (kind == KindInt || kind == KindBool) && !k.tooManyDistinct && len(k.distinct) > 0 {
		for v := range k.distinct {
			enum = append(enum, v)
		}
		sort.Slice(enum, func(i, j int) bool {
			a, ea := strconv.ParseInt(enum[i], 10, 64)
			b, eb := strconv.ParseInt(enum[j], 10, 64)
			if ea == nil && eb == nil {
				return a < b
			}
			return enum[i] < enum[j]
		})
	}
	return
}

// Inferrer accumulates sets of one Live version.
type Inferrer struct {
	s *Schema
}

// NewInferrer starts a schema for the given version.
func NewInferrer(v LiveVersion) *Inferrer {
	return &Inferrer{s: &Schema{Format: FormatVersion, Live: v, Elements: map[string]*Element{}}}
}

// VersionOf reads the version of a set.
func VersionOf(set *als.LiveSet) LiveVersion {
	return LiveVersion{Major: set.Version.MajorVersion, Minor: set.Version.MinorVersion, Creator: set.Version.Creator}
}

// Add records one set. It must be of the inferrer's version.
func (in *Inferrer) Add(set *als.LiveSet) error {
	if v := VersionOf(set); v.Minor != in.s.Live.Minor || v.Major != in.s.Live.Major {
		return fmt.Errorf("set is Live %s/%s, schema is %s/%s", v.Major, v.Minor, in.s.Live.Major, in.s.Live.Minor)
	}
	in.s.Sets++
	in.visit(set.Doc.Root)
	return nil
}

func (in *Inferrer) element(tag string) *Element {
	e := in.s.Elements[tag]
	if e == nil {
		e = &Element{Attrs: map[string]*Attr{}, Children: map[string]*Child{}}
		in.s.Elements[tag] = e
	}
	return e
}

func (in *Inferrer) visit(n *xmltree.Node) {
	e := in.element(n.Name)
	e.Count++
	if n.HasText {
		e.Text = true
	}
	for _, a := range n.Attrs {
		at := e.Attrs[a.Name]
		if at == nil {
			at = &Attr{}
			e.Attrs[a.Name] = at
		}
		v, _ := n.Attr(a.Name)
		at.acc.add(v)
	}
	counts := map[string]int{}
	var seq []string
	for _, c := range n.Children {
		if counts[c.Name] == 0 {
			seq = append(seq, c.Name)
		}
		counts[c.Name]++
		ch := e.Children[c.Name]
		if ch == nil {
			ch = &Child{Min: -1}
			e.Children[c.Name] = ch
		}
		ch.observe(c)
		in.visit(c)
	}
	for tag, k := range counts {
		ch := e.Children[tag]
		ch.parents++
		if k > ch.Max {
			ch.Max = k
		}
		if ch.Min == -1 || k < ch.Min {
			ch.Min = k
		}
	}
	e.Order = mergeOrder(e.Order, seq)
}

// observe folds one occurrence of the child into its shape.
func (c *Child) observe(n *xmltree.Node) {
	shape, item := shapeOf(n)
	switch shape {
	case ShapeScalar:
		v, _ := n.Attr("Value")
		c.acc.add(v)
	case ShapeParam:
		if v, ok := n.Child("Manual").Attr("Value"); ok {
			c.acc.add(v)
		}
	}
	switch {
	case c.Shape == "":
		c.Shape, c.Item = shape, item
	case c.Shape == shape && c.Item == item:
	case c.Shape == ShapeEmpty && (shape == ShapeList || shape == ShapeStruct):
		c.Shape, c.Item = shape, item
	case shape == ShapeEmpty && (c.Shape == ShapeList || c.Shape == ShapeStruct):
	default:
		c.Shape, c.Item = ShapeMixed, ""
	}
}

func shapeOf(n *xmltree.Node) (shape, item string) {
	if len(n.Children) == 0 {
		if len(n.Attrs) == 1 && n.Attrs[0].Name == "Value" {
			return ShapeScalar, ""
		}
		if len(n.Attrs) == 0 && !n.HasText {
			return ShapeEmpty, ""
		}
		return ShapeStruct, ""
	}
	if n.Child("Manual") != nil && n.Child("AutomationTarget") != nil {
		return ShapeParam, ""
	}
	first := n.Children[0].Name
	list := true
	for _, c := range n.Children {
		if _, ok := c.Attr("Id"); c.Name != first || !ok {
			list = false
			break
		}
	}
	if list {
		return ShapeList, first
	}
	return ShapeStruct, ""
}

// mergeOrder inserts the tags of seq missing from order right after the
// previous tag of seq, keeping both orders where they agree.
func mergeOrder(order, seq []string) []string {
	pos := map[string]int{}
	for i, t := range order {
		pos[t] = i
	}
	prev := -1
	for _, t := range seq {
		if i, ok := pos[t]; ok {
			prev = i
			continue
		}
		at := prev + 1
		order = append(order, "")
		copy(order[at+1:], order[at:])
		order[at] = t
		for k, v := range pos {
			if v >= at {
				pos[k] = v + 1
			}
		}
		pos[t] = at
		prev = at
	}
	return order
}

// Schema finalizes and returns the inferred schema.
func (in *Inferrer) Schema() *Schema {
	for _, e := range in.s.Elements {
		for _, a := range e.Attrs {
			a.Kind = a.acc.kind()
			a.Presence = ratio(a.acc.seen, e.Count)
			a.Min, a.Max, a.Enum = a.acc.bounds()
		}
		for _, c := range e.Children {
			c.Presence = ratio(c.parents, e.Count)
			if c.parents < e.Count {
				c.Min = 0
			}
			if c.Shape == ShapeScalar || c.Shape == ShapeParam {
				c.Kind = c.acc.kind()
				_, _, c.Enum = c.acc.bounds()
			}
		}
	}
	return in.s
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return math.Round(float64(a)/float64(b)*10000) / 10000
}

// InferAll groups sets by Live version and infers one schema per version.
func InferAll(sets []*als.LiveSet) []*Schema {
	byKey := map[string]*Inferrer{}
	var keys []string
	for _, s := range sets {
		v := VersionOf(s)
		k := v.Major + "/" + v.Minor
		in := byKey[k]
		if in == nil {
			in = NewInferrer(v)
			byKey[k] = in
			keys = append(keys, k)
		}
		_ = in.Add(s)
	}
	sort.Strings(keys)
	var out []*Schema
	for _, k := range keys {
		out = append(out, byKey[k].Schema())
	}
	return out
}

// Public returns a copy without occurrence counts, for publishing a schema
// inferred from private sets: what remains is structure, kinds, presence
// ratios and child counts per parent.
func (s *Schema) Public() *Schema {
	b, _ := json.Marshal(s)
	var c Schema
	_ = json.Unmarshal(b, &c)
	c.Sets = 0
	for _, e := range c.Elements {
		e.Count = 0
	}
	return &c
}

// Subset keeps only the given element tags.
func (s *Schema) Subset(tags []string) *Schema {
	c := *s
	c.Elements = map[string]*Element{}
	for _, t := range tags {
		if e := s.Elements[t]; e != nil {
			c.Elements[t] = e
		}
	}
	return &c
}

// Save writes the schema as indented JSON.
func (s *Schema) Save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Load reads a schema file.
func Load(path string) (*Schema, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Schema
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s.Format != FormatVersion {
		return nil, fmt.Errorf("%s: schema format %d, want %d", path, s.Format, FormatVersion)
	}
	return &s, nil
}
