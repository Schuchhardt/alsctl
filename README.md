# alsctl

Inspect, validate and edit Ableton Live sets (`.als`) from the command line,
safely and without opening Live. Open Live only to listen.

> **alsctl is an independent open-source project. It is not affiliated with,
> endorsed by or sponsored by Ableton AG.** "Ableton" and "Live" are trademarks
> of Ableton AG, used here only to describe compatibility.

Status: **early.** Reading, validating, lossless round-tripping and offline
editing (tracks, mixer, routing, scenes, locators, devices, MIDI clips and notes,
automation, changesets, semantic diff) work today, plus an MCP server and a
bridge to a running Live. `alsctl live smoke` opens edited copies in Live and
checks that Live loads them; see [docs/roadmap.md](docs/roadmap.md).

## Why

Scripts that edit `.als` files with ad-hoc XML code tend to break sets in ways
Live only reports when it loads them, or by crashing:

- new ids created as `len(list)` collide after a deletion ("Non-unique list ids");
- cloned tracks or devices keep automation pointing at the original;
- a track taken out of a group still routes to `AudioOut/GroupTrack` (crash on load);
- the main track loses its Tempo/TimeSignature envelopes (crash on load);
- a half-written file, or Live saving over a file a script just rewrote.

alsctl treats the set like a database: a lossless document model, one place that
allocates ids, validation before every write, atomic writes with backups, and a
refusal to write while Live is running.

## Install

```sh
go install github.com/Schuchhardt/alsctl/cmd/alsctl@latest
```

