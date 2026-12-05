package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/ops"
)

func TestTemplatesAndDevicesCLI(t *testing.T) {
	t.Setenv("ALSCTL_TEMPLATES", t.TempDir())
	if out, err := run(t, "templates", "import", song, "--track", "Kick", "--track", "Vox"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := run(t, "templates", "import", song, "--track", "Kick"); err == nil {
		t.Fatal("re-import without --overwrite")
	}
	out, err := run(t, "templates", "list", "--json", "--kind", "track")
	if err != nil {
		t.Fatal(err)
	}
	var tl []struct{ Name string }
	if err := json.Unmarshal([]byte(out), &tl); err != nil || len(tl) != 2 {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := run(t, "templates", "show", "Vox - Compressor2"); err != nil || !strings.Contains(out, "song12.xml") {
		t.Fatalf("%v %s", err, out)
	}

	dir := t.TempDir()
	a := filepath.Join(dir, "a.als")
	fxp := filepath.Join(dir, "p.fxp")
	chunk := []byte("not a real preset")
	b := make([]byte, 60+len(chunk))
	copy(b, "CcnK")
	copy(b[8:], "FPCh")
	binary.BigEndian.PutUint32(b[16:], 1179014196)
	copy(b[28:], "Pad")
	binary.BigEndian.PutUint32(b[56:], uint32(len(chunk)))
	copy(b[60:], chunk)
	if err := os.WriteFile(fxp, b, 0o644); err != nil {
		t.Fatal(err)
	}
	steps := [][]string{
		{"track", "add", song, "Kick", "--name", "Kick 2", "-o", a, "--force"},
		{"device", "add", a, "Hat", "Vox - Compressor2", "--in-place", "--force"},
		{"device", "set", a, "Vox", "Eq8", "Bands.0/ParameterA/Gain=-3", "On=false", "--in-place", "--force"},
		{"device", "preset", a, "Kick", "Synth", fxp, "--in-place", "--force"},
		{"device", "rm", a, "Kick", "Limiter", "--delete-automation", "--in-place", "--force"},
	}
	for _, st := range steps {
		if out, err := run(t, st...); err != nil {
			t.Fatalf("%v: %v\n%s", st, err, out)
		}
	}
	s, err := als.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Tracks()) != 6 {
		t.Fatalf("%d tracks", len(s.Tracks()))
	}
	ds, _ := ops.ListDevices(s, "Hat")
	if len(ds) != 1 || ds[0].Tag != "Compressor2" {
		t.Fatalf("%+v", ds)
	}
	out, err = run(t, "device", "params", "--json", a, "Vox", "Eq8")
	if err != nil || !strings.Contains(out, `"value": "-3"`) {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := run(t, "device", "list", a, "Kick"); err != nil || strings.Contains(out, "Limiter") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := run(t, "device", "set", a, "Vox", "Eq8", "Bands.0/ParameterA/Gain", "--dry-run"); err == nil {
		t.Fatal("NAME without =VALUE accepted")
	}
}
