package liveapp

import (
	"context"
	"encoding/json"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A bridge that comes up late, first with an old version, then the wanted one.
func TestWaitBridge(t *testing.T) {
	pollEvery = 20 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listening yet

	go func() {
		time.Sleep(100 * time.Millisecond)
		l2, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		defer l2.Close()
		versions := []string{"2.0.0", "2.1.0"}
		for i := 0; ; i++ {
			conn, err := l2.Accept()
			if err != nil {
				return
			}
			v := versions[min(i, 1)]
			go func() {
				defer conn.Close()
				var req map[string]any
				if json.NewDecoder(conn).Decode(&req) != nil {
					return
				}
				b, _ := json.Marshal(map[string]any{"status": "success", "result": map[string]any{"name": "AlsctlBridge", "script_version": v}})
				conn.Write(b)
			}()
		}
	}()

	info, err := WaitBridge(context.Background(), addr, "2.1.0", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if info.ScriptVersion != "2.1.0" {
		t.Fatalf("%+v", info)
	}
	_, err = WaitBridge(context.Background(), "127.0.0.1:1", "", 100*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("err = %v", err)
	}
}

func TestQuitNeverForces(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("quit is macOS-only")
	}
	pollEvery = 10 * time.Millisecond
	var calls []string
	runCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "pgrep":
			return []byte("4242\n"), nil // Live never exits (save dialog)
		case "env":
			return []byte("Sat Dec  5 19:24:31 2026\n"), nil
		}
		return nil, nil
	}
	defer func() { runCmd = defaultRun }()
	warned := false
	err := Quit(context.Background(), 80*time.Millisecond, 20*time.Millisecond, func() { warned = true })
	if err == nil || !strings.Contains(err.Error(), "save") || !warned {
		t.Fatalf("err = %v warned = %v", err, warned)
	}
	for _, c := range calls {
		if strings.HasPrefix(c, "kill") || strings.Contains(c, "force") {
			t.Fatalf("forced: %s", c)
		}
	}
	if !strings.Contains(calls[0], `to quit`) {
		t.Fatalf("first call %q", calls[0])
	}
}
