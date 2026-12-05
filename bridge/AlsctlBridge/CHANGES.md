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
- `get_script_info` reports `name: AlsctlBridge`, `script_version: 2.0.0` and
  `based_on`.

No telemetry is sent by this script (the upstream script sends none either; the
upstream MCP server does, and alsctl does not use it).