Requires Go 1.25 or later. Or download a prebuilt binary for macOS, Linux or
Windows from [Releases](https://github.com/Schuchhardt/alsctl/releases) and check
it against `checksums.txt`. The macOS binaries are not signed or notarized: macOS
blocks a downloaded one until you run `xattr -d com.apple.quarantine alsctl`.
A Homebrew cask is planned.

## Use

```sh
alsctl inspect Song.als            # version, tempo, tracks, scenes, locators
alsctl inspect --json Song.als     # same, machine-readable
alsctl validate Song.als           # exit 1 on high/critical problems
alsctl validate --fail-on medium --check-files *.als
alsctl debug roundtrip Song.als    # parse + re-serialize, report byte identity
```

`validate` checks, among others:

| Code | Severity | What |
|---|---|---|
| `duplicate_pointee_id` | critical | an automation/modulation target id used twice |
| `next_pointee_id` | critical | `NextPointeeId` not above the largest target id |
| `non_unique_list_id` | critical | two siblings share an `Id` |
| `broken_pointee_ref` | critical | an automation envelope points at nothing |
| `duplicate_note_id` / `note_id_generator` | critical | MIDI note ids out of order |
| `ungrouped_track_routed_to_group` | critical | crashes Live on load |
| `track_group_missing`, `duplicate_track_id` | critical | |
| `clipslots_vs_scenes`, `sends_vs_returns` | high | slot / send counts out of step |
| `main_envelope_missing` | high | main track lacks Tempo or TimeSignature envelope |
| `envelope_targets_other_track`, `routing_to_missing_track` | high | |
| `duplicate_track_name`, `many_disabled_notes` | medium | |
| `samples_under_documents` | low | macOS permission trap |

### Editing sets offline

Every edit reads the set, applies the change in memory, runs the validator and
refuses the result if it adds a high or critical problem, serializes it, parses
it back and validates again, and only then writes atomically. It writes nothing
unless told where: `-o OUT.als`, `--in-place` (a timestamped backup goes to
`.alsctl/backups/`) or `--dry-run`. Writing while Live runs needs `--force`.

```sh
alsctl tempo Song.als 128 -o Edited.als
alsctl timesig Song.als 7/8 --unverified --dry-run   # only 4/4 is verified
alsctl locator add Song.als 64 "Drop" --in-place
alsctl locator move Song.als Drop 72 --in-place
alsctl scene add Song.als "Verse 2" --at 3 --in-place  # an empty slot on every track
alsctl scene rm Song.als 5 --delete-clips --in-place
alsctl track dup Song.als Bass --name "Bass 2" --in-place
alsctl track group Song.als "Bass 2" Drums --in-place
alsctl track ungroup Song.als Hat --in-place
alsctl track rm Song.als id:42 --in-place          # refused while anything refers to it
alsctl mixer Song.als Bass --volume -6 --pan -0.2 --send A-Reverb=-12 --mute --in-place
alsctl routing Song.als Vox --input track:Bass --in-place
alsctl mixer Song.als Bass                         # show volume, pan, mute, sends, routing
```

TRACK is an exact name, `id:N` or a 0-based index; an ambiguous name is an
error. New tracks, scenes and slots are cloned from the same set with pointee
ids renumbered, never written from scratch. Not offered yet: duplicating or
removing group and return tracks, solo (where Live stores it is unconfirmed),
routings other than main, group, sends-only, external inputs and another
track's output.

### Templates, devices, parameters, VST2 presets

alsctl never writes device XML. Tracks and devices come from templates: subtrees
taken from your own sets (or `.adv` presets) exactly as Live saved them, with
their provenance. They stay on your machine (`~/.config/alsctl/templates`, or
`$ALSCTL_TEMPLATES`) and are never shared.

```sh
alsctl templates import Song.als --track Bass --track "Lead"   # or --all
alsctl templates import "~/Music/Ableton/User Library/Presets/Audio Effects/EQ Eight/Bright.adv"
alsctl templates list
alsctl track add Other.als Bass --name "Bass 2" --in-place     # fitted to the set
alsctl device list Other.als Bass
alsctl device add Other.als Vox "Bass - Compressor2" --in-place
alsctl device params Other.als Vox Compressor2                 # names, values, ranges
alsctl device set Other.als Vox Compressor2 Threshold=0.5 On=false --in-place
alsctl device rm Other.als Bass Limiter --delete-automation --in-place
alsctl device preset Other.als Bass "Serum - Bass" "PD Strings.fxp" --in-place
```

- A track from a template is ungrouped, routed to the main bus, gets one send per
  return track and one clip slot per scene of the target set; inputs and
  side-chains that named tracks of the source set are cleared (with a warning).
- A device goes where its category belongs: MIDI effects, then the instrument
  (one per track), then audio effects. Pointee ids are fresh; UI selection
  indexes are reset. Plug-in devices need `--unverified`: Live crashed restoring a
  plug-in device assembled offline.
- Parameters are named by their element path inside the device
  (`Bands.0/ParameterA/Gain`), the same in every set; plug-in parameters by the
  name they were configured with in Live. Values are checked against each
  parameter's range. Choices without a range (modes) need `--schema` with a schema
  inferred from your sets, which knows the values Live used, or `--unverified`.
- `device preset` puts a VST2 `.fxp` program into the device's stored state. The
  `.fxp` must be for the same plug-in. Parameters configured in Live keep their
  values from the set, and Live applies them over the preset.
- Not yet: devices inside racks, `.adg` rack presets, moving devices, VST3 and AU
  state.

### MIDI clips, notes and automation

```sh
alsctl clip list Song.als [Bass]                     # selectors: slot:SCENE, arr:N, at:BEATS, name
alsctl clip show Song.als Bass arr:0                 # one clip and its notes, as JSON
alsctl clip add Song.als Bass --at 64 --notes riff.mid --name Riff --in-place
alsctl clip add Song.als Bass --scene Intro --notes riff.json --length 8 --in-place
alsctl clip notes Song.als Bass Riff more.json --add --in-place
alsctl clip export Song.als Bass Riff -o riff.mid    # one clip as a Standard MIDI File
alsctl clip export Song.als -o song.json             # every MIDI clip of the set
alsctl clip import Other.als song.json --in-place    # many clips, one transaction
alsctl clip rm Song.als Bass at:64 --in-place
alsctl automation list Song.als Bass
alsctl automation set Song.als Bass volume --points "0=-inf dB,16=0dB,32=-6dB" --in-place
alsctl automation set Song.als Bass Cutoff --device Synth --file cutoff.json --in-place
alsctl automation set Song.als main tempo --points "0=128,64=132" --in-place
alsctl automation rm Song.als Bass volume --in-place
```

- Notes use the field names of Live's API (`pitch`, `start_time`, `duration`,
  `velocity`, `mute`, `probability`, `velocity_deviation`, `release_velocity`),
  in beats from the clip's start, so a script that fed the live tools can write
  the same notes offline. Unknown fields are an error, not a silent default.
- A new clip's layout is copied from a MIDI clip of the same set; its notes,
  envelopes and per-clip state are cleared. Arrangement clips may not overlap
  (`--replace` deletes the clips a new one overlaps). Notes of one pitch never
  overlap in a set Live wrote: an overlapping note is cut where the next starts.
