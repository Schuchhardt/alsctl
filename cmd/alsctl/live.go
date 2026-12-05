package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Schuchhardt/alsctl/bridge"
	"github.com/Schuchhardt/alsctl/internal/live"
	"github.com/Schuchhardt/alsctl/internal/mcpserver"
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
