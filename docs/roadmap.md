# Roadmap

Each milestone ships with unit tests on synthetic fixtures, a benchmark, and a
check against a local corpus of real sets (`ALSCTL_CORPUS`, never committed).

| # | Milestone | Status |
|---|---|---|
| 1 | Container (gzip, atomic write, backups, Live-running lock), lossless XML tree, id spaces and allocator, `validate`, `inspect` | **done** |
| 2 | Live bridge and MCP server: a Remote Script (Python, runs inside Live; forked from the MIT-licensed ableton-mcp with its notice kept) and `alsctl mcp`, a Go MCP server exposing both offline and live tools over one persistent connection | **done** |
| 3 | Inferred schema per Live version (`alsctl schema infer`) and generated typed wrappers | **done** |
| 4 | Tracks, mixer, routing, scenes, tempo, time signature, locators | **done** |
| 5 | Templates imported from your own sets (`alsctl templates import`), devices, parameters by name, VST2 presets | **done** |
| 6 | MIDI clips and notes (JSON and `.mid`), automation | **done** |
| 7 | `plan` / `apply` changesets from YAML or JSON, semantic `diff` | **done** |
| 8 | Smoke test that opens edited copies in Live and reads its log; release tooling (goreleaser, Homebrew) | **done** (first release pending) |

## Baseline to beat

Measured on the author's machine with the Python scripts alsctl replaces:

| Operation | Python | alsctl (milestone 1) |
|---|---|---|
| Open, parse, serialize and compress a 16 MB set | ~1.1 s | 0.18 s |
| Parse only | 0.29 s | 0.06 s |
| Write all MIDI of a song through the live socket (283 round trips) | ~144 s | 0.3 s: 140 clips, 11,650 notes, one transaction with validation and backup (milestone 6) |
