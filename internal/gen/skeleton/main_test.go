package main

import (
	"os"
	"regexp"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// The committed skeleton must hold structure only: every value is one of the
// neutral values Build writes, or a number it allocates (ids).
func TestCommittedSkeletonIsNeutral(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/fixtures/skeleton12.xml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := xmltree.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	neutral := map[string]bool{"": true, "true": true, "false": true, "0": true, "1": true, "0.5": true, "1.25": true}
	digits := regexp.MustCompile(`^[0-9]+$`)
	root := map[string]bool{"MajorVersion": true, "MinorVersion": true, "Creator": true}
	doc.Root.Walk(func(n *xmltree.Node) bool {
		if n.HasText {
			t.Errorf("%s holds text", n.Path())
		}
		for _, a := range n.Attrs {
			v, _ := n.Attr(a.Name)
			switch {
			case n == doc.Root && root[a.Name]:
			case neutral[v]:
			case (a.Name == "Id" || n.Name == "NextPointeeId") && digits.MatchString(v):
			default:
				t.Errorf("%s @%s=%q is not a neutral value", n.Path(), a.Name, v)
			}
		}
		return true
	})
}
