package live

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

// fakeScript mimics the Remote Script's wire behaviour: it reads concatenated
// JSON commands and answers each with one JSON object, written in two chunks
// to exercise unframed reads.
type fakeScript struct {
	ln       net.Listener
	mu       sync.Mutex
	got      []request
	dropNext bool
}

func startFake(t *testing.T) *fakeScript {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeScript{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeScript) serve(conn net.Conn) {
	defer conn.Close()
	dec := json.NewDecoder(conn)
	for {
		var req request
		if err := dec.Decode(&req); err != nil {
			return
		}
		f.mu.Lock()
		f.got = append(f.got, req)
		drop := f.dropNext
		f.dropNext = false
		f.mu.Unlock()
		if drop {
			return // connection dies after receiving the command
		}
		var resp any
		switch req.Type {
		case "get_script_info":
			resp = map[string]any{"status": "success", "result": map[string]any{
				"name": "AlsctlBridge", "script_version": "2.0.0", "port": 9877, "capabilities": []string{"set_tempo"}}}
		case "set_tempo":
			resp = map[string]any{"status": "success", "result": map[string]any{"tempo": req.Params["tempo"]}}
		default:
			resp = map[string]any{"status": "error", "message": "Unknown command: " + req.Type,
				"error": map[string]any{"code": "invalid_request", "command": req.Type, "details": map[string]any{"hint": "x"}}}
		}
		b, _ := json.Marshal(resp)
		conn.Write(b[:len(b)/2])
		time.Sleep(5 * time.Millisecond)
		conn.Write(b[len(b)/2:])
	}
}

func TestCallAndReuseConnection(t *testing.T) {
	f := startFake(t)
	c := NewClient(f.ln.Addr().String())
	defer c.Close()
	ctx := context.Background()
	info, err := c.Ping(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "AlsctlBridge" || !info.Has("set_tempo") || info.Has("nope") {
		t.Fatalf("%+v", info)
	}
	conn := c.conn
	res, err := c.Call(ctx, "set_tempo", map[string]any{"tempo": 124})
	if err != nil {
		t.Fatal(err)
	}
	if string(res) != `{"tempo":124}` {
		t.Fatalf("result %s", res)
	}
	if c.conn != conn {
		t.Fatal("connection not reused")
	}
}

func TestCommandError(t *testing.T) {
	f := startFake(t)
	c := NewClient(f.ln.Addr().String())
	defer c.Close()
	_, err := c.Call(context.Background(), "explode", nil)
	var ce *CommandError
	if !errors.As(err, &ce) || ce.Code != "invalid_request" || ce.Details["hint"] != "x" {
		t.Fatalf("err = %#v", err)
	}
	// A command error leaves the stream usable.
	if _, err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownOutcomeThenReconnect(t *testing.T) {
	f := startFake(t)
	c := NewClient(f.ln.Addr().String())
	defer c.Close()
	f.mu.Lock()
	f.dropNext = true
	f.mu.Unlock()
	_, err := c.Call(context.Background(), "set_tempo", map[string]any{"tempo": 130})
	var uo *UnknownOutcomeError
	if !errors.As(err, &uo) {
		t.Fatalf("err = %v, want UnknownOutcomeError", err)
	}
	// The client must not resend by itself; the next call reconnects.
	if _, err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.got {
		if r.Type == "set_tempo" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("set_tempo sent %d times", n)
	}
}

func TestNotRunning(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	c := NewClient(addr)
	_, err := c.Ping(context.Background())
	if !errors.Is(err, ErrNotRunning) {
		t.Fatalf("err = %v", err)
	}
}

func TestTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			time.Sleep(time.Second) // never answers in time
			conn.Close()
		}
	}()
	c := NewClient(ln.Addr().String())
	c.Timeout = 100 * time.Millisecond
	_, err = c.Call(context.Background(), "get_session_info", nil)
	var uo *UnknownOutcomeError
	if !errors.As(err, &uo) {
		t.Fatalf("err = %v", err)
	}
}
