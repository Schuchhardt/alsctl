// Package mcpserver exposes alsctl as a Model Context Protocol server: offline
// tools that read and validate .als files, and live tools that drive a running
// Live through the AlsctlBridge Remote Script.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Schuchhardt/alsctl/internal/live"
	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/changeset"
	"github.com/Schuchhardt/alsctl/pkg/diff"
	"github.com/Schuchhardt/alsctl/pkg/ops"
	"github.com/Schuchhardt/alsctl/pkg/validate"
)

const instructions = `alsctl controls Live sets in two ways.

Offline tools (als_*) read .als files on disk. They never touch a running Live.
Prefer them for inspection and validation; edit sets offline with the alsctl CLI
while Live is closed.

Live tools talk to the set that is open in Live right now, through the
AlsctlBridge control surface on 127.0.0.1:9877. They act on whatever set is
open: call get_session_info first and check it is the set you expect. Track and
clip indices refer to that open set. Each call is one round trip on Live's main
thread, so batch work: add all notes of a clip in one add_notes_to_clip call, and
avoid polling get_session_snapshot (keep include_notes/include_params false
unless you need them).

If a live tool reports "outcome unknown", Live may have applied the change: read
the state before retrying.`

type param struct {
	Name        string
	Type        string // JSON Schema type
	Required    bool
	Default     any
	Description string
}

type liveTool struct {
	Name        string
	Command     string
	Description string
	Params      []param
	// Rename maps tool argument names to Remote Script parameter names.
	Rename map[string]string
	// Mutating overrides the get_* heuristic.
	Mutating *bool
	// PassParams forwards the "params" argument object as the command params.
	PassParams bool
}

func boolPtr(b bool) *bool { return &b }

func (t liveTool) mutating() bool {
	if t.Mutating != nil {
		return *t.Mutating
	}
	return !strings.HasPrefix(t.Command, "get_")
}

var destructive = map[string]bool{"delete_clip": true, "clear_notes_from_clip": true, "edit_structure": true}

func (t liveTool) schema() map[string]any {
	props := map[string]any{}
	var req []string
	for _, p := range t.Params {
		s := map[string]any{"type": p.Type}
		if p.Description != "" {
			s["description"] = p.Description
		}
		if p.Default != nil {
			s["default"] = p.Default
		}
		if p.Type == "array" {
			s["items"] = map[string]any{"type": "object"}
		}
		props[p.Name] = s
		if p.Required {
			req = append(req, p.Name)
		}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(req) > 0 {
		s["required"] = req
	}
	return s
}

func (t liveTool) annotations() *mcp.ToolAnnotations {
	a := &mcp.ToolAnnotations{ReadOnlyHint: !t.mutating(), OpenWorldHint: boolPtr(false)}
	if t.mutating() {
		a.DestructiveHint = boolPtr(destructive[t.Name])
	}
	return a
}

// Options configures the server.
type Options struct {
	Version string
	// Live is the bridge client; a default client is created when nil.
	Live *live.Client
	// NoLive leaves out the live tools.
	NoLive bool
}

// New builds the server.
func New(opt Options) *mcp.Server {
	if opt.Version == "" {
		opt.Version = "dev"
	}
	if opt.Live == nil {
		opt.Live = live.NewClient("")
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "alsctl", Version: opt.Version},
		&mcp.ServerOptions{Instructions: instructions})
	addOfflineTools(s)
	if !opt.NoLive {
		addLiveTools(s, opt.Live)
	}
	return s
}

// Run serves over stdio until the client disconnects.
func Run(ctx context.Context, opt Options) error {
	return New(opt).Run(ctx, &mcp.StdioTransport{})
}

