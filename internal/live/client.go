// Package live talks to a running Live through the AlsctlBridge Remote Script
// (or the AbletonMCP script it derives from): JSON commands over a local TCP
// socket, executed on Live's main thread.
//
// Wire protocol, as implemented by the script: the client writes one JSON
// object {"type": "...", "params": {...}} and the script answers with one JSON
// object {"status": "success", "result": ...} or {"status": "error", "message":
// ..., "error": {"code", "command", "details"}}. There is no framing: each side
// parses complete JSON values from the stream.
package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

// DefaultAddr is where the Remote Script listens.
const DefaultAddr = "127.0.0.1:9877"

// Addr returns ALSCTL_LIVE_ADDR or DefaultAddr.
func Addr() string {
	if a := os.Getenv("ALSCTL_LIVE_ADDR"); a != "" {
		return a
	}
	return DefaultAddr
}

// CommandError is an error reported by the Remote Script. The command was
// received and rejected (or failed and was rolled back, see Details).
type CommandError struct {
	Command string         `json:"command"`
	Code    string         `json:"code,omitempty"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *CommandError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Command, e.Message, e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Command, e.Message)
}

// ErrNotRunning means nothing accepted the connection: Live is closed or the
// Remote Script is not selected as a control surface.
var ErrNotRunning = errors.New("cannot reach Live: is Live open with the AlsctlBridge control surface selected?")

// UnknownOutcomeError means the connection failed after the command was sent.
// Live may or may not have executed it; read the state before retrying.
type UnknownOutcomeError struct {
	Command string
	Err     error
}

func (e *UnknownOutcomeError) Error() string {
	return fmt.Sprintf("%s: outcome unknown, Live may have applied it (read the state before retrying): %v", e.Command, e.Err)
}

func (e *UnknownOutcomeError) Unwrap() error { return e.Err }

// Client keeps one connection and serializes commands over it.
type Client struct {
	Addr string
	// DialTimeout bounds connecting (default 2 s).
	DialTimeout time.Duration
	// Timeout bounds one command round trip (default 15 s, a little above the
	// script's own 10 s queue timeout so its error reply is not lost).
	Timeout time.Duration

	mu   sync.Mutex
	conn net.Conn
	dec  *json.Decoder
}

// NewClient returns a client for addr (Addr() when empty).
func NewClient(addr string) *Client {
	if addr == "" {
		addr = Addr()
	}
	return &Client{Addr: addr}
}

func (c *Client) dial(ctx context.Context) error {
	if c.conn != nil {
		return nil
	}
	dt := c.DialTimeout
	if dt == 0 {
		dt = 2 * time.Second
	}
	d := net.Dialer{Timeout: dt}
	conn, err := d.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrNotRunning, err)
	}
	c.conn = conn
	c.dec = json.NewDecoder(conn)
	c.dec.UseNumber()
	return nil
}

// Close drops the connection.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeLocked()
}

func (c *Client) closeLocked() error {
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn, c.dec = nil, nil
	return err
}

type request struct {
	Type   string         `json:"type"`
	Params map[string]any `json:"params"`
}

type response struct {
	Status  string          `json:"status"`
	Result  json.RawMessage `json:"result"`
	Message string          `json:"message"`
	Error   *struct {
		Code    string         `json:"code"`
		Command string         `json:"command"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

// Call sends one command and returns its raw result.
func (c *Client) Call(ctx context.Context, command string, params map[string]any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	payload, err := json.Marshal(request{Type: command, Params: params})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	// Connecting may be retried: nothing has been sent yet.
	if err := c.dial(ctx); err != nil {
		return nil, err
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
		if command == "create_audio_clip" {
			timeout = 65 * time.Second
		}
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)

	if _, err := c.conn.Write(payload); err != nil {
		// A stale connection (Live restarted) fails here, usually before the
		// script read anything; still, the stream state is unknown.
		c.closeLocked()
		return nil, &UnknownOutcomeError{Command: command, Err: err}
	}
	var resp response
	if err := c.dec.Decode(&resp); err != nil {
		c.closeLocked()
		return nil, &UnknownOutcomeError{Command: command, Err: err}
	}
	if resp.Status != "success" {
		ce := &CommandError{Command: command, Message: resp.Message}
		if resp.Error != nil {
			ce.Code, ce.Details = resp.Error.Code, resp.Error.Details
		}
		if ce.Message == "" {
			ce.Message = "unknown error"
		}
		return nil, ce
	}
	return resp.Result, nil
}

// Ping returns the script's handshake (get_script_info).
func (c *Client) Ping(ctx context.Context) (ScriptInfo, error) {
	var info ScriptInfo
	raw, err := c.Call(ctx, "get_script_info", nil)
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(raw, &info)
	return info, err
}

// ScriptInfo is the Remote Script handshake.
type ScriptInfo struct {
	Name            string   `json:"name"`
	ScriptVersion   string   `json:"script_version"`
	BasedOn         string   `json:"based_on,omitempty"`
	ProtocolVersion any      `json:"protocol_version"`
	Port            int      `json:"port"`
	Capabilities    []string `json:"capabilities"`
}

// Has reports whether the script advertises a command.
func (i ScriptInfo) Has(command string) bool {
	for _, c := range i.Capabilities {
		if c == command {
			return true
		}
	}
	return false
}
