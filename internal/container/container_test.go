package container

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func noLive(t *testing.T, running bool) {
	t.Helper()
	liveRunningHook = func() (bool, error) { return running, nil }
	t.Cleanup(func() { liveRunningHook = nil })
}

func TestEncodeLooksLikeLive(t *testing.T) {
	gz, err := Encode([]byte("<A />\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := GzipOrigin(gz); got != OriginLive {
		t.Fatalf("origin = %s, header % x", got, gz[:10])
	}
	if gz[8] != 0 {
		t.Fatalf("XFL = %d, Live writes 0", gz[8])
	}
	xml, err := Decode(gz)
	if err != nil || string(xml) != "<A />\n" {
		t.Fatalf("Decode = %q, %v", xml, err)
	}
	if plain, err := Decode([]byte("  <A />")); err != nil || string(plain) != "  <A />" {
		t.Fatalf("plain XML: %q %v", plain, err)
	}
	if _, err := Decode([]byte("nope")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestWriteAtomicWithBackup(t *testing.T) {
	noLive(t, false)
	dir := t.TempDir()
	path := filepath.Join(dir, "Song.als")
	if _, err := Write(path, []byte("<A>1</A>"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	xml, info, err := Read(path)
	if err != nil || string(xml) != "<A>1</A>" || info.Origin != OriginLive {
		t.Fatalf("read back %q %v %+v", xml, err, info)
	}
	res, err := Write(path, []byte("<A>2</A>"), WriteOptions{ExpectSHA256: info.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup == "" {
		t.Fatal("no backup made")
	}
	old, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if x, _ := Decode(old); string(x) != "<A>1</A>" {
		t.Fatalf("backup holds %q", x)
	}
	// No temporary files left behind.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "Song.als" && e.Name() != ".alsctl" {
			t.Fatalf("leftover file %s", e.Name())
		}
	}
}

func TestWriteDetectsConflict(t *testing.T) {
	noLive(t, false)
	path := filepath.Join(t.TempDir(), "Song.als")
	if _, err := Write(path, []byte("<A />"), WriteOptions{NoBackup: true}); err != nil {
		t.Fatal(err)
	}
	_, info, _ := Read(path)
	// Someone else (Live) saves in between.
	if _, err := Write(path, []byte("<B />"), WriteOptions{NoBackup: true}); err != nil {
		t.Fatal(err)
	}
	_, err := Write(path, []byte("<C />"), WriteOptions{ExpectSHA256: info.SHA256})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	x, _, _ := Read(path)
	if !bytes.Equal(x, []byte("<B />")) {
		t.Fatalf("file was overwritten: %q", x)
	}
}

func TestWriteRefusesWhileLiveRuns(t *testing.T) {
	noLive(t, true)
	path := filepath.Join(t.TempDir(), "Song.als")
	if _, err := Write(path, []byte("<A />"), WriteOptions{}); !errors.Is(err, ErrLiveRunning) {
		t.Fatalf("err = %v, want ErrLiveRunning", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file written although Live is running")
	}
	if _, err := Write(path, []byte("<A />"), WriteOptions{Force: true}); err != nil {
		t.Fatalf("--force: %v", err)
	}
}

func TestGzipOrigin(t *testing.T) {
	python := []byte{0x1f, 0x8b, 8, 8, 1, 2, 3, 4, 2, 255}
	if GzipOrigin(python) != OriginPython {
		t.Fatal("python header not recognized")
	}
	if GzipOrigin([]byte("<A/>")) != OriginNoGzip {
		t.Fatal("plain XML")
	}
}
