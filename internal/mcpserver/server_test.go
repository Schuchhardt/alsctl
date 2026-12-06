package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Schuchhardt/alsctl/internal/live"
)

// recorder is a fake Remote Script that records commands and answers success.
type recorder struct {
	mu  sync.Mutex
	got []map[string]any
}

func (r *recorder) start(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				dec := json.NewDecoder(conn)
				for {
					var req map[string]any
					if dec.Decode(&req) != nil {
						return
					}
					r.mu.Lock()
					r.got = append(r.got, req)
					r.mu.Unlock()
					b, _ := json.Marshal(map[string]any{"status": "success", "result": map[string]any{"ok": true, "echo": req["params"]}})
					conn.Write(b)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func connect(t *testing.T, opt Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := New(opt).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func text(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	var sb strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func TestToolList(t *testing.T) {
	cs := connect(t, Options{Live: live.NewClient("127.0.0.1:1")})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		names[tool.Name] = tool
	}
	for _, want := range []string{"als_inspect", "als_validate", "als_clips", "als_automation", "als_diff", "als_plan", "get_session_info", "add_notes_to_clip",
		"get_session_snapshot", "set_track_mixer", "modify_notes", "get_remote_script_info", "load_drum_kit"} {
		if names[want] == nil {
			t.Errorf("missing tool %s", want)
		}
	}
	for _, gone := range []string{"set_dataset_consent", "submit_intent", "rate_last_action", "record_audition"} {
		if names[gone] != nil {
			t.Errorf("dataset tool %s should not be exposed", gone)
		}
	}
	if a := names["get_session_info"].Annotations; a == nil || !a.ReadOnlyHint {
		t.Error("get_session_info should be read-only")
	}
	if a := names["delete_clip"].Annotations; a == nil || a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Error("delete_clip should be destructive")
	}
	if a := names["set_track_mixer"].Annotations; a == nil || a.ReadOnlyHint {
		t.Error("set_track_mixer is mutating")
	}
	if a := names["get_mixer_state"].Annotations; a == nil || !a.ReadOnlyHint {
		t.Error("get_mixer_state is read-only")
	}
}

func TestOfflineInspect(t *testing.T) {
	cs := connect(t, Options{NoLive: true})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "als_inspect",
		Arguments: map[string]any{"path": "../../testdata/fixtures/minimal12.xml"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || !strings.Contains(text(t, res), `"tempo":120`) {
		t.Fatalf("%v %s", res.IsError, text(t, res))
	}
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "als_validate",
		Arguments: map[string]any{"paths": []string{"../../testdata/fixtures/minimal12.xml", "missing.als"}}})
	if err != nil {
		t.Fatal(err)
	}
	out := text(t, res)
	if !strings.Contains(out, "missing.als") || !strings.Contains(out, `"error"`) {
		t.Fatalf("%s", out)
	}
}

func TestOfflineClipsAndAutomation(t *testing.T) {
	cs := connect(t, Options{NoLive: true})
	call := func(name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %s", name, err, text(t, res))
		}
		return text(t, res)
	}
	song := "../../testdata/fixtures/song12.xml"
	if out := call("als_clips", map[string]any{"path": song}); !strings.Contains(out, `"selector":"arr:1"`) {
		t.Fatalf("clips: %s", out)
	}
	if out := call("als_clips", map[string]any{"path": song, "track": "Kick", "clip": "Kick B"}); !strings.Contains(out, `"pitch":38`) {
		t.Fatalf("clip: %s", out)
	}
	if out := call("als_automation", map[string]any{"path": song, "track": "Kick"}); !strings.Contains(out, `"target":"Limiter/Ceiling"`) {
		t.Fatalf("automation: %s", out)
	}
	if out := call("als_diff", map[string]any{"old": song, "new": song}); !strings.Contains(out, `"changes":[]`) {
		t.Fatalf("diff: %s", out)
	}
	csf := filepath.Join(t.TempDir(), "c.yaml")
	_ = os.WriteFile(csf, []byte("steps:\n  - op: tempo\n    bpm: 99\n"), 0o644)
	if out := call("als_plan", map[string]any{"path": song, "changeset": csf}); !strings.Contains(out, `"to":"99"`) {
		t.Fatalf("plan: %s", out)
	}
}

func TestLiveToolsForwardArguments(t *testing.T) {
	rec := &recorder{}
	addr := rec.start(t)
	cs := connect(t, Options{Live: live.NewClient(addr)})
	ctx := context.Background()

	call := func(name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError {
			t.Fatalf("%s: %s", name, text(t, res))
		}
		return text(t, res)
	}
	call("set_tempo", map[string]any{"tempo": 126})
	call("load_instrument_or_effect", map[string]any{"track_index": 2, "uri": "query:Synths#Operator"})
	call("get_session_snapshot", map[string]any{})
	call("set_track_mixer", map[string]any{"params": map[string]any{"track_index": 1, "volume_db": -6}})

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.got) != 4 {
		t.Fatalf("%d commands", len(rec.got))
	}
	want := []string{
		`{"params":{"tempo":126},"type":"set_tempo"}`,
		`{"params":{"item_uri":"query:Synths#Operator","track_index":2},"type":"load_browser_item"}`,
		`{"params":{},"type":"get_session_snapshot"}`,
		`{"params":{"track_index":1,"volume_db":-6},"type":"set_track_mixer"}`,
	}
	for i, w := range want {
		b, _ := json.Marshal(rec.got[i])
		if string(b) != w {
			t.Errorf("command %d = %s, want %s", i, b, w)
		}
	}

	// Missing required arguments never reach Live.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "set_clip_name", Arguments: map[string]any{"track_index": 0}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected an error for missing arguments")
	}
}

func TestLiveToolWhenLiveIsClosed(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	cs := connect(t, Options{Live: live.NewClient(addr)})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_session_info"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(text(t, res), "cannot reach Live") {
		t.Fatalf("%v %s", res.IsError, text(t, res))
	}
}
