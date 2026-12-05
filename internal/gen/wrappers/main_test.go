package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/schema"
)

// The committed wrappers must be what the committed schema generates.
func TestGeneratedUpToDate(t *testing.T) {
	sc, err := FromFixture("../../../testdata/fixtures/skeleton12.xml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Generate(sc, "model", DefaultTags)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../../pkg/model/model_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("pkg/model/model_gen.go is stale: run go generate ./pkg/model")
	}
}

func TestGenerateRejectsUnknownTags(t *testing.T) {
	sc := &schema.Schema{Format: schema.FormatVersion, Elements: map[string]*schema.Element{"Mixer": {}}}
	if _, err := Generate(sc, "model", []string{"Mixer", "Nope"}); err == nil {
		t.Fatal("unknown tag accepted")
	}
	sc.Elements["Param"] = &schema.Element{}
	if _, err := Generate(sc, "model", []string{"Param"}); err == nil {
		t.Fatal("tag clashing with a hand-written name accepted")
	}
}
