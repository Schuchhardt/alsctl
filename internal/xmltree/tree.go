// Package xmltree is a lossless DOM for the XML dialect that Ableton Live writes
// into .als, .adv and .adg files.
//
// Live's XML is a small subset of XML 1.0: a declaration, elements, attributes in
// double quotes, a handful of entity and character references, and text only in
// leaf elements that carry hex blobs (VstPreset Buffer, Live 8 Data). There are
// no comments, CDATA sections, processing instructions or DOCTYPEs in the files
// we have seen; the parser rejects them rather than silently dropping them.
//
// The tree keeps attribute values and leaf text in their escaped, on-disk form,
// so an unmodified document serializes back to the exact same bytes. Whitespace
// between elements is not stored: the writer regenerates it the way Live does
// (one tab per depth level, the document's own line ending).
package xmltree

import (
	"strconv"
	"strings"
)

// Attr is one attribute. Raw holds the value exactly as it appears between the
// quotes in the file, with entity and character references still escaped.
type Attr struct {
	Name string
	Raw  string
}

// Node is one element.
type Node struct {
	Name     string
	Attrs    []Attr
	Children []*Node
	Parent   *Node

	// Text is the raw (escaped) content of a leaf element, whitespace included.
	// It is only meaningful when HasText is true.
	Text    string
	HasText bool
	// ExplicitClose records that an empty element was written as <X></X>
	// rather than <X />.
	ExplicitClose bool

	// lead is the whitespace before this element's start tag and closeLead the
	// whitespace before its end tag, kept only when they differ from Live's
	// canonical layout (files edited by other tools). Nodes created or moved by
	// alsctl use the canonical layout.
	lead, closeLead       string
	hasLead, hasCloseLead bool
}

// ResetLayout drops any non-canonical whitespace recorded for n and its
// descendants, so they are written in Live's layout.
func (n *Node) ResetLayout() {
	n.Walk(func(x *Node) bool {
		x.lead, x.closeLead, x.hasLead, x.hasCloseLead = "", "", false, false
		return true
	})
}

// Document is a parsed file.
type Document struct {
	// Prolog is every byte before the root start tag (the XML declaration and
	// the line break after it).
	Prolog []byte
	Root   *Node
	// Epilog is every byte after the root end tag (Live writes one line break).
	Epilog []byte
	// Newline is the line ending used between elements: "\n" for Live 9 and
	// later, "\r\n" for sets saved by Live 8 on Windows.
	Newline string
}

// Attr returns the decoded value of the named attribute (none on a nil node,
// so n.Find(path).Value() is "" when the path is missing).
func (n *Node) Attr(name string) (string, bool) {
	if n == nil {
		return "", false
	}
	for _, a := range n.Attrs {
		if a.Name == name {
			return Unescape(a.Raw), true
		}
	}
	return "", false
}

// AttrRaw returns the raw (escaped) value of the named attribute.
func (n *Node) AttrRaw(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Raw, true
		}
	}
	return "", false
}

// SetAttr sets an attribute to a plain value, escaping it the way Live does.
// A new attribute is appended after the existing ones.
func (n *Node) SetAttr(name, value string) {
	raw := Escape(value)
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs[i].Raw = raw
			return
		}
	}
	n.Attrs = append(n.Attrs, Attr{Name: name, Raw: raw})
}

// Value is shorthand for the "Value" attribute that most Live leaves carry.
func (n *Node) Value() string {
	v, _ := n.Attr("Value")
	return v
}

// SetValue sets the "Value" attribute.
func (n *Node) SetValue(v string) { n.SetAttr("Value", v) }

// Int parses the named attribute as an integer.
func (n *Node) Int(name string) (int64, bool) {
	v, ok := n.AttrRaw(name)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(v, 10, 64)
	return i, err == nil
}

