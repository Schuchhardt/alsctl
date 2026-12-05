package xmltree_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/container"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

// corpusFiles returns the .als/.adv/.adg files under $ALSCTL_CORPUS. The corpus
// is the developer's own sets: it is never committed, so these tests skip in CI.
func corpusFiles(t testing.TB) []string {
	dir := os.Getenv("ALSCTL_CORPUS")
	if dir == "" {
		t.Skip("ALSCTL_CORPUS not set")
	}
	var files []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			switch filepath.Ext(p) {
			case ".als", ".adv", ".adg":
				files = append(files, p)
			}
		}
		return nil
	})
	if len(files) == 0 {
		t.Skip("no files in ALSCTL_CORPUS")
	}
	return files
}

func TestCorpusRoundTrip(t *testing.T) {
	for _, f := range corpusFiles(t) {
		xml, _, err := container.Read(f)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		doc, err := xmltree.Parse(xml)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		out := doc.Bytes()
		if !bytes.Equal(out, xml) {
			i := 0
			for i < len(out) && i < len(xml) && out[i] == xml[i] {
				i++
			}
			lo := max(0, i-80)
			t.Errorf("%s: round trip differs at byte %d\n got: %q\nwant: %q", filepath.Base(f), i,
				out[lo:min(len(out), i+80)], xml[lo:min(len(xml), i+80)])
		}
	}
}

func BenchmarkCorpusParse(b *testing.B) {
	files := corpusFiles(b)
	xml, _, err := container.Read(largest(files))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(xml)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := xmltree.Parse(xml); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCorpusSerialize(b *testing.B) {
	files := corpusFiles(b)
	xml, _, err := container.Read(largest(files))
	if err != nil {
		b.Fatal(err)
	}
	doc, err := xmltree.Parse(xml)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(xml)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = doc.Bytes()
	}
}

func BenchmarkCorpusOpenSave(b *testing.B) {
	files := corpusFiles(b)
	path := largest(files)
	raw, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		xml, err := container.Decode(raw)
		if err != nil {
			b.Fatal(err)
		}
		doc, err := xmltree.Parse(xml)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := container.Encode(doc.Bytes()); err != nil {
			b.Fatal(err)
		}
	}
}

func largest(files []string) string {
	best, size := "", int64(-1)
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.Size() > size {
			best, size = f, st.Size()
		}
	}
	return best
}
