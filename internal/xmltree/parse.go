package xmltree

import (
	"bytes"
	"fmt"
)

// SyntaxError reports a construct the parser does not accept, with the byte
// offset where it was found.
type SyntaxError struct {
	Offset int
	Msg    string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("xmltree: offset %d: %s", e.Offset, e.Msg)
}

type parser struct {
	b     []byte
	names map[string]string // interned element and attribute names
}

func (p *parser) errf(off int, format string, a ...any) error {
	return &SyntaxError{Offset: off, Msg: fmt.Sprintf(format, a...)}
}

func (p *parser) intern(b []byte) string {
	if s, ok := p.names[string(b)]; ok { // no allocation for the lookup
		return s
	}
	s := string(b)
	p.names[s] = s
	return s
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func isNameByte(c byte) bool {
	return c == '_' || c == '.' || c == '-' || c == ':' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c >= 0x80
}

func allSpace(b []byte) bool {
	for _, c := range b {
		if !isSpace(c) {
			return false
		}
	}
	return true
}

// Parse reads a document. The input must be the decompressed XML.
func Parse(data []byte) (*Document, error) {
	p := &parser{b: data, names: make(map[string]string, 4096)}
	doc := &Document{Newline: "\n"}

	// Prolog: optional BOM-free declaration and whitespace up to the root tag.
	i := 0
	for {
		for i < len(data) && isSpace(data[i]) {
			i++
		}
		if i >= len(data) {
			return nil, p.errf(i, "no root element")
		}
		if data[i] != '<' {
			return nil, p.errf(i, "unexpected text before the root element")
		}
		if bytes.HasPrefix(data[i:], []byte("<?")) {
			end := bytes.Index(data[i:], []byte("?>"))
			if end < 0 {
				return nil, p.errf(i, "unterminated declaration")
			}
			i += end + 2
			continue
		}
		if bytes.HasPrefix(data[i:], []byte("<!")) {
			return nil, p.errf(i, "comments, CDATA and DOCTYPE are not supported")
		}
		break
	}
	doc.Prolog = data[:i:i]
	if bytes.Contains(doc.Prolog, []byte("\r\n")) {
		doc.Newline = "\r\n"
	}

	type frame struct {
		n            *Node
		contentStart int // where this element's content (text or whitespace) began
	}
	var stack []frame

	for i < len(data) {
		if data[i] != '<' {
			// Content: find the next tag; check it against the open element.
			next := bytes.IndexByte(data[i:], '<')
			if len(stack) == 0 {
				// After the root: the epilog must be whitespace.
				if !allSpace(data[i:]) {
					return nil, p.errf(i, "text after the root element")
				}
				doc.Epilog = data[i:]
				return doc, nil
			}
			if next < 0 {
				return nil, p.errf(i, "unexpected end of document inside <%s>", stack[len(stack)-1].n.Name)
			}
			i += next
			continue
		}
		if i+1 < len(data) && (data[i+1] == '!' || data[i+1] == '?') {
			return nil, p.errf(i, "comments, CDATA, processing instructions and DOCTYPE are not supported")
		}

		if i+1 < len(data) && data[i+1] == '/' {
			// End tag.
			j := i + 2
			for j < len(data) && isNameByte(data[j]) {
				j++
			}
			name := data[i+2 : j]
			for j < len(data) && isSpace(data[j]) {
				j++
			}
			if j >= len(data) || data[j] != '>' {
				return nil, p.errf(i, "malformed end tag")
			}
			if len(stack) == 0 {
				return nil, p.errf(i, "end tag </%s> without a start tag", name)
			}
			top := stack[len(stack)-1]
			if top.n.Name != string(name) {
				return nil, p.errf(i, "end tag </%s> does not match <%s>", name, top.n.Name)
			}
			content := data[top.contentStart:i]
			if len(top.n.Children) == 0 {
				if len(content) > 0 {
					top.n.Text = string(content)
					top.n.HasText = true
				} else {
					top.n.ExplicitClose = true
				}
			} else if !allSpace(content) {
				return nil, p.errf(top.contentStart, "mixed content in <%s> is not supported", top.n.Name)
			} else if want := canonical(doc.Newline, len(stack)-1); string(content) != want {
				top.n.closeLead, top.n.hasCloseLead = string(content), true
			}
			stack = stack[:len(stack)-1]
			i = j + 1
			if len(stack) > 0 {
				stack[len(stack)-1].contentStart = i
			} else {
				// Root closed: whatever follows is the epilog.
				if !allSpace(data[i:]) {
					return nil, p.errf(i, "text after the root element")
				}
				doc.Epilog = data[i:]
				return doc, nil
			}
			continue
		}

		// Start tag. Content before it, inside the parent, must be whitespace.
		var lead []byte
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			lead = data[top.contentStart:i]
			if !allSpace(lead) {
				return nil, p.errf(top.contentStart, "mixed content in <%s> is not supported", top.n.Name)
			}
		} else if doc.Root != nil {
			return nil, p.errf(i, "more than one root element")
		}
		j := i + 1
		for j < len(data) && isNameByte(data[j]) {
			j++
		}
		if j == i+1 {
			return nil, p.errf(i, "malformed start tag")
		}
		n := &Node{Name: p.intern(data[i+1 : j])}
		selfClose := false
		for {
			for j < len(data) && isSpace(data[j]) {
				j++
			}
			if j >= len(data) {
				return nil, p.errf(i, "unterminated start tag <%s>", n.Name)
			}
			if data[j] == '>' {
				j++
				break
			}
			if data[j] == '/' {
				if j+1 >= len(data) || data[j+1] != '>' {
					return nil, p.errf(j, "malformed empty-element tag")
				}
				selfClose = true
				j += 2
				break
			}
			k := j
			for k < len(data) && isNameByte(data[k]) {
				k++
			}
			if k == j || k >= len(data) || data[k] != '=' {
				return nil, p.errf(j, "malformed attribute in <%s>", n.Name)
			}
			aname := p.intern(data[j:k])
			k++
			if k >= len(data) || (data[k] != '"' && data[k] != '\'') {
				return nil, p.errf(k, "attribute %s of <%s> is not quoted", aname, n.Name)
			}
			q := data[k]
			end := bytes.IndexByte(data[k+1:], q)
			if end < 0 {
				return nil, p.errf(k, "unterminated attribute value")
			}
			if q != '"' {
				return nil, p.errf(k, "single-quoted attribute values are not supported")
			}
			n.Attrs = append(n.Attrs, Attr{Name: aname, Raw: string(data[k+1 : k+1+end])})
			j = k + 1 + end + 1
		}
		if len(stack) > 0 {
			parent := stack[len(stack)-1].n
			n.Parent = parent
			parent.Children = append(parent.Children, n)
			if want := canonical(doc.Newline, len(stack)); string(lead) != want {
				n.lead, n.hasLead = string(lead), true
			}
		} else {
			doc.Root = n
		}
		i = j
		if selfClose {
			if len(stack) > 0 {
				stack[len(stack)-1].contentStart = i
			} else {
				if !allSpace(data[i:]) {
					return nil, p.errf(i, "text after the root element")
				}
				doc.Epilog = data[i:]
				return doc, nil
			}
		} else {
			stack = append(stack, frame{n: n, contentStart: i})
		}
	}
	if len(stack) > 0 {
		return nil, p.errf(len(data), "unexpected end of document inside <%s>", stack[len(stack)-1].n.Name)
	}
	return nil, p.errf(len(data), "no root element")
}

// canonical returns Live's whitespace before a tag at the given depth.
func canonical(nl string, depth int) string {
	const tabs = "\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t\t"
	if depth <= len(tabs) {
		return nl + tabs[:depth]
	}
	b := []byte(nl)
	for i := 0; i < depth; i++ {
		b = append(b, '\t')
	}
	return string(b)
}
