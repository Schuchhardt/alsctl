# Changelog

## Unreleased

- Lossless XML tree for Live sets: byte-identical round trip, Live-style layout for edited nodes.
- Container: gzip with Live's header, atomic writes, timestamped backups, refusal to write while Live runs or when the file changed since it was read.
- Id spaces (pointee and list-local), allocator, subtree cloning that remaps internal automation references.
- `alsctl inspect`, `alsctl validate`, `alsctl debug roundtrip`.
- AlsctlBridge Remote Script, derived from ableton-mcp 1.9.0 (MIT): quiet log, light `get_session_snapshot` by default, passive listeners off, no warp-marker errors on MIDI clips, config in `~/.config/alsctl/`.
- `alsctl mcp`: MCP server over stdio with offline tools (`als_inspect`, `als_validate`) and live tools forwarded to the bridge over one persistent connection; no telemetry.
- `alsctl live ping`, `alsctl live call`, `alsctl bridge install`, `alsctl bridge print`.
