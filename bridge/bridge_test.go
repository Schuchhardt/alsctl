package bridge_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Schuchhardt/alsctl/bridge"
	"github.com/Schuchhardt/alsctl/internal/live"
)

// syncBuffer is written by the process's stderr copier while tests read it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startScript runs the real AlsctlBridge script outside Live (fake _Framework,
// fake Song) on an ephemeral port and returns a client for it.
func startScript(t *testing.T, env ...string) (*live.Client, *syncBuffer) {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	cmd := exec.Command(py, "-I", "-B", "testdata/fake_live.py", "AlsctlBridge/__init__.py")
	cmd.Env = append(append(os.Environ(), "HOME="+t.TempDir()), env...) // no real safety config
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY ") {
		t.Fatalf("script did not start: %q %v\n%s", line, err, logs.String())
	}
	port := strings.TrimSpace(strings.TrimPrefix(line, "READY "))
	if port == "9877" {
		t.Fatal("harness must not use the real port")
	}
	c := live.NewClient("127.0.0.1:" + port)
	c.Timeout = 5 * time.Second
	t.Cleanup(func() { c.Close() })
	lastAddr = c.Addr
	return c, logs
}

var lastAddr string

func TestBridgeHandshakeAndCommands(t *testing.T) {
	for _, mode := range []string{"main", "threads"} {
		t.Run(mode, func(t *testing.T) { testHandshakeAndCommands(t, "ALSCTL_BRIDGE_IO="+mode) })
	}
}

func testHandshakeAndCommands(t *testing.T, env ...string) {
	c, logs := startScript(t, env...)
	ctx := context.Background()

	info, err := c.Ping(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "AlsctlBridge" || info.ScriptVersion != "2.2.0" || !info.Has("set_tempo") || !info.Has("get_session_snapshot") {
		t.Fatalf("handshake %+v", info)
	}

	res, err := c.Call(ctx, "set_tempo", map[string]any{"tempo": 124.5})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res), "124.5") {
		t.Fatalf("set_tempo result %s", res)
	}
	res, err = c.Call(ctx, "get_session_info", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res), `"tempo": 124.5`) && !strings.Contains(string(res), `"tempo":124.5`) {
		t.Fatalf("session info %s", res)
	}

	// Out-of-range values are refused by the script, nothing applied.
	_, err = c.Call(ctx, "set_tempo", map[string]any{"tempo": 5})
	var ce *live.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v, want CommandError", err)
	}

	// Quiet log: no per-command lines unless ALSCTL_BRIDGE_VERBOSE=1.
	if strings.Contains(logs.String(), "Received command") || strings.Contains(logs.String(), "Connection accepted") {
		t.Fatalf("per-command logging is on:\n%s", logs.String())
	}
}

func TestInstallKeepsBackup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Remote Scripts")
	backups := filepath.Join(t.TempDir(), "backups")
	res, err := bridge.Install(dir, backups)
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 3 || res.Backup != "" {
		t.Fatalf("%+v", res)
	}
	src, err := os.ReadFile(filepath.Join(dir, "AlsctlBridge", "__init__.py"))
	if err != nil || !bytes.Equal(src, bridge.Source()) {
		t.Fatal("installed source differs from the embedded one")
	}
	res, err = bridge.Install(dir, backups)
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup == "" || !strings.HasPrefix(res.Backup, backups) {
		t.Fatalf("second install did not back up: %+v", res)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("Remote Scripts holds %d entries, want only AlsctlBridge", len(entries))
	}
}

type stats struct {
	IOMode  string `json:"io_mode"`
	Latency map[string]struct {
		Median float64 `json:"median"`
	} `json:"latency_ms"`
	Counts map[string]int `json:"counts"`
	Timer  struct {
		Running bool   `json:"running"`
		Variant string `json:"variant"`
		Error   string `json:"error"`
	} `json:"timer"`
	Probe struct {
		TimerAvailable bool `json:"timer_available"`
	} `json:"probe"`
}

