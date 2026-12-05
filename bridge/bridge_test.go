package bridge_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
func startScript(t *testing.T) (*live.Client, *syncBuffer) {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	cmd := exec.Command(py, "-I", "-B", "testdata/fake_live.py", "AlsctlBridge/__init__.py")
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir()) // no real safety config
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
	return c, logs
}

func TestBridgeHandshakeAndCommands(t *testing.T) {
	c, logs := startScript(t)
	ctx := context.Background()

	info, err := c.Ping(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "AlsctlBridge" || info.ScriptVersion != "2.0.0" || !info.Has("set_tempo") || !info.Has("get_session_snapshot") {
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
