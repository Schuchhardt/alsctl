package smoke

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Lines in the shape Live 12.0 writes them (from a real Log.txt; paths made up).
const okLog = `2026-12-06T12:57:52.361603: info: Default App: Begin ExchangeDocument
2026-12-06T12:57:52.466228: info: Default App: End ExchangeDocument
2026-12-06T12:57:52.466987: info: Default App: Open document: "/tmp/x/01 Song Project/Song (alsctl smoke 01).als"
2026-12-06T12:57:52.467328: info: Loading document "/tmp/x/01 Song Project/Song (alsctl smoke 01).als"
2026-12-06T12:57:53.000000: info: Audio In Out: Driver Error Compensation (ms): 0.00 ms
2026-12-06T12:57:54.000000: info: No se pudo abrir el archivo "/Users/x/Samples/kick.wav".
2026-12-06T12:57:55.141885: info: Loaded document was created by Ableton Live 12.0
2026-12-06T12:57:55.142552: info: Default App: Begin ExchangeDocument
2026-12-06T12:57:56.806484: info: Default App: End ExchangeDocument
2026-12-06T12:57:56.900000: info: RemoteScriptMessage: (AlsctlBridge) alsctl bridge initialized
`

func scanAll(log, name string) logState {
	var st logState
	for _, l := range strings.Split(strings.TrimSpace(log), "\n") {
		st.scan(l, name)
	}
	return st
}

func TestScanLoaded(t *testing.T) {
	st := scanAll(okLog, "Song (alsctl smoke 01).als")
	if !st.started || !st.loaded || !st.bridgeUp || st.otherLoaded {
		t.Fatalf("%+v", st)
	}
	if len(st.files) != 1 || !strings.HasPrefix(st.files[0], "info: No se pudo") {
		t.Fatalf("files %q", st.files)
	}
	if len(st.errs) != 0 || len(st.corrupt) != 0 {
		t.Fatalf("errors %q corrupt %q", st.errs, st.corrupt)
	}
	// the End ExchangeDocument of the previous set does not count
	st = scanAll(okLog, "Other.als")
	if st.started || st.loaded {
		t.Fatalf("another set's lines counted: %+v", st)
	}
}

func TestScanCorrupt(t *testing.T) {
	log := `2026-12-03T10:00:00.000000: info: Loading document "/tmp/a/B.als"
2026-12-03T10:00:01.000000: error: DocumentCorrupt: Id=12 Non-unique list ids
`
	st := scanAll(log, "B.als")
	if len(st.corrupt) != 1 || st.loaded {
		t.Fatalf("%+v", st)
	}
	// the dialog text, as a Spanish Live 12.0 logged it
	log = `2026-12-06T14:01:00.000000: info: Loading document "/tmp/a/C.als"
2026-12-06T14:01:01.000000: info: Exception: El documento “/tmp/a/C.als” está corrupto y no se puede cargar.  (Slot count mismatch.)
`
	if st := scanAll(log, "C.als"); len(st.corrupt) != 1 {
		t.Fatalf("Spanish corrupt message missed: %+v", st)
	}
}

func TestTailKeepsPartialLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Log.txt")
	_ = os.WriteFile(p, []byte("one\ntw"), 0o644)
	var off int64
	var got []string
	_ = tail(p, &off, func(l string) { got = append(got, l) })
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("o\nthree\n")
	f.Close()
	_ = tail(p, &off, func(l string) { got = append(got, l) })
	if strings.Join(got, ",") != "one,two,three" {
		t.Fatalf("%q", got)
	}
	// a new, shorter log starts over
	_ = os.WriteFile(p, []byte("new\n"), 0o644)
	got = nil
	_ = tail(p, &off, func(l string) { got = append(got, l) })
	if strings.Join(got, ",") != "new" {
		t.Fatalf("%q", got)
	}
}

func TestAutoName(t *testing.T) {
	if autoName("16-SoundBites") != autoName("15-SoundBites") || autoName("Bass") != "Bass" || autoName("2026") != "2026" {
		t.Fatal(autoName("16-SoundBites"))
	}
}
