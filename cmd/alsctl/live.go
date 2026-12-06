package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/bridge"
	"github.com/Schuchhardt/alsctl/internal/live"
	"github.com/Schuchhardt/alsctl/internal/liveapp"
	"github.com/Schuchhardt/alsctl/internal/mcpserver"
	"github.com/Schuchhardt/alsctl/internal/smoke"
)

func mcpCmd(g *globals) *cobra.Command {
	var noLive bool
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run the MCP server on stdio (offline .als tools plus live tools through AlsctlBridge)",
		Long: "Runs a Model Context Protocol server on stdin/stdout. Register it in an MCP client, e.g.\n" +
			"  claude mcp add alsctl -- alsctl mcp\n" +
			"Live tools need Live open with the AlsctlBridge control surface (alsctl bridge install).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return mcpserver.Run(cmd.Context(), mcpserver.Options{Version: version, NoLive: noLive})
		},
	}
	cmd.Flags().BoolVar(&noLive, "offline", false, "expose only the offline .als tools")
	return cmd
}

func liveCmd(g *globals) *cobra.Command {
	var addr string
	var timeout time.Duration
	l := &cobra.Command{Use: "live", Short: "Talk to the set open in Live (through the AlsctlBridge Remote Script)"}
	l.PersistentFlags().StringVar(&addr, "addr", "", "bridge address (default $ALSCTL_LIVE_ADDR or "+live.DefaultAddr+")")
	l.PersistentFlags().DurationVar(&timeout, "timeout", 0, "round-trip timeout (default 15s)")
	client := func() *live.Client {
		c := live.NewClient(addr)
		c.Timeout = timeout
		return c
	}
	l.AddCommand(&cobra.Command{
		Use:   "ping",
		Short: "Check that Live and the Remote Script answer",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c := client()
			defer c.Close()
			info, err := c.Ping(cmd.Context())
			if err != nil {
				return err
			}
			return g.emit(info, func(w io.Writer) {
				fmt.Fprintf(w, "%s %s on port %d, %d commands\n", info.Name, info.ScriptVersion, info.Port, len(info.Capabilities))
				if info.Name != bridge.Name {
					fmt.Fprintf(w, "note: this is %q, not %s; run `alsctl bridge install` and select %s in Live's preferences\n", info.Name, bridge.Name, bridge.Name)
				}
			})
		},
	})
	var benchN int
	bench := &cobra.Command{
		Use:   "bench [COMMAND]",
		Short: "Time a read-only command over one connection (default get_script_info)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			command := "get_script_info"
			if len(args) == 1 {
				command = args[0]
			}
			if !strings.HasPrefix(command, "get_") {
				return fmt.Errorf("bench only runs read-only get_* commands, not %q", command)
			}
			c := client()
			defer c.Close()
			res, err := benchmark(cmd.Context(), c, command, benchN)
			if err != nil {
				return err
			}
			return g.emit(res, func(w io.Writer) {
				fmt.Fprintf(w, "%s x%d over one connection: min %.1f ms, median %.1f ms, p95 %.1f ms, max %.1f ms\n",
					command, res.N, res.MinMS, res.MedianMS, res.P95MS, res.MaxMS)
			})
		},
	}
	bench.Flags().IntVarP(&benchN, "count", "n", 20, "number of calls")
	l.AddCommand(bench)
	l.AddCommand(liveStatusCmd(g, &addr), liveWaitCmd(g, &addr), liveRestartCmd(g, &addr), liveSmokeCmd(g, &addr))
	l.AddCommand(&cobra.Command{
		Use:   "call COMMAND [PARAMS_JSON|-]",
		Short: "Send one raw command (params as a JSON object, or - to read it from stdin)",
		Long: "Sends one command to the Remote Script and prints its result as JSON.\n" +
			"Mutating commands act on whatever set is open in Live.\n\n" +
			"  alsctl live call get_session_info\n" +
			"  alsctl live call set_tempo '{\"tempo\": 124}'",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]any{}
			if len(args) == 2 {
				src := []byte(args[1])
				if args[1] == "-" {
					var err error
					if src, err = io.ReadAll(os.Stdin); err != nil {
						return err
					}
				}
				dec := json.NewDecoder(strings.NewReader(string(src)))
				dec.UseNumber()
				if err := dec.Decode(&params); err != nil {
					return fmt.Errorf("params: %w", err)
				}
			}
			c := client()
			defer c.Close()
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			res, err := c.Call(ctx, args[0], params)
			if err != nil {
				return err
			}
			var v any
			if err := json.Unmarshal(res, &v); err != nil {
				return err
			}
			enc := json.NewEncoder(g.out)
			enc.SetIndent("", "  ")
			return enc.Encode(v)
		},
	})
	return l
}

