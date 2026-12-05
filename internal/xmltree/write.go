package xmltree

import (
	"bytes"
	"io"
)

// Bytes serializes the document in Live's layout: one element per line,
// indented with one tab per level, attributes separated by single spaces and
// empty elements written as <Name ... />.
func (d *Document) Bytes() []byte {
	var buf bytes.Buffer
	buf.Grow(1 << 20)
	_ = d.Write(&buf)
	return buf.Bytes()
}

// Write serializes the document to w.
func (d *Document) Write(w io.Writer) error {
	bw := &writer{nl: d.Newline}
	if bw.nl == "" {
		bw.nl = "\n"
	}
	bw.buf = append(bw.buf, d.Prolog...)
	bw.node(d.Root, 0, false)
	bw.buf = append(bw.buf, d.Epilog...)
	_, err := w.Write(bw.buf)
	return err
}

// NodeBytes serializes a single subtree at the given depth, without a trailing
// line break. It is useful for diffs and debugging.
func NodeBytes(n *Node, depth int, newline string) []byte {
	if newline == "" {
		newline = "\n"
	}
	bw := &writer{nl: newline}
	bw.node(n, depth, true)
	return bw.buf
}

type writer struct {
	buf []byte
	nl  string
}

func (w *writer) indent(depth int) {
	for i := 0; i < depth; i++ {
		w.buf = append(w.buf, '\t')
	}
}

// node writes n. The whitespace before its start tag is written by the caller.
func (w *writer) node(n *Node, depth int, indentFirst bool) {
	if indentFirst {
		w.indent(depth)
	}
	w.buf = append(w.buf, '<')
	w.buf = append(w.buf, n.Name...)
	for _, a := range n.Attrs {
		w.buf = append(w.buf, ' ')
		w.buf = append(w.buf, a.Name...)
		w.buf = append(w.buf, '=', '"')
		w.buf = append(w.buf, a.Raw...)
		w.buf = append(w.buf, '"')
	}
	switch {
	case len(n.Children) > 0:
		w.buf = append(w.buf, '>')
		for _, c := range n.Children {
			if c.hasLead {
				w.buf = append(w.buf, c.lead...)
			} else {
				w.buf = append(w.buf, w.nl...)
				w.indent(depth + 1)
			}
			w.node(c, depth+1, false)
		}
		if n.hasCloseLead {
			w.buf = append(w.buf, n.closeLead...)
		} else {
			w.buf = append(w.buf, w.nl...)
			w.indent(depth)
		}
		w.closeTag(n.Name)
	case n.HasText:
		w.buf = append(w.buf, '>')
		w.buf = append(w.buf, n.Text...)
		w.closeTag(n.Name)
	case n.ExplicitClose:
		w.buf = append(w.buf, '>')
		w.closeTag(n.Name)
	default:
		w.buf = append(w.buf, ' ', '/', '>')
	}
}

func (w *writer) closeTag(name string) {
	w.buf = append(w.buf, '<', '/')
	w.buf = append(w.buf, name...)
	w.buf = append(w.buf, '>')
}