func getStats(t *testing.T, c *live.Client, cmd string, params map[string]any) stats {
	t.Helper()
	raw, err := c.Call(context.Background(), cmd, params)
	if err != nil {
		t.Fatal(err)
	}
	var st stats
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func median(t *testing.T, c *live.Client, n int) time.Duration {
	t.Helper()
	var xs []time.Duration
	for i := 0; i < n; i++ {
		start := time.Now()
		if _, err := c.Call(context.Background(), "get_script_info", nil); err != nil {
			t.Fatal(err)
		}
		xs = append(xs, time.Since(start))
	}
	sort.Slice(xs, func(i, j int) bool { return xs[i] < xs[j] })
	return xs[len(xs)/2]
}

// With a 100 ms tick, main-thread I/O answers within one tick; a 1 ms timer
// answers read-only commands between ticks.
func TestBridgeLatencyAndTimer(t *testing.T) {
	c, _ := startScript(t, "ALSCTL_BRIDGE_TIMER=0")
	if st := getStats(t, c, "get_bridge_stats", nil); st.IOMode != "main" || !st.Probe.TimerAvailable || st.Timer.Running {
		t.Fatalf("stats %+v", st)
	}
	if m := median(t, c, 8); m > 150*time.Millisecond {
		t.Errorf("tick-only median %v, want <= ~1 tick", m)
	}
	st := getStats(t, c, "bridge_config", map[string]any{"timer_interval": 1, "timer_exec": "read_only", "reset_stats": true})
	if !st.Timer.Running || st.Timer.Variant == "" {
		t.Fatalf("timer did not start: %+v", st)
	}
	if m := median(t, c, 8); m > 40*time.Millisecond {
		t.Errorf("timer median %v, want a few ms", m)
	}
	// Mutating commands still wait for update_display in read_only mode.
	if _, err := c.Call(context.Background(), "set_tempo", map[string]any{"tempo": 128}); err != nil {
		t.Fatal(err)
	}
	st = getStats(t, c, "get_bridge_stats", nil)
	if st.Counts["executed_from_timer"] == 0 || st.Counts["executed_from_tick"] == 0 {
		t.Fatalf("counts %+v", st.Counts)
	}
	if st := getStats(t, c, "bridge_config", map[string]any{"timer_interval": 0}); st.Timer.Running {
		t.Fatal("timer still running")
	}
}

// Two commands in one write get two answers, in order.
func TestBridgePipelined(t *testing.T) {
	startScript(t)
	conn, err := net.Dial("tcp", lastAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(`{"type":"set_tempo","params":{"tempo":99}} {"type":"get_session_info","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(conn)
	var first, second struct {
		Status string         `json:"status"`
		Result map[string]any `json:"result"`
	}
	if err := dec.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&second); err != nil {
		t.Fatal(err)
	}
	if first.Status != "success" || second.Status != "success" || second.Result["tempo"] != 99.0 {
		t.Fatalf("%+v / %+v", first, second)
	}
}

// Defaults: timer on, every command may start from a timer poll.
func TestBridgeDefaults(t *testing.T) {
	c, _ := startScript(t)
	st := getStats(t, c, "get_bridge_stats", nil)
	if !st.Timer.Running {
		t.Fatalf("timer not running by default: %+v", st)
	}
	if _, err := c.Call(context.Background(), "set_tempo", map[string]any{"tempo": 126}); err != nil {
		t.Fatal(err)
	}
	if m := median(t, c, 8); m > 40*time.Millisecond {
		t.Errorf("default median %v", m)
	}
}

func setTempo(t *testing.T, c *live.Client, tempo float64) (time.Duration, error) {
	t.Helper()
	start := time.Now()
	_, err := c.Call(context.Background(), "set_tempo", map[string]any{"tempo": tempo})
	return time.Since(start), err
}

// Writes Live applies at once are verified by a timer poll, between ticks.
func TestDeferredVerifiedFromTimer(t *testing.T) {
	c, _ := startScript(t)
	getStats(t, c, "bridge_config", map[string]any{"reset_stats": true})
	var total time.Duration
	for i := 0; i < 6; i++ {
		d, err := setTempo(t, c, 121+float64(i))
		if err != nil {
			t.Fatal(err)
		}
		total += d
	}
	st := getStats(t, c, "get_bridge_stats", nil)
	if st.Counts["deferred_done_timer"] < 6 {
		t.Fatalf("counts %+v", st.Counts)
	}
	if avg := total / 6; avg > 40*time.Millisecond {
		t.Errorf("set_tempo average %v, want a few ms", avg)
	}
}

// A write Live applies only on its next tick is not a failure: the timer
// leaves it to the tick, which verifies it. No rollback.
func TestDeferredAsyncWriteWaitsForTick(t *testing.T) {
	c, _ := startScript(t, "FAKE_TEMPO=async")
	getStats(t, c, "bridge_config", map[string]any{"reset_stats": true})
	for i := 0; i < 3; i++ {
		if _, err := setTempo(t, c, 130+float64(i)); err != nil {
			t.Fatalf("async write reported as failure: %v", err)
		}
	}
	raw, err := c.Call(context.Background(), "get_session_info", nil)
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Tempo float64 `json:"tempo"`
	}
	json.Unmarshal(raw, &info)
	if info.Tempo != 132 {
		t.Fatalf("tempo %v, want 132 (no rollback)", info.Tempo)
	}
	st := getStats(t, c, "get_bridge_stats", nil)
	if st.Counts["deferred_done_tick"] < 3 || st.Counts["deferred_done_timer"] != 0 {
		t.Fatalf("counts %+v", st.Counts)
	}
}

// A write that never lands is still reported as a failure, by the tick.
func TestDeferredRealFailureStillDetected(t *testing.T) {
	c, _ := startScript(t, "FAKE_TEMPO=stuck")
	_, err := setTempo(t, c, 140)
	var ce *live.CommandError
	if !errors.As(err, &ce) || ce.Code != "mutation_failed" {
		t.Fatalf("err = %v, want mutation_failed", err)
	}
}

func TestPlaybackFromTimer(t *testing.T) {
	c, _ := startScript(t)
	for _, cmd := range []string{"start_playback", "stop_playback"} {
		start := time.Now()
		if _, err := c.Call(context.Background(), cmd, nil); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > 40*time.Millisecond {
			t.Errorf("%s took %v", cmd, d)
		}
	}
}
