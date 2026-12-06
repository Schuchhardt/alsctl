// Package smoke opens copies of sets in a running Live and reports whether
// Live loaded them: what its log says (corrupt document, files it could not
// open, other errors), whether it crashed, and whether what Live shows
// through the AlsctlBridge (tempo, tracks, clips, devices) matches what alsctl
// reads from the file.
//
// It never opens the given files themselves, only copies, and it refuses
// while Live is playing. Opening a set replaces the one open in Live: if
// that one has unsaved changes Live asks whether to save it, and the smoke
// test stops and says so.
package smoke

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Schuchhardt/alsctl/internal/container"
	"github.com/Schuchhardt/alsctl/internal/live"
	"github.com/Schuchhardt/alsctl/internal/liveapp"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

// Options controls Run.
type Options struct {
	// Addr is the bridge address (default live.Addr()).
	Addr string
	// LogPath is Live's Log.txt (default: the newest Live 12 one).
	LogPath string
	// Workdir receives the copies (default: a new temporary folder). Each
	// copy goes into its own "<name> Project" folder.
	Workdir string
	// ProjectInfo is an "Ableton Project Info" folder copied next to each
	// copy; by default the one next to each source set, if any. Without it
	// Live fails to open a project's samples.
	ProjectInfo string
	// StartTimeout bounds the wait for Live to start loading a set (default
	// 20 s); LoadTimeout the wait for it to finish (default 180 s).
	StartTimeout, LoadTimeout time.Duration
	// Progress, when set, receives one line per stage.
	Progress func(string)
}

// Check compares one thing Live shows with what alsctl reads.
type Check struct {
	What string `json:"what"`
	Want string `json:"want"`
	Got  string `json:"got"`
	OK   bool   `json:"ok"`
}

// Result is the outcome for one set.
type Result struct {
	Set     string  `json:"set"`
	Copy    string  `json:"copy"`
	OK      bool    `json:"ok"`
	Problem string  `json:"problem,omitempty"`
	Loaded  bool    `json:"loaded"`
	Crashed bool    `json:"crashed,omitempty"`
	Seconds float64 `json:"seconds"`
	// Corrupt holds Live's corrupt-document messages.
	Corrupt []string `json:"corrupt,omitempty"`
	// Files holds messages about files Live could not open (samples,
	// presets). They do not fail the test: a copy may not reach the samples.
	Files []string `json:"files,omitempty"`
	// Errors holds other log lines that say error, minus known noise.
	Errors []string `json:"errors,omitempty"`
	Checks []Check  `json:"checks,omitempty"`
}

// logState is what the log says about one set.
type logState struct {
	started, loaded       bool
	corrupt, files, errs  []string
	bridgeUp, otherLoaded bool
}

// noise are error lines Live writes in normal operation.
var noise = []string{
	"Driver Error Compensation",
	"Service Discovery: UdpSendException",
}

// fileErrors are the messages Live writes for a file it could not open. The
// Spanish one was seen in a Spanish-language Live; the English ones are
// assumed (hypothesis).
var fileErrors = []string{"No se pudo abrir el archivo", "could not be opened", "Could not open file", "File not found"}

// scan reads log lines written since a set was opened. name is the copy's
// file name.
func (st *logState) scan(line, name string) {
	switch {
	case strings.Contains(line, "Loading document \""):
		if strings.Contains(line, name+"\"") {
			st.started = true
		} else if st.started {
			st.otherLoaded = true
		}
	case st.started && !st.loaded && strings.Contains(line, "End ExchangeDocument"):
		st.loaded = true
	case isCorrupt(line):
		st.corrupt = append(st.corrupt, clean(line))
	}
	if !st.started {
		return
	}
	if st.loaded && strings.Contains(line, "AlsctlBridge) alsctl bridge initialized") {
		st.bridgeUp = true
	}
	for _, f := range fileErrors {
		if strings.Contains(line, f) {
			st.files = append(st.files, clean(line))
			return
		}
	}
	low := strings.ToLower(line)
	if strings.Contains(low, "error") || strings.Contains(low, "exception") {
		for _, n := range noise {
			if strings.Contains(line, n) {
				return
			}
		}
		st.errs = append(st.errs, clean(line))
	}
}