// Child returns the first direct child with the given name, or nil.
func (n *Node) Child(name string) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// ChildrenNamed returns the direct children with the given name.
func (n *Node) ChildrenNamed(name string) []*Node {
	if n == nil {
		return nil
	}
	var out []*Node
	for _, c := range n.Children {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// Find follows a slash-separated path of child names ("DeviceChain/Mixer/Volume")
// taking the first match at every step. It returns nil if any step is missing.
func (n *Node) Find(path string) *Node {
	cur := n
	for _, part := range strings.Split(path, "/") {
		if cur == nil {
			return nil
		}
		cur = cur.Child(part)
	}
	return cur
}

// FindAll follows a slash-separated path and returns every node that matches,
// branching at every step.
func (n *Node) FindAll(path string) []*Node {
	cur := []*Node{n}
	for _, part := range strings.Split(path, "/") {
		var next []*Node
		for _, c := range cur {
			next = append(next, c.ChildrenNamed(part)...)
		}
		if len(next) == 0 {
			return nil
		}
		cur = next
	}
	return cur
}

// Walk visits n and every descendant in document order. Returning false from
// fn skips the node's children.
func (n *Node) Walk(fn func(*Node) bool) {
	if !fn(n) {
		return
	}
	for _, c := range n.Children {
		c.Walk(fn)
	}
}

// Path returns the element names from the root to n, joined with "/".
func (n *Node) Path() string {
	var parts []string
	for c := n; c != nil; c = c.Parent {
		parts = append(parts, c.Name)
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "/")
}

// Index returns n's position among its parent's children, or -1.
func (n *Node) Index() int {
	if n.Parent == nil {
		return -1
	}
	for i, c := range n.Parent.Children {
		if c == n {
			return i
		}
	}
	return -1
}

// AppendChild adds c as the last child of n.
func (n *Node) AppendChild(c *Node) {
	c.Parent = n
	n.Children = append(n.Children, c)
}

// InsertChild adds c at position i among n's children.
func (n *Node) InsertChild(i int, c *Node) {
	c.Parent = n
	n.Children = append(n.Children, nil)
	copy(n.Children[i+1:], n.Children[i:])
	n.Children[i] = c
}

// RemoveChild detaches c from n. It reports whether c was a child.
func (n *Node) RemoveChild(c *Node) bool {
	for i, x := range n.Children {
		if x == c {
			n.Children = append(n.Children[:i], n.Children[i+1:]...)
			c.Parent = nil
			return true
		}
	}
	return false
}

// Clone returns a deep copy of n with no parent.
func (n *Node) Clone() *Node {
	c := &Node{
		Name:          n.Name,
		Text:          n.Text,
		HasText:       n.HasText,
		ExplicitClose: n.ExplicitClose,
	}
	// Layout is deliberately not copied: a clone lands at a new depth.
	if len(n.Attrs) > 0 {
		c.Attrs = append([]Attr(nil), n.Attrs...)
	}
	if len(n.Children) > 0 {
		c.Children = make([]*Node, len(n.Children))
		for i, ch := range n.Children {
			cc := ch.Clone()
			cc.Parent = c
			c.Children[i] = cc
		}
	}
	return c
}

// Escape encodes a plain value for an attribute or leaf text, the way Live 12
// does: the five XML specials as named references (Live writes &quot;, &amp;,
// &lt;, &gt;) and line breaks as &#x0A; / &#x0D;.
func Escape(s string) string {
	if !strings.ContainsAny(s, "&<>\"\n\r\t") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\n':
			b.WriteString("&#x0A;")
		case '\r':
			b.WriteString("&#x0D;")
		case '\t':
			b.WriteString("&#x09;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Unescape decodes entity and character references. Unknown references are
// left as they are.
func Unescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '&' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end := strings.IndexByte(s[i:], ';')
		if end < 0 {
			b.WriteString(s[i:])
			break
		}
		ref := s[i+1 : i+end]
		switch {
		case ref == "quot":
			b.WriteByte('"')
		case ref == "amp":
			b.WriteByte('&')
		case ref == "lt":
			b.WriteByte('<')
		case ref == "gt":
			b.WriteByte('>')
		case ref == "apos":
			b.WriteByte('\'')
		case strings.HasPrefix(ref, "#x") || strings.HasPrefix(ref, "#X"):
			if v, err := strconv.ParseUint(ref[2:], 16, 32); err == nil {
				b.WriteRune(rune(v))
			} else {
				b.WriteString(s[i : i+end+1])
			}
		case strings.HasPrefix(ref, "#"):
			if v, err := strconv.ParseUint(ref[1:], 10, 32); err == nil {
				b.WriteRune(rune(v))
			} else {
				b.WriteString(s[i : i+end+1])
			}
		default:
			b.WriteString(s[i : i+end+1])
		}
		i += end + 1
	}
	return b.String()
}
