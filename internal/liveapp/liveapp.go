// Package liveapp starts, stops and watches the Live application itself.
//
// Quitting always goes through the application's own Quit, so Live asks
// before discarding unsaved changes; alsctl never force-quits Live.
package liveapp

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Schuchhardt/alsctl/internal/live"
)

// BundleID is Live's macOS bundle identifier (all editions).
const BundleID = "com.ableton.live"

// Process describes a running Live.
type Process struct {
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// Hooks for tests.
var (
	runCmd    = defaultRun
	pollEvery = 500 * time.Millisecond
)

func defaultRun(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// ErrUnsupported is returned off macOS.
var ErrUnsupported = errors.New("starting and quitting Live is only supported on macOS for now")

// Find returns the running Live, or nil.
func Find(ctx context.Context) (*Process, error) {
	if runtime.GOOS != "darwin" {
		return nil, ErrUnsupported
	}
	out, err := runCmd(ctx, "pgrep", "-x", "Live")
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return nil, nil
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil {
		return nil, err
	}
	p := &Process{PID: pid}
	if out, err := runCmd(ctx, "env", "LC_ALL=C", "ps", "-o", "lstart=", "-p", fields[0]); err == nil {
		// e.g. "Sat Dec  5 19:24:31 2026"
		if t, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.TrimSpace(string(out)), time.Local); err == nil {
			p.Started = t
		}
	}
	return p, nil
}

// Quit asks Live to quit and waits until it has. If Live is still open after
// notice, onWaiting is called once (Live is most likely asking whether to save).
func Quit(ctx context.Context, timeout, notice time.Duration, onWaiting func()) error {
	if runtime.GOOS != "darwin" {
		return ErrUnsupported
	}
	script := `ignoring application responses
tell application id "` + BundleID + `" to quit
end ignoring`
	if _, err := runCmd(ctx, "osascript", "-e", script); err != nil {
		return fmt.Errorf("asking Live to quit: %w", err)
	}
	start := time.Now()
	warned := false
	for {
		p, err := Find(ctx)
		if err != nil {
			return err
		}
		if p == nil {
			return nil
		}
		elapsed := time.Since(start)
		if !warned && elapsed >= notice && onWaiting != nil {
			onWaiting()
			warned = true
		}
		if elapsed >= timeout {
			return fmt.Errorf("Live is still open after %s: it is probably asking whether to save the set; answer it in Live (alsctl never force-quits)", timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// Launch starts Live (it opens its default set or template).
func Launch(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return ErrUnsupported
	}
	if _, err := runCmd(ctx, "open", "-b", BundleID); err != nil {
		return fmt.Errorf("starting Live: %w", err)
	}
	return nil
}

// WaitBridge polls the Remote Script until it answers (and, when version is
// set, reports that script version) or timeout passes.
func WaitBridge(ctx context.Context, addr, version string, timeout time.Duration) (live.ScriptInfo, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		c := live.NewClient(addr)
		c.DialTimeout = time.Second
		c.Timeout = 3 * time.Second
		info, err := c.Ping(ctx)
		c.Close()
		if err == nil {
			if version == "" || info.ScriptVersion == version {
				return info, nil
			}
			err = fmt.Errorf("bridge answers with version %s, waiting for %s", info.ScriptVersion, version)
		}
		last = err
		if time.Now().After(deadline) {
			return live.ScriptInfo{}, fmt.Errorf("bridge not ready after %s: %w", timeout, last)
		}
		select {
		case <-ctx.Done():
			return live.ScriptInfo{}, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}