func bridgeCmd(g *globals) *cobra.Command {
	b := &cobra.Command{Use: "bridge", Short: "Manage the AlsctlBridge Remote Script"}
	var dir string
	install := &cobra.Command{
		Use:   "install",
		Short: "Install AlsctlBridge into Live's User Library (backing up any previous copy)",
		Long: "Copies the AlsctlBridge Remote Script into <User Library>/Remote Scripts/AlsctlBridge.\n" +
			"A previous AlsctlBridge folder is moved to ~/.alsctl/backups/. Then, in Live:\n" +
			"Settings > Link, Tempo & MIDI > Control Surface: AlsctlBridge (and unselect AbletonMCP,\n" +
			"which uses the same port). Restart Live if it was open.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			target := dir
			if target == "" {
				var err error
				if target, err = bridge.DefaultRemoteScriptsDir(); err != nil {
					return err
				}
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			res, err := bridge.Install(target, filepath.Join(home, ".alsctl", "backups"))
			if err != nil {
				return err
			}
			return g.emit(res, func(w io.Writer) {
				fmt.Fprintf(w, "installed %s (%d files)\n", res.Dir, res.Files)
				if res.Backup != "" {
					fmt.Fprintf(w, "previous version moved to %s\n", res.Backup)
				}
				fmt.Fprintln(w, "In Live: Settings > Link, Tempo & MIDI > Control Surface > AlsctlBridge (unselect AbletonMCP). Restart Live if it is open.")
			})
		},
	}
	install.Flags().StringVar(&dir, "dir", "", "Remote Scripts folder (default: the User Library's)")
	b.AddCommand(install)
	b.AddCommand(&cobra.Command{
		Use:   "print",
		Short: "Print the embedded Remote Script source",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := g.out.Write(bridge.Source())
			return err
		},
	})
	return b
}

type benchResult struct {
	Command  string  `json:"command"`
	N        int     `json:"n"`
	MinMS    float64 `json:"min_ms"`
	MedianMS float64 `json:"median_ms"`
	P95MS    float64 `json:"p95_ms"`
	MaxMS    float64 `json:"max_ms"`
}

func benchmark(ctx context.Context, c *live.Client, command string, n int) (benchResult, error) {
	if n < 1 {
		n = 1
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Connect and warm up outside the measurement.
	if _, err := c.Call(ctx, command, nil); err != nil {
		return benchResult{}, err
	}
	xs := make([]float64, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		if _, err := c.Call(ctx, command, nil); err != nil {
			return benchResult{}, err
		}
		xs = append(xs, float64(time.Since(start).Microseconds())/1000)
	}
	sort.Float64s(xs)
	return benchResult{Command: command, N: n, MinMS: xs[0], MedianMS: xs[n/2],
		P95MS: xs[min(n-1, n*95/100)], MaxMS: xs[n-1]}, nil
}

type liveStatus struct {
	Running bool             `json:"running"`
	Process *liveapp.Process `json:"process,omitempty"`
	Bridge  *live.ScriptInfo `json:"bridge,omitempty"`
	IOMode  string           `json:"io_mode,omitempty"`
	SetName *string          `json:"set_name,omitempty"`
	Error   string           `json:"bridge_error,omitempty"`
}

func readStatus(ctx context.Context, addr string) (liveStatus, error) {
	var st liveStatus
	p, err := liveapp.Find(ctx)
	if err != nil {
		return st, err
	}
	st.Running, st.Process = p != nil, p
	c := live.NewClient(addr)
	c.DialTimeout, c.Timeout = time.Second, 3*time.Second
	defer c.Close()
	info, err := c.Ping(ctx)
	if err != nil {
		st.Error = err.Error()
		return st, nil
	}
	st.Bridge = &info
	if raw, err := c.Call(ctx, "get_script_info", nil); err == nil {
		var x struct {
			IOMode string `json:"io_mode"`
		}
		_ = json.Unmarshal(raw, &x)
		st.IOMode = x.IOMode
	}
	if raw, err := c.Call(ctx, "get_session_info", nil); err == nil {
		var x struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &x) == nil {
			st.SetName = &x.Name
		}
	}
	return st, nil
}