func textResult(v any) (*mcp.CallToolResult, error) {
	var b []byte
	switch x := v.(type) {
	case json.RawMessage:
		var buf bytes.Buffer
		if json.Indent(&buf, x, "", "  ") == nil {
			b = buf.Bytes()
		} else {
			b = x
		}
	default:
		var err error
		if b, err = json.MarshalIndent(v, "", "  "); err != nil {
			return nil, err
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
}

func errorResult(err error) *mcp.CallToolResult {
	msg := err.Error()
	var ce *live.CommandError
	if errors.As(err, &ce) && len(ce.Details) > 0 {
		if d, e := json.Marshal(ce.Details); e == nil {
			msg += "\ndetails: " + string(d)
		}
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func decodeArgs(raw json.RawMessage) (map[string]any, error) {
	args := map[string]any{}
	if len(raw) == 0 {
		return args, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&args); err != nil {
		return nil, fmt.Errorf("arguments: %w", err)
	}
	return args, nil
}

// commandParams turns tool arguments into Remote Script params. Arguments the
// caller did not send are left out so the script's own defaults apply.
func (t liveTool) commandParams(args map[string]any) (map[string]any, error) {
	if t.PassParams {
		p, ok := args["params"].(map[string]any)
		if !ok {
			if args["params"] == nil {
				return map[string]any{}, nil
			}
			return nil, errors.New(`"params" must be an object`)
		}
		return p, nil
	}
	out := map[string]any{}
	for _, p := range t.Params {
		v, ok := args[p.Name]
		if !ok || v == nil {
			if p.Required {
				return nil, fmt.Errorf("missing required argument %q", p.Name)
			}
			continue
		}
		name := p.Name
		if r, ok := t.Rename[name]; ok {
			name = r
		}
		out[name] = v
	}
	return out, nil
}

func addLiveTools(s *mcp.Server, c *live.Client) {
	for _, t := range liveTools {
		t := t
		s.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.schema(), Annotations: t.annotations()},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				args, err := decodeArgs(req.Params.Arguments)
				if err != nil {
					return errorResult(err), nil
				}
				params, err := t.commandParams(args)
				if err != nil {
					return errorResult(err), nil
				}
				res, err := c.Call(ctx, t.Command, params)
				if err != nil {
					return errorResult(err), nil
				}
				return textResult(res)
			})
	}

	s.AddTool(&mcp.Tool{
		Name:        "get_remote_script_info",
		Description: "Handshake with the Remote Script running in Live: name, version, port and the commands it supports. Use it to check that Live is reachable.",
		InputSchema: map[string]any{"type": "object"},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		info, err := c.Ping(ctx)
		if err != nil {
			return errorResult(err), nil
		}
		return textResult(info)
	})

	s.AddTool(&mcp.Tool{
		Name: "load_drum_kit",
		Description: "Load a drum rack and then load a specific drum kit into it.\n\n" +
			"Loads rack_uri on the track, lists the browser items at kit_path and loads the first loadable one.",
		InputSchema: map[string]any{"type": "object", "required": []string{"track_index", "rack_uri", "kit_path"},
			"properties": map[string]any{
				"track_index": map[string]any{"type": "integer", "description": "The index of the track to load on"},
				"rack_uri":    map[string]any{"type": "string", "description": "The URI of the drum rack to load (e.g., 'Drums/Drum Rack')"},
				"kit_path":    map[string]any{"type": "string", "description": "Path to the drum kit inside the browser (e.g., 'drums/acoustic/kit1')"},
			}},
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := decodeArgs(req.Params.Arguments)
		if err != nil {
			return errorResult(err), nil
		}
		res, err := loadDrumKit(ctx, c, args)
		if err != nil {
			return errorResult(err), nil
		}
		return textResult(res)
	})
}

func loadDrumKit(ctx context.Context, c *live.Client, args map[string]any) (map[string]any, error) {
	track, rack, kitPath := args["track_index"], args["rack_uri"], args["kit_path"]
	if track == nil || rack == nil || kitPath == nil {
		return nil, errors.New("track_index, rack_uri and kit_path are required")
	}
	raw, err := c.Call(ctx, "load_browser_item", map[string]any{"track_index": track, "item_uri": rack})
	if err != nil {
		return nil, err
	}
	var loaded struct {
		Loaded bool `json:"loaded"`
	}
	_ = json.Unmarshal(raw, &loaded)
	if !loaded.Loaded {
		return nil, fmt.Errorf("drum rack %v was not loaded", rack)
	}
	raw, err = c.Call(ctx, "get_browser_items_at_path", map[string]any{"path": kitPath})
	if err != nil {
		return nil, fmt.Errorf("rack loaded, but listing %v failed: %w", kitPath, err)
	}
	var items struct {
		Items []struct {
			Name       string `json:"name"`
			URI        string `json:"uri"`
			IsLoadable bool   `json:"is_loadable"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	for _, it := range items.Items {
		if it.IsLoadable {
			if _, err := c.Call(ctx, "load_browser_item", map[string]any{"track_index": track, "item_uri": it.URI}); err != nil {
				return nil, fmt.Errorf("rack loaded, but loading kit %q failed: %w", it.Name, err)
			}
			return map[string]any{"rack": rack, "kit": it.Name, "kit_uri": it.URI, "track_index": track}, nil
		}
	}
	return nil, fmt.Errorf("rack loaded, but no loadable kit at %v", kitPath)
}

func addOfflineTools(s *mcp.Server) {
	type inspectIn struct {
		Path string `json:"path" jsonschema:"path of the .als file"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "als_inspect",
		Description: "Read a Live set from disk (offline, Live need not be open): version, tempo, time signature, tracks with ids, groups, routing, device and clip counts, scenes and locators.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in inspectIn) (*mcp.CallToolResult, als.Summary, error) {
		set, err := als.Open(in.Path)
		if err != nil {
			return nil, als.Summary{}, err
		}
		return nil, set.Summarize(), nil
	})

	type validateIn struct {
		Paths      []string `json:"paths" jsonschema:"paths of .als files"`
		CheckFiles bool     `json:"check_files,omitempty" jsonschema:"also report sample paths missing on this machine"`
	}
	type fileReport struct {
		Path     string             `json:"path"`
		Error    string             `json:"error,omitempty"`
		Worst    string             `json:"worst,omitempty"`
		Findings []validate.Finding `json:"findings"`
	}
	type validateOut struct {
		Files []fileReport `json:"files"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "als_validate",
		Description: "Validate Live sets on disk (offline): duplicate or out-of-range ids, broken automation references, " +
			"group routing that crashes Live, clip slots vs scenes, sends vs returns, missing main-track envelopes. " +
			"Run it on a set before opening it in Live after any offline edit.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in validateIn) (*mcp.CallToolResult, validateOut, error) {
		var out validateOut
		for _, p := range in.Paths {
			fr := fileReport{Path: p, Findings: []validate.Finding{}}
			set, err := als.Open(p)
			if err != nil {
				fr.Error = err.Error()
			} else {
				rep := validate.Run(set, validate.Options{CheckFiles: in.CheckFiles})
				fr.Findings = rep.Findings
				if w := rep.Worst(); w >= 0 {
					fr.Worst = w.String()
				}
			}
			out.Files = append(out.Files, fr)
		}
		return nil, out, nil
	})
	type clipsIn struct {
		Path  string `json:"path" jsonschema:"path of the .als file"`
		Track string `json:"track,omitempty" jsonschema:"track name, id:N or index; empty lists every MIDI track"`
		Clip  string `json:"clip,omitempty" jsonschema:"with track: slot:SCENE, arr:N, at:BEATS or the clip name, to get its notes"`
	}
	type clipsOut struct {
		Clips []ops.ClipInfo `json:"clips,omitempty"`
		Clip  *ops.Clip      `json:"clip,omitempty"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "als_clips",
		Description: "Read the MIDI clips of a Live set on disk (offline): without clip, list them (session slots and " +
			"arrangement, with selectors); with track and clip, return that clip and its notes (pitch, start_time, " +
			"duration, velocity in beats). To write clips offline use the alsctl CLI (clip add/notes/import) while Live is closed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in clipsIn) (*mcp.CallToolResult, clipsOut, error) {
		set, err := als.Open(in.Path)
		if err != nil {
			return nil, clipsOut{}, err
		}
		if in.Clip != "" {
			if in.Track == "" {
				return nil, clipsOut{}, fmt.Errorf("clip needs track")
			}
			c, err := ops.ReadClip(set, in.Track, in.Clip)
			if err != nil {
				return nil, clipsOut{}, err
			}
			return nil, clipsOut{Clip: &c}, nil
		}
		list, err := ops.ListClips(set, in.Track)
		return nil, clipsOut{Clips: list}, err
	})

	type autoIn struct {
		Path   string `json:"path" jsonschema:"path of the .als file"`
		Track  string `json:"track" jsonschema:"track name, id:N, index, or main"`
		Param  string `json:"param,omitempty" jsonschema:"volume, pan, mute, send:RETURN, tempo, or a device parameter with device; empty lists the track's envelopes"`
		Device string `json:"device,omitempty" jsonschema:"device on the track (index, id:N or name) for a device parameter"`
	}
	type autoOut struct {
		Envelopes []ops.Envelope `json:"envelopes"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "als_automation",
		Description: "Read arrangement automation of a Live set on disk (offline): a track's envelopes, or one parameter's points (time in beats, value in the parameter's units).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in autoIn) (*mcp.CallToolResult, autoOut, error) {
		set, err := als.Open(in.Path)
		if err != nil {
			return nil, autoOut{}, err
		}
		if in.Param == "" {
			es, err := ops.ListEnvelopes(set, in.Track)
			return nil, autoOut{Envelopes: es}, err
		}
		e, err := ops.ReadEnvelope(set, in.Track, in.Device, in.Param)
		return nil, autoOut{Envelopes: []ops.Envelope{e}}, err
	})

	type diffIn struct {
		Old string `json:"old" jsonschema:"path of the older .als (e.g. a backup)"`
		New string `json:"new" jsonschema:"path of the newer .als"`
	}
	type diffOut struct {
		Changes []diff.Change `json:"changes"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "als_diff",
		Description: "Differences between two versions of a Live set on disk, by meaning: tempo, locators, scenes, tracks, " +
			"mixer, routing, devices and parameters, plug-in state, MIDI clips and notes, automation. Tracks and devices " +
			"are matched by id, so compare versions of one set (a set and its backup).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in diffIn) (*mcp.CallToolResult, diffOut, error) {
		a, err := als.Open(in.Old)
		if err != nil {
			return nil, diffOut{}, err
		}
		b, err := als.Open(in.New)
		if err != nil {
			return nil, diffOut{}, err
		}
		return nil, diffOut{Changes: diff.Compare(a, b)}, nil
	})

	type planIn struct {
		Path      string `json:"path" jsonschema:"path of the .als file"`
		Changeset string `json:"changeset" jsonschema:"path of a changeset (.yaml or .json)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "als_plan",
		Description: "Run a changeset (YAML or JSON list of steps: " + strings.Join(changeset.Ops(), ", ") + ") on a Live set " +
			"in memory and return what each step would change and the resulting differences. Writes nothing; apply it " +
			"with `alsctl apply` while Live is closed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in planIn) (*mcp.CallToolResult, *changeset.Plan, error) {
		p, _, err := changeset.MakePlan(in.Path, in.Changeset)
		return nil, p, err
	})
}
