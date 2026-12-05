# Changes from the AbletonMCP Remote Script 1.9.0

Upstream: https://github.com/ahujasid/ableton-mcp (MIT, see LICENSE-MIT).

- Renamed to AlsctlBridge so both scripts can be installed side by side.
  Select only one of them in Live's Link, Tempo & MIDI preferences: both listen
  on 127.0.0.1:9877 and use the same wire protocol.
- Log.txt: per-connection and per-command lines are written only when
  `ALSCTL_BRIDGE_VERBOSE=1`. The original wrote four lines per command.
- `_warp_markers_from_clip` returns immediately for MIDI clips. The original
  logged "Warp markers are only available for Audio Clips" for every MIDI clip
  on every snapshot.
- `get_session_snapshot` defaults to `include_notes=false, include_params=false`.
  The full dump runs on Live's main thread and took 0.7 to 2 seconds.
- "arrangement_clips unavailable" (group, return and main tracks) is debug-only.
- Passive UI listeners (used by ableton-mcp's dataset recorder) are off unless
  `ALSCTL_BRIDGE_PASSIVE=1`.
- Safety configuration is read from `~/.config/alsctl/safety.json`
  (or `ALSCTL_SAFETY_CONFIG`; `ABLETON_MCP_SAFETY_CONFIG` still works).
- `get_script_info` reports `name: AlsctlBridge`, `script_version`, `based_on`
  and `io_mode`.
- 2.1.0: sockets are served on Live's main thread (`ALSCTL_BRIDGE_IO=main`, the
  default): non-blocking accept/read/write from `update_display`, so a command
  is read, executed and answered in the same callback. The original
  thread-per-client design (`ALSCTL_BRIDGE_IO=threads`) needed several Live
  ticks per command because Python threads inside Live only run while Live runs
  Python: 300 ms median per command over one connection in Live 12.
- 2.1.0: `Live.Base.Timer` polls between ticks, on by default
  (`ALSCTL_BRIDGE_TIMER=0` or `bridge_config {"timer_interval": 0}` turns it
  off). It fires about every 10 ms in Live 12.0. Timer polls may start any
  command (`timer_exec`: `all`, `read_only`, `none`); multi-tick operations
  (verified property writes, track creation, playback) are still advanced only
  by `update_display`, so they finish on the next tick.
- 2.2.0: multi-tick operations are also advanced by timer polls, without
  changing when a failure is decided. Each of the 16 operations declares how:
  - wait-only or bounded read-only work (`start_playback`, `stop_playback`,
    `check_arrangement_sync`, `search_browser`, `create_locator`,
    `load_browser_item`, `duplicate_clip`): run as on a tick;
  - verify-and-rollback (`_transaction`, used by `set_tempo` and 10 other
    commands; `modify_notes`; scene/track/clip deletion; track/scene creation
    and duplication): a timer poll only runs a side-effect-free check that the
    effect is visible and, if it is, returns the same result a tick would. If
    not, the next tick verifies and rolls back as before.
  Timer polls never count toward `max_ticks`. Tests simulate writes Live
  applies at once, on the next tick, and never.
- Measured in Live 12.0, one connection, empty set: median per command 300 ms
  (2.0.0) → 100 ms (main-thread I/O) → 10 ms (with the timer).
  `create_clip`, `add_notes_to_clip`, `set_clip_name` run in < 2 ms inside the
  script; `set_tempo` and other verified writes take up to one tick more.
- 2.1.0: several commands sent in one write are all answered, in order.
- 2.1.0: `get_bridge_stats` (tick and timer periods, per-command latency inside
  the script, Live.Base.Timer probe) and `bridge_config`. Neither touches the set.

No telemetry is sent by this script (the upstream script sends none either; the
upstream MCP server does, and alsctl does not use it).