func liveStatusCmd(g *globals, addr *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Is Live running (pid, start time), does the bridge answer, which set is open",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := readStatus(ctxOf(cmd), *addr)
			if err != nil {
				return err
			}
			return g.emit(st, func(w io.Writer) {
				if !st.Running {
					fmt.Fprintln(w, "Live is not running")
				} else {
					fmt.Fprintf(w, "Live running, pid %d, started %s\n", st.Process.PID, st.Process.Started.Format(time.DateTime))
				}
				if st.Bridge != nil {
					name := "(unsaved)"
					if st.SetName != nil && *st.SetName != "" {
						name = *st.SetName
					}
					fmt.Fprintf(w, "bridge %s %s, io %s, set %s\n", st.Bridge.Name, st.Bridge.ScriptVersion, st.IOMode, name)
				} else {
					fmt.Fprintf(w, "bridge not answering: %s\n", st.Error)
				}
			})
		},
	}
}

func liveWaitCmd(g *globals, addr *string) *cobra.Command {
	var version string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Wait until Live's bridge answers (optionally a given script version)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			a := *addr
			if a == "" {
				a = live.Addr()
			}
			info, err := liveapp.WaitBridge(ctxOf(cmd), a, version, timeout)
			if err != nil {
				return err
			}
			return g.emit(info, func(w io.Writer) {
				fmt.Fprintf(w, "%s %s ready\n", info.Name, info.ScriptVersion)
			})
		},
	}
	cmd.Flags().StringVar(&version, "version", "", "wait for this script version")
	cmd.Flags().DurationVar(&timeout, "timeout", 3*time.Minute, "give up after")
	return cmd
}

func liveRestartCmd(g *globals, addr *string) *cobra.Command {
	var quitTimeout, startTimeout time.Duration
	var allowSaved bool
	var version string
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Quit Live normally, start it again and wait for the bridge (macOS)",
		Long: "Asks Live to quit through the application (never a forced kill), so Live still asks\n" +
			"before discarding unsaved changes; the command waits for that answer. Refuses when a\n" +
			"saved set is open, or when the bridge cannot tell which set is open, unless\n" +
			"--allow-saved-set. Then starts Live and waits for the bridge.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := ctxOf(cmd)
			a := *addr
			if a == "" {
				a = live.Addr()
			}
			st, err := readStatus(ctx, a)
			if err != nil {
				return err
			}
			if st.Running {
				switch {
				case allowSaved:
				case st.Bridge == nil:
					return fmt.Errorf("Live is running but the bridge does not answer, so the open set is unknown; quit Live yourself or pass --allow-saved-set")
				case st.SetName != nil && *st.SetName != "":
					return fmt.Errorf("the saved set %q is open; save and close it yourself, or pass --allow-saved-set", *st.SetName)
				}
				fmt.Fprintf(g.errOut, "asking Live (pid %d) to quit...\n", st.Process.PID)
				err := liveapp.Quit(ctx, quitTimeout, 5*time.Second, func() {
					fmt.Fprintln(g.errOut, "Live is still open: it is probably asking whether to save the set. Answer it in Live; waiting.")
				})
				if err != nil {
					return err
				}
			}
			fmt.Fprintln(g.errOut, "starting Live...")
			if err := liveapp.Launch(ctx); err != nil {
				return err
			}
			info, err := liveapp.WaitBridge(ctx, a, version, startTimeout)
			if err != nil {
				return err
			}
			p, _ := liveapp.Find(ctx)
			res := map[string]any{"bridge": info, "process": p}
			return g.emit(res, func(w io.Writer) {
				fmt.Fprintf(w, "Live restarted (pid %d), %s %s ready\n", p.PID, info.Name, info.ScriptVersion)
			})
		},
	}
	cmd.Flags().DurationVar(&quitTimeout, "quit-timeout", 3*time.Minute, "how long to wait for Live to quit (e.g. for you to answer a save dialog)")
	cmd.Flags().DurationVar(&startTimeout, "start-timeout", 3*time.Minute, "how long to wait for the bridge after starting Live")
	cmd.Flags().BoolVar(&allowSaved, "allow-saved-set", false, "restart even when a saved set is open (Live still asks before discarding changes)")
	cmd.Flags().StringVar(&version, "version", "", "wait for this bridge script version")
	return cmd
}

