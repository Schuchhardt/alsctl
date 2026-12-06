# Changesets

A changeset is a list of edits to one Live set, in YAML or JSON. `alsctl plan`
shows what it would do; `alsctl apply` does it as one transaction.

```yaml
version: 1                  # optional; 1 is the only version
templates: ./templates      # optional: template folder (default: alsctl's)
schema: ./live-12.0.json    # optional: schema inferred from your sets, for mode parameters
steps:
  - op: tempo
    bpm: 128
  - op: mixer
    track: Bass
    volume_db: -6
  - op: clip.add
    track: Bass
    start: 64
    notes_file: riff.mid
```

```sh
alsctl plan Song.als changes.yaml -o plan.json   # nothing is written to the set
alsctl apply Song.als changes.yaml --plan plan.json --in-place
alsctl diff .alsctl/backups/Song.<time>.als Song.als
```

## Rules

- Steps run in order, and each is validated before the next. A later step sees
  what earlier ones did (rename a track, then refer to it by its new name).
- If any step fails, nothing is written; the error names the step.
- Unknown ops and unknown fields are errors, not ignored.
- Relative paths are relative to the changeset's folder. `~/` is your home.
- `plan -o` records the SHA-256 of the set, the changeset, every file the steps
  read (notes, points, presets, templates, schema) and of the result.
  `apply --plan` refuses if any of them changed, so what is written is what was
  reviewed.
- Selectors are the CLI's: a track is a name, `id:N` or a 0-based index (`main`
  for the main track where it applies); a clip is `slot:SCENE`, `arr:N`,
  `at:BEATS` or its name; a device is a name, `id:N` or its position.

## Ops

| op | fields |
|---|---|
| `tempo` | `bpm` |
| `timesig` | `numerator`, `denominator`, `unverified` (only 4/4 has been seen in sets Live wrote) |
| `locator.add` | `time` (beats), `name` |
| `locator.rename` | `locator`, `name` |
| `locator.move` | `locator`, `time` |
| `locator.rm` | `locator` |
| `scene.add` | `name`, `at` (default: last) |
| `scene.set` | `scene`, `name`, `tempo`, `tempo_off` |
| `scene.rm` | `scene`, `force` (needed when its row holds clips, which are deleted) |
| `track.add` | `template`, `name`, `at` |
| `track.rename` | `track`, `name` |
| `track.color` | `track`, `color` (Live's color index) |
| `track.dup` | `track`, `name` |
| `track.group` | `track`, `group` |
| `track.ungroup` | `track` |
| `track.rm` | `track` |
| `mixer` | `track`, `volume_db`, `pan` (-1..1), `mute`, `sends_db` (map of return track to dB) |
| `routing` | `track`, `output`, `input` |
| `device.add` | `track`, `template`, `at`, `category`, `unverified` (plug-ins) |
| `device.set` | `track`, `device`, `params` (map of name to value), `unverified` |
| `device.preset` | `track`, `device`, `file` (VST2 `.fxp`) |
| `device.rm` | `track`, `device`, `delete_automation` |
| `clip.add` | `track`, `start` (arrangement, beats) or `scene` (session slot), `length`, `name`, `color`, `loop` (`{start, end, on}`), `notes` or `notes_file` (`.mid` or JSON), `midi_track`, `channel`, `replace` |
| `clip.notes` | `track`, `clip`, `notes` or `notes_file`, `midi_track`, `channel`, `add` (merge instead of replace) |
| `clip.import` | `clips` (as `alsctl clip export` writes them) or `file`, `replace` |
| `clip.rm` | `track`, `clip` |
| `automation.set` | `track`, `param` (`volume`, `pan`, `mute`, `send:RETURN`, `tempo`, or a device parameter with `device`), `points` (`[{time, value}]`) or `file`, `unverified` |
| `automation.rm` | `track`, `param`, `device` |

Notes use Live's API field names: `pitch`, `start_time`, `duration`,
`velocity`, `mute`, `probability`, `velocity_deviation`, `release_velocity`.
A clip from a `.mid` without `length` is as long as the file, rounded up to a
4-beat bar.

## Diff

`alsctl diff OLD.als NEW.als` compares tempo, time signature, locators, scenes,
tracks (name, color, group, routing, volume, pan, mute, sends), devices (order,
on/off, every parameter alsctl can name, a hash of plug-in state), MIDI clips
(name, length, loop, color, notes added and removed) and arrangement automation
(points added and removed). Tracks, devices and locators are matched by id, so
it is meant for versions of one set: a set and its backup, or before and after
`apply`. `--exit-code` exits 1 when the sets differ.

Not compared yet: audio clips, clip envelopes, devices inside racks, warp and
groove settings, view state.