// isCorrupt matches Live's corrupt-document messages: the internal
// "DocumentCorrupt" and the localized dialog text ("is corrupt",
// "está corrupto"), which carries the reason in parentheses.
func isCorrupt(line string) bool {
	if strings.Contains(line, "DocumentCorrupt") {
		return true
	}
	low := strings.ToLower(line)
	return strings.Contains(low, "exception") && strings.Contains(low, "corrupt")
}

// clean drops the timestamp and caps the length.
func clean(line string) string {
	if i := strings.Index(line, ": "); i > 0 && i < 40 {
		line = line[i+2:]
	}
	line = strings.TrimSpace(line)
	if len(line) > 300 {
		line = line[:300] + "…"
	}
	return line
}

// DefaultLog returns Live 12's Log.txt (the newest "Live 12*" folder).
func DefaultLog() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	m, _ := filepath.Glob(filepath.Join(home, "Library/Preferences/Ableton/Live 12*/Log.txt"))
	if len(m) == 0 {
		return "", errors.New("Live 12's Log.txt not found; pass the log path")
	}
	best, bt := "", time.Time{}
	for _, p := range m {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(bt) {
			best, bt = p, fi.ModTime()
		}
	}
	return best, nil
}

// tail reads complete lines appended to path after *off.
func tail(path string, off *int64, f func(string)) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil {
		return err
	}
	if fi.Size() < *off { // Live started a new log
		*off = 0
	}
	if _, err := fh.Seek(*off, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReader(fh)
	for {
		line, err := r.ReadString('\n')
		if err != nil { // partial line: read it next time
			return nil
		}
		*off += int64(len(line))
		f(strings.TrimRight(line, "\r\n"))
	}
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		t := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(t, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(t, b, 0o644)
	})
}