- `.mid` files: format 0 and 1, ticks per quarter note (not SMPTE); times are
  ticks ÷ resolution, so tempo maps do not move notes. Export writes format 0 at
  960 ticks per beat with the set's tempo; muted notes are left out.
- Automation replaces a parameter's arrangement envelope, creating it if needed
  (copied from an envelope of the set). Values are in the parameter's units and
  checked against its range; volume and sends also take dB. Points at one time
  make a step. The tempo envelope is never deleted (Live 12 crashed without it).
- Rewriting every MIDI clip of a 34-track set (140 clips, 11,650 notes) takes
  0.3 s end to end; the scripts alsctl replaces needed ~144 s (283 round trips
  through the live socket) for a song's MIDI.
- Not yet: clip envelopes, audio clips, warp and groove settings, MPE data
  (dropped with a warning when notes are replaced), automation inside racks'
  chains and of the time signature.

### Changesets and diff

Many edits in one reviewed transaction, from YAML or JSON
([reference](docs/changesets.md)):

```yaml
steps:
  - op: tempo
    bpm: 128
  - op: clip.add
    track: Bass
    start: 64
    notes_file: riff.mid
  - op: automation.set
    track: Bass
    param: volume
    points: [{time: 64, value: -inf dB}, {time: 80, value: 0dB}]
```

```sh
alsctl plan Song.als changes.yaml -o plan.json   # what would change; writes nothing
alsctl apply Song.als changes.yaml --plan plan.json --in-place
alsctl diff .alsctl/backups/Song.<time>.als Song.als   # what changed, by meaning
```

- Every step is validated before the next; if one fails, nothing is written.
- A saved plan pins the set, the changeset, every file it reads and the result:
  `apply --plan` refuses if any of them changed since you reviewed it.
- `diff` compares tempo, locators, scenes, tracks, mixer, routing, devices and
  their parameters, plug-in state, MIDI notes and automation; tracks and devices
  are matched by id, so it compares versions of one set.

### Schemas inferred from your own sets

Ableton publishes no schema for `.als`. `alsctl schema` infers one per Live
version (the `MinorVersion` of the root `<Ableton>` element) from sets you
point it at, and only from sets Live itself saved, judged by the gzip header.
For each element tag it records attributes and their kind, children with their
shape (scalar, automatable parameter, list, struct), kind, presence ratio,
count range and order. It never records string values, so a schema carries no
track names, clip names or paths.

```sh
alsctl schema infer -o schemas/ ~/als-copies   # one live-<version>.json per version
alsctl schema show schemas/live-12.0_12049.json Mixer
alsctl schema check --schema schemas/live-12.0_12049.json Edited.als
alsctl schema diff schemas/live-11.3_11300.json schemas/live-12.0_12049.json
```

`check` reports elements, children and values the schema has never seen. A
schema only knows its source sets, so findings are leads (at most medium), not
proof of corruption.

alsctl writes gzip headers the way Live does, so `infer` cannot tell its output
from Live's: point it at sets Live saved.

`pkg/model` holds typed Go wrappers (`Mixer.Volume()`, `MidiClip.SetName()`,
`MidiNoteEvent.Velocity()`...) generated from `testdata/fixtures/skeleton12.xml`,
a synthetic fixture with the structure of Live 12.0 elements and neutral
values, written by `internal/gen/skeleton` from a schema inferred locally. No
schema inferred from real sets is committed. Setters change
values of elements that exist and never create elements; Live's own ids
(`Id`, `LomId`) are read-only. An integer seen with a single value in the
corpus (note `Probability="1"`) is typed float64: one value is no evidence of
an integer type.

## Driving a running Live (MCP)

Some work needs Live open: auditioning, loading browser devices, firing clips.
For that alsctl ships **AlsctlBridge**, a Live Remote Script, and an MCP server.

```sh
alsctl bridge install              # copies AlsctlBridge into your User Library
claude mcp add alsctl -- alsctl mcp  # or any MCP client: command `alsctl mcp`
alsctl live ping                   # is Live answering?
alsctl live call get_session_info  # one raw command, JSON result
alsctl live call set_tempo '{"tempo": 124}'
alsctl live bench                  # latency of a read-only command
alsctl live status                 # Live pid and start time, bridge version, open set
alsctl live wait --version 2.1.0   # block until the bridge answers
alsctl live restart                # macOS: quit Live normally, start it, wait for the bridge
alsctl live smoke Edited.als ...   # open copies in Live, check its log and what it shows
```

