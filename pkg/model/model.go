// Package model gives typed access to the elements of a Live 12 set.
//
// The wrappers in model_gen.go are generated from testdata/fixtures/skeleton12.xml,
// a synthetic fixture holding the structure of Live 12.0 elements with neutral
// values (see internal/gen/skeleton and `alsctl schema infer`).
// Each wrapper is a view over one XML element: reading never changes the
// document, and setters only rewrite the Value of an element that already
// exists. Nothing here creates or removes elements, so a wrapper cannot
// produce structure Live has not written itself.
//
//	set, _ := als.Open("Song.als")
//	for _, t := range set.Tracks() {
//		if mt, ok := model.AsMidiTrack(t.Node); ok {
//			if mix, ok := mt.DeviceChain(); ok { ... }
//		}
//	}
//
// Getters return ok=false when the element or value is missing or does not
// parse. Setters return an error wrapping ErrMissing when the element is not
// there.
package model

//go:generate go run ../../internal/gen/wrappers -fixture ../../testdata/fixtures/skeleton12.xml -out model_gen.go

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// ErrMissing is wrapped by setters when the element to change is absent.
var ErrMissing = errors.New("element missing")

// FormatFloat writes a number the way Live does: the shortest decimal that
// reads back to the same float64, never in exponent form, and integral values
// without a decimal part ("120", "0.5", "0.0003162277571").
func FormatFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// FormatBool writes "true" or "false".
func FormatBool(v bool) string { return strconv.FormatBool(v) }

// Param is an automatable parameter: an element with a Manual value and an
// AutomationTarget (Volume, Pan, On, Speaker, device parameters...).
type Param struct{ N *xmltree.Node }

// Float reads the Manual value as a number.
func (p Param) Float() (float64, bool) { return getFloat(p.N, "Manual") }

// SetFloat sets the Manual value.
func (p Param) SetFloat(v float64) error { return setValue(p.N, "Manual", FormatFloat(v)) }

// Bool reads the Manual value of an on/off parameter.
func (p Param) Bool() (bool, bool) { return getBool(p.N, "Manual") }

// SetBool sets the Manual value of an on/off parameter.
func (p Param) SetBool(v bool) error { return setValue(p.N, "Manual", FormatBool(v)) }

// AutomationTargetID is the id automation envelopes point to.
func (p Param) AutomationTargetID() (int64, bool) {
	return p.N.Child("AutomationTarget").Int("Id")
}

func valueOf(n *xmltree.Node, child string) (string, bool) {
	c := n.Child(child)
	if c == nil {
		return "", false
	}
	return c.Attr("Value")
}

func getString(n *xmltree.Node, child string) (string, bool) { return valueOf(n, child) }

func getInt(n *xmltree.Node, child string) (int64, bool) {
	v, ok := valueOf(n, child)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(v, 10, 64)
	return i, err == nil
}

func getFloat(n *xmltree.Node, child string) (float64, bool) {
	v, ok := valueOf(n, child)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	return f, err == nil
}

func getBool(n *xmltree.Node, child string) (bool, bool) {
	v, ok := valueOf(n, child)
	if !ok {
		return false, false
	}
	b, err := strconv.ParseBool(v)
	return b, err == nil && (v == "true" || v == "false")
}

func setValue(n *xmltree.Node, child, v string) error {
	c := n.Child(child)
	if c == nil {
		where := "<nil>"
		if n != nil {
			where = n.Path()
		}
		return fmt.Errorf("%s: no <%s>: %w", where, child, ErrMissing)
	}
	c.SetValue(v)
	return nil
}

func attrString(n *xmltree.Node, name string) (string, bool) {
	if n == nil {
		return "", false
	}
	return n.Attr(name)
}

func attrInt(n *xmltree.Node, name string) (int64, bool) {
	if n == nil {
		return 0, false
	}
	return n.Int(name)
}

func attrFloat(n *xmltree.Node, name string) (float64, bool) {
	v, ok := attrString(n, name)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	return f, err == nil
}

func attrBool(n *xmltree.Node, name string) (bool, bool) {
	v, ok := attrString(n, name)
	return v == "true", ok && (v == "true" || v == "false")
}

func setAttr(n *xmltree.Node, name, v string) error {
	if n == nil {
		return fmt.Errorf("<nil>: attribute %s: %w", name, ErrMissing)
	}
	if _, ok := n.Attr(name); !ok {
		return fmt.Errorf("%s: no attribute %s: %w", n.Path(), name, ErrMissing)
	}
	n.SetAttr(name, v)
	return nil
}

// children returns the element children of n's child named list.
func children(n *xmltree.Node, list string) []*xmltree.Node {
	c := n.Child(list)
	if c == nil {
		return nil
	}
	return c.Children
}

func formatInt(v int64) string { return strconv.FormatInt(v, 10) }
