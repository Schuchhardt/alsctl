package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "../../testdata/fixtures/minimal12.xml"

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	root := newRoot(&out, &errb)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestInspectJSON(t *testing.T) {
	out, err := run(t, "inspect", "--json", fixture)
	if err != nil {
		t.Fatal(err)
	}
	var r inspectResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if r.Tempo != 120 || len(r.Tracks) != 3 || r.Counts["midi_notes"] != 2 || r.TimeSignature != "4/4" {
		t.Fatalf("%+v", r)
	}
}

func TestValidateExitCodes(t *testing.T) {
	if _, err := run(t, "validate", fixture); err != nil {
		t.Fatalf("clean fixture: %v", err)
	}
	b, _ := os.ReadFile(fixture)
	bad := strings.Replace(string(b), `<NextPointeeId Value="1010" />`, `<NextPointeeId Value="5" />`, 1)
	path := filepath.Join(t.TempDir(), "bad.xml")
	if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "validate", path)
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 1 {
		t.Fatalf("err = %v, want exit 1", err)
	}
	if !strings.Contains(out, "next_pointee_id") {
		t.Fatalf("output: %s", out)
	}
}

func TestDebugRoundtrip(t *testing.T) {
	out, err := run(t, "debug", "roundtrip", fixture)
	if err != nil || !strings.HasPrefix(out, "identical") {
		t.Fatalf("%q %v", out, err)
	}
}