`live smoke` writes a copy of each set into its own project folder (with the
`Ableton Project Info` found next to the set), opens it in Live and reads Live's
log: corrupt document, files it could not open, errors, a crash. It then compares
what Live shows through the bridge (tempo, time signature, tracks, session clips,
devices, arrangement clips) with what alsctl reads from the file. It refuses while
Live plays and never opens the given files themselves. Opening a set replaces the
one open in Live, so save that first.

`live restart` never force-quits: Live still asks before discarding unsaved
changes and the command waits for your answer. It refuses while a saved set is
open unless you pass `--allow-saved-set`.

Then in Live: *Settings > Link, Tempo & MIDI > Control Surface: AlsctlBridge.*

`alsctl mcp` exposes:

- **offline tools** (`als_inspect`, `als_validate`, `als_clips`, `als_automation`, `als_diff`, `als_plan`) that read `.als` files on
  disk and never touch Live;
- **live tools** (session, tracks, clips, notes, devices, browser, mixer,
  routing, arrangement, transport) that act on the set open in Live, over one
  persistent connection. Read-only tools are annotated as such.

The bridge is derived from the MIT-licensed
[ableton-mcp](https://github.com/ahujasid/ableton-mcp) Remote Script and speaks
the same protocol on `127.0.0.1:9877`, so select only one of the two in Live.
Changes from upstream (quiet log, light snapshots, no passive listeners, no
warp-marker errors on MIDI clips) are listed in
[bridge/AlsctlBridge/CHANGES.md](bridge/AlsctlBridge/CHANGES.md). Neither the
bridge nor `alsctl mcp` sends telemetry.

The bridge serves its socket on Live's main thread and polls between Live's
~100 ms display ticks with a `Live.Base.Timer`. Measured in Live 12.0 over one
connection, the median round trip went from 300 ms (upstream design) to about
10 ms.

Live tools act on whatever set is open: a failed connection after a command was
sent is reported as "outcome unknown" and never retried automatically.

## Guarantees

- **Lossless.** An unmodified set is written back byte for byte, including sets
  written by other tools and Live 8 sets with CRLF line endings. Edited nodes are
  laid out the way Live writes them.
- **Atomic.** Writes go to a temporary file in the same folder, are fsynced and
  renamed over the original. A timestamped copy of the previous file goes to
  `.alsctl/backups/` next to the set.
- **All or nothing.** An operation (an import of 140 clips included) is
  validated as a whole; one bad clip or point and nothing is written.
- **No surprises with Live.** Writing is refused while Live is running (unless
  `--force`), and refused if the file changed on disk since it was read.

## Limits

- Third-party plug-in state (VST2 `Buffer`, VST3 and AU state) is an opaque blob.
  alsctl can swap a whole preset and set parameters Live already exposes in the
  set; anything else needs Live.
- Rendering, bouncing and sample analysis (`.asd`, warping) need Live.
- The format is undocumented. Everything alsctl knows was inferred from real
  sets; see [docs/format.md](docs/format.md). Tested with Live 12.0 sets, and
  Live 8.1 sets for reading.

## Repository layout

```
cmd/alsctl/          CLI
internal/container/  gzip, atomic write, backups, Live-running check
internal/xmltree/    lossless DOM and Live-style writer
internal/ids/        id spaces, allocator, subtree cloning with reference remap
pkg/als/             public API: LiveSet, Track, ...
pkg/validate/        structural checks
pkg/schema/          schema inference, check, diff
pkg/model/           typed wrappers generated from the skeleton fixture (go generate ./pkg/model)
pkg/ops/             offline edits: tracks, mixer, routing, scenes, tempo, locators,
                     devices, parameters, VST2 presets
pkg/templates/       local template store (never shipped)
pkg/changeset/       YAML/JSON changesets, plans
pkg/diff/            semantic diff of two sets
internal/gen/        skeleton fixture and wrapper generators
internal/live/       client for the Remote Script socket
internal/mcpserver/  MCP server (offline and live tools)
bridge/              AlsctlBridge Remote Script (embedded in the binary), installer
testdata/fixtures/   small synthetic sets written for the tests
contrib/python/      reference auditor in Python (the checks alsctl started from)
docs/                format notes, roadmap
```

Tests run against synthetic fixtures only. To also check your own sets (they are
never committed), point `ALSCTL_CORPUS` at a folder of copies:

```sh
ALSCTL_CORPUS=~/als-copies go test ./... -run Corpus -bench Corpus
```

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