// prepare writes a gzipped copy of set into its own project folder.
func prepare(set *als.LiveSet, src string, i int, opt Options) (string, error) {
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	dir := filepath.Join(opt.Workdir, fmt.Sprintf("%02d %s Project", i+1, base))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	info := opt.ProjectInfo
	if info == "" {
		if p := filepath.Join(filepath.Dir(src), "Ableton Project Info"); isDir(p) {
			info = p
		}
	}
	if info != "" {
		if err := copyDir(info, filepath.Join(dir, "Ableton Project Info")); err != nil {
			return "", err
		}
	}
	out := filepath.Join(dir, fmt.Sprintf("%s (alsctl smoke %02d).als", base, i+1))
	if _, err := container.Write(out, set.Doc.Bytes(), container.WriteOptions{Force: true, NoBackup: true}); err != nil {
		return "", err
	}
	return out, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Run opens a copy of each set in Live, one after another, and reports.
// It stops at the first set Live does not start loading or crashes on.
func Run(ctx context.Context, sets []string, opt Options) ([]Result, error) {
	if opt.Addr == "" {
		opt.Addr = live.Addr()
	}
	if opt.StartTimeout == 0 {
		opt.StartTimeout = 20 * time.Second
	}
	if opt.LoadTimeout == 0 {
		opt.LoadTimeout = 180 * time.Second
	}
	progress := opt.Progress
	if progress == nil {
		progress = func(string) {}
	}
	if opt.LogPath == "" {
		p, err := DefaultLog()
		if err != nil {
			return nil, err
		}
		opt.LogPath = p
	}
	proc, err := liveapp.Find(ctx)
	if err != nil {
		return nil, err
	}
	if proc == nil {
		return nil, errors.New("Live is not running: start it (alsctl live restart) and try again")
	}
	if err := notPlaying(ctx, opt.Addr); err != nil {
		return nil, err
	}
	if opt.Workdir == "" {
		d, err := os.MkdirTemp("", "alsctl-smoke-")
		if err != nil {
			return nil, err
		}
		opt.Workdir = d
	}
	var out []Result
	for i, src := range sets {
		set, err := als.Open(src)
		if err != nil {
			return out, err
		}
		cp, err := prepare(set, src, i, opt)
		if err != nil {
			return out, err
		}
		progress(fmt.Sprintf("opening %s", cp))
		r := Result{Set: src, Copy: cp}
		r, stop := open(ctx, r, set, proc.PID, opt, progress)
		out = append(out, r)
		if stop {
			break
		}
	}
	return out, nil
}

func notPlaying(ctx context.Context, addr string) error {
	c := live.NewClient(addr)
	defer c.Close()
	raw, err := c.Call(ctx, "get_session_info", nil)
	if err != nil {
		return fmt.Errorf("the AlsctlBridge does not answer (%w); the smoke test needs it", err)
	}
	var info struct {
		IsPlaying bool `json:"is_playing"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return err
	}
	if info.IsPlaying {
		return errors.New("Live is playing: stop playback first (alsctl never opens a set while Live plays)")
	}
	return nil
}

// open opens one copy and waits for the verdict. stop is true when the
// following sets cannot be tested (Live crashed or did not start loading).
func open(ctx context.Context, r Result, set *als.LiveSet, pid int, opt Options, progress func(string)) (Result, bool) {
	fi, err := os.Stat(opt.LogPath)
	if err != nil {
		r.Problem = err.Error()
		return r, true
	}
	off := fi.Size()
	name := filepath.Base(r.Copy)
	start := time.Now()
	if err := exec.CommandContext(ctx, "open", "-b", liveapp.BundleID, r.Copy).Run(); err != nil {
		r.Problem = "open: " + err.Error()
		return r, true
	}
	var st logState
	for {
		if err := tail(opt.LogPath, &off, func(l string) { st.scan(l, name) }); err != nil {
			r.Problem = err.Error()
			return r, true
		}
		p, err := liveapp.Find(ctx)
		if err == nil && (p == nil || p.PID != pid) {
			r.Crashed = true
			r.Problem = "Live quit or crashed while loading the set (see ~/Library/Logs/DiagnosticReports)"
			break
		}
		if len(st.corrupt) > 0 {
			r.Problem = "Live reports a corrupt document"
			break
		}
		if st.loaded {
			break
		}
		el := time.Since(start)
		if !st.started && el > opt.StartTimeout {
			r.Problem = fmt.Sprintf("Live did not start loading the set within %s: it is probably asking whether to save the set that was open; answer it in Live and run again", opt.StartTimeout)
			r.Seconds = el.Seconds()
			return finish(r, st), true
		}
		if el > opt.LoadTimeout {
			r.Problem = fmt.Sprintf("Live did not finish loading within %s", opt.LoadTimeout)
			break
		}
		select {
		case <-ctx.Done():
			r.Problem = ctx.Err().Error()
			return finish(r, st), true
		case <-time.After(250 * time.Millisecond):
		}
	}
	r.Seconds = math.Round(time.Since(start).Seconds()*10) / 10
	r.Loaded = st.loaded
	if r.Problem != "" {
		return finish(r, st), r.Crashed
	}
	progress(fmt.Sprintf("loaded in %.1f s; asking the bridge", r.Seconds))
	// the Remote Script is rebuilt for each document; wait for it, then let
	// Live settle and collect what it logged meanwhile
	if _, err := liveapp.WaitBridge(ctx, opt.Addr, "", 30*time.Second); err != nil {
		r.Problem = "the bridge did not come back after loading: " + err.Error()
		return finish(r, st), false
	}
	time.Sleep(2 * time.Second)
	_ = tail(opt.LogPath, &off, func(l string) { st.scan(l, name) })
	if p, err := liveapp.Find(ctx); err == nil && (p == nil || p.PID != pid) {
		r.Crashed = true
		r.Problem = "Live quit or crashed after loading the set"
		return finish(r, st), true
	}
	if st.otherLoaded {
		r.Problem = "another set was loaded meanwhile; the comparison would be wrong"
		return finish(r, st), false
	}
	r.Checks = compare(ctx, set, opt.Addr)
	r = finish(r, st)
	return r, false
}

func finish(r Result, st logState) Result {
	r.Corrupt, r.Files, r.Errors = st.corrupt, st.files, st.errs
	r.OK = r.Problem == "" && r.Loaded && len(r.Corrupt) == 0
	for _, c := range r.Checks {
		if !c.OK {
			r.OK = false
			if r.Problem == "" {
				r.Problem = "Live shows something other than alsctl reads: " + c.What
			}
		}
	}
	return r
}

// compare asks the bridge what Live shows and checks it against the file.
func compare(ctx context.Context, s *als.LiveSet, addr string) []Check {
	c := live.NewClient(addr)
	defer c.Close()
	var out []Check
	add := func(what string, want, got any) {
		w, g := fmt.Sprint(want), fmt.Sprint(got)
		out = append(out, Check{What: what, Want: w, Got: g, OK: w == g})
	}
	fail := func(what string, err error) {
		out = append(out, Check{What: what, Got: "error: " + err.Error()})
	}
	var info struct {
		Tempo   float64 `json:"tempo"`
		Returns int     `json:"return_track_count"`
		Num     int     `json:"signature_numerator"`
		Den     int     `json:"signature_denominator"`
	}
	if raw, err := c.Call(ctx, "get_session_info", nil); err != nil {
		fail("session", err)
	} else if err := json.Unmarshal(raw, &info); err != nil {
		fail("session", err)
	} else {
		if t, ok := s.Tempo(); ok {
			add("tempo", round(t), round(info.Tempo))
		}
		if n, d, ok := s.TimeSignature(); ok {
			add("time signature", fmt.Sprintf("%d/%d", n, d), fmt.Sprintf("%d/%d", info.Num, info.Den))
		}
	}
	var tracks, returns []als.Track
	for _, t := range s.Tracks() {
		if t.Kind() == "ReturnTrack" {
			returns = append(returns, t)
		} else {
			tracks = append(tracks, t)
		}
	}
	add("return tracks", len(returns), info.Returns)
	var ov struct {
		Tracks []struct {
			Name    string `json:"name"`
			Clips   int    `json:"clips"`
			Devices int    `json:"devices"`
		} `json:"tracks"`
		Truncated bool `json:"truncated"`
	}
	if raw, err := c.Call(ctx, "get_tracks_overview", map[string]any{"limit": 128}); err != nil {
		fail("tracks", err)
	} else if err := json.Unmarshal(raw, &ov); err != nil {
		fail("tracks", err)
	} else {
		add("tracks", len(tracks), len(ov.Tracks))
		var wantN, gotN, wantC, gotC, wantD, gotD []string
		for i, t := range tracks {
			if i >= len(ov.Tracks) {
				break
			}
			clips := 0
			for _, sl := range t.ClipSlots() {
				if v := sl.Find("ClipSlot/Value"); v != nil && len(v.Children) > 0 {
					clips++
				}
			}
			wn, gn := t.Name(), ov.Tracks[i].Name
			if t.Node.Find("Name/UserName").Value() == "" {
				// an automatic name: Live renumbers "16-SoundBites" by position
				wn, gn = autoName(wn), autoName(gn)
			}
			wantN, gotN = append(wantN, wn), append(gotN, gn)
			wantC, gotC = append(wantC, fmt.Sprint(clips)), append(gotC, fmt.Sprint(ov.Tracks[i].Clips))
			wantD, gotD = append(wantD, fmt.Sprint(len(t.Devices()))), append(gotD, fmt.Sprint(ov.Tracks[i].Devices))
		}
		add("track names", strings.Join(wantN, " | "), strings.Join(gotN, " | "))
		add("session clips per track", strings.Join(wantC, " "), strings.Join(gotC, " "))
		add("devices per track", strings.Join(wantD, " "), strings.Join(gotD, " "))
	}
	var sync struct {
		Total     int  `json:"total_clips"`
		Truncated bool `json:"truncated"`
	}
	if raw, err := c.Call(ctx, "check_arrangement_sync", nil); err != nil {
		fail("arrangement clips", err)
	} else if err := json.Unmarshal(raw, &sync); err == nil {
		n := 0
		for _, t := range tracks {
			n += len(t.ArrangementClips())
		}
		if sync.Truncated {
			out = append(out, Check{What: "arrangement clips", Want: fmt.Sprint(n), Got: "not compared (the bridge lists at most 128 per track, 1024 in all)", OK: true})
		} else {
			add("arrangement clips", n, sync.Total)
		}
	}
	return out
}

// autoName drops the "N-" Live puts before automatic track names.
func autoName(n string) string {
	i := 0
	for i < len(n) && n[i] >= '0' && n[i] <= '9' {
		i++
	}
	if i > 0 && i < len(n) && n[i] == '-' {
		return "#-" + n[i+1:]
	}
	return n
}

func round(v float64) string { return fmt.Sprintf("%.3f", v) }
