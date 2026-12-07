# Changelog

## Unreleased

- The release config no longer builds a Homebrew cask; releases ship archives and checksums only.

## 0.1.0 — 2026-12-06

First release.

- Lossless XML tree for Live sets: byte-identical round trip, Live-style layout for edited nodes.
- Container: gzip with Live's header, atomic writes, timestamped backups, refusal to write while Live runs or when the file changed since it was read.
- Id spaces (pointee and list-local), allocator, subtree cloning that remaps internal automation references.
- `alsctl inspect`, `alsctl validate`, `alsctl debug roundtrip`.
- AlsctlBridge Remote Script, derived from ableton-mcp 1.9.0 (MIT): quiet log, light `get_session_snapshot` by default, passive listeners off, no warp-marker errors on MIDI clips, config in `~/.config/alsctl/`.
- `alsctl mcp`: MCP server over stdio with offline tools (`als_inspect`, `als_validate`) and live tools forwarded to the bridge over one persistent connection; no telemetry.
- `alsctl live ping`, `alsctl live call`, `alsctl bridge install`, `alsctl bridge print`.
- AlsctlBridge 2.1.0: socket served on Live's main thread plus a `Live.Base.Timer`; median round trip 300 ms → ~10 ms in Live 12.0. Pipelined commands, `get_bridge_stats`, `bridge_config`.
- `alsctl live bench`, `live status`, `live wait`, `live restart` (macOS; normal quit only, never forced).
- `alsctl schema infer|show|check|diff`: a schema per Live version inferred from sets Live saved (structure, kinds, presence; never string values).
- `pkg/model`: typed wrappers generated from a synthetic skeleton fixture; setters never create elements. No schema inferred from real sets is committed.
- Offline edits (`pkg/ops`): `alsctl tempo`, `timesig`, `locator add|rename|move|rm|list`, `scene add|rm|set|list`, `track rename|color|dup|rm|group|ungroup`, `mixer`, `routing`; each validated before and after serialization, written only with `-o`, `--in-place` (backup) or `--dry-run`.
- Templates (`pkg/templates`, `alsctl templates import|list|show|rm`): track and device subtrees from your sets and `.adv` presets, stored locally with provenance, never shipped.
- `alsctl track add` from a template (fitted to the set's returns, scenes and routing); `alsctl device list|params|set|add|rm|preset`: devices from templates in category order, parameters by name within their ranges, VST2 `.fxp` programs into plug-in state.
- MIDI clips (`alsctl clip list|show|add|notes|import|export|rm`): arrangement and session clips from JSON (Live API note fields) or `.mid` files, cloned from a clip of the same set; whole-song import in one validated transaction; `.mid` export.
- Automation (`alsctl automation list|show|set|rm`): arrangement envelopes for mixer and device parameters, values checked against each parameter's range, dB for faders, tempo envelope kept.
- Validator: overlapping arrangement clips, duplicate key tracks, overlapping notes of one pitch, unsorted envelope events.
- MCP: read-only offline tools `als_clips` and `als_automation`.
- Changesets (`alsctl plan`, `alsctl apply`, `pkg/changeset`): every offline edit as a YAML or JSON step; one validated transaction; saved plans pin the set, the changeset, the files it reads and the result. Reference in `docs/changesets.md`.
- `alsctl diff` (`pkg/diff`): differences between two versions of a set by meaning (mixer, devices, parameters, plug-in state, notes, automation, scenes, locators), `--exit-code`.
- MCP: read-only offline tools `als_diff` and `als_plan`.
- `alsctl live smoke` (`internal/smoke`): opens copies of sets in the running Live, reads its log (corrupt document, unopenable files, errors, crash) and compares tempo, time signature, tracks, clips and devices as Live shows them with the file.
- Fix: adding or removing a scene (and fitting a template track to a set) now also resizes the freeze-sequencer slot list; Live refused such sets ("Slot count mismatch"). New validator check `slot_count_mismatch`.
- Release tooling: GoReleaser builds for macOS, Linux and Windows, a draft GitHub release on a `v*` tag, and a Homebrew cask in `Schuchhardt/homebrew-tap` when a tap token is configured.
- AlsctlBridge 2.2.0: verified writes, deletions, creations, playback and browser loads complete between ticks when Live already shows the effect; failures are still decided on Live's tick.