func ctxOf(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func liveSmokeCmd(g *globals, addr *string) *cobra.Command {
	var opt smoke.Options
	cmd := &cobra.Command{
		Use:   "smoke SET.als...",
		Short: "Open copies of sets in the running Live and check that it loads them",
		Long: "For each set, writes a copy into its own project folder (with the \"Ableton Project Info\"\n" +
			"found next to the set, or --project-info), opens it in Live, and reads Live's log: corrupt\n" +
			"document, files it could not open, errors, crash. Then compares what Live shows through\n" +
			"the bridge (tempo, time signature, tracks, clips, devices) with what alsctl reads.\n\n" +
			"The given files are never opened, only copies. Refused while Live plays. Opening a set\n" +
			"replaces the one open in Live: save it first, or Live will ask (and the test stops).",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opt.Addr = *addr
			if !g.json {
				opt.Progress = func(s string) { fmt.Fprintln(g.errOut, s) }
			}
			res, err := smoke.Run(ctxOf(cmd), args, opt)
			if err != nil {
				return err
			}
			failed := 0
			for _, r := range res {
				if !r.OK {
					failed++
				}
			}
			if err := g.emit(res, func(w io.Writer) {
				for _, r := range res {
					verdict := "ok"
					if !r.OK {
						verdict = "FAIL: " + r.Problem
					}
					fmt.Fprintf(w, "%s: %s (%.1f s)\n", r.Set, verdict, r.Seconds)
					for _, c := range r.Checks {
						mark := "ok"
						if !c.OK {
							mark = "MISMATCH"
						} else if strings.HasPrefix(c.Got, "not compared") {
							mark = c.Got
						}
						fmt.Fprintf(w, "  %-24s %s", c.What, mark)
						if !c.OK {
							fmt.Fprintf(w, "  alsctl: %s  Live: %s", c.Want, c.Got)
						}
						fmt.Fprintln(w)
					}
					for _, x := range r.Corrupt {
						fmt.Fprintln(w, "  corrupt:", x)
					}
					if n := len(r.Files); n > 0 {
						fmt.Fprintf(w, "  %d files Live could not open, e.g. %s\n", n, r.Files[0])
					}
					for _, x := range r.Errors {
						fmt.Fprintln(w, "  log:", x)
					}
				}
				if len(res) < len(args) {
					fmt.Fprintf(w, "stopped after %d of %d sets\n", len(res), len(args))
				}
			}); err != nil {
				return err
			}
			if failed > 0 || len(res) < len(args) {
				return exitError{code: 1}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&opt.LogPath, "log", "", "Live's Log.txt (default: the newest Live 12 one)")
	cmd.Flags().StringVar(&opt.Workdir, "workdir", "", "where to write the copies (default: a new temporary folder)")
	cmd.Flags().StringVar(&opt.ProjectInfo, "project-info", "", "\"Ableton Project Info\" folder to copy next to each copy")
	cmd.Flags().DurationVar(&opt.LoadTimeout, "load-timeout", 3*time.Minute, "give up on a set that takes longer to load")
	return cmd
}
