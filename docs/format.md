# The .als format, as observed

Ableton does not publish a schema for Live sets. Everything here was inferred
from real sets saved by Live 8.1 and Live 12.0. Statements marked
**(hypothesis)** have not been confirmed.

## Container

- An `.als` (and `.adv`, `.adg`) file is a gzip stream of UTF-8 XML, no BOM.
- Live writes the gzip header with no file name, `MTIME=0`, `XFL=0` and `OS=3`.
  Python's `gzip.open` writes a file name, a timestamp and `OS=255`; Live accepts
  both.
- The XML starts with `<?xml version="1.0" encoding="UTF-8"?>` and ends with a
  line break. Live 8 sets saved on Windows use CRLF.

## Root and version

```xml
<Ableton MajorVersion="5" MinorVersion="12.0_12049" SchemaChangeCount="7"
         Creator="Ableton Live 12.0" Revision="…">
  <LiveSet> … </LiveSet>
</Ableton>
```

Live 8.1: `MajorVersion="4" MinorVersion="8.1_226"`, `MasterTrack` instead of
`MainTrack`, no `NextPointeeId`, automation stored inline in each parameter.

## XML subset

- One element per line, one tab of indentation per level.
- Empty elements are written `<Name Attr="…" />` (space before the slash); a
  few are written `<Name></Name>`.
- Attribute values use `&quot;`, `&amp;`, `&lt;`, `&gt;` and `&#x0A;` for line
  breaks. Files written by Python's ElementTree use `&#10;`.
- Text appears only in leaf elements holding hex blobs (`Buffer` for VST2 state,
  `Data` in Live 8). No comments, CDATA, processing instructions or DOCTYPE.

## Identifiers

There are two id spaces:

1. **Pointee space (global).** The `Id` attribute of elements whose name ends in
   `Target` (`AutomationTarget`, `ModulationTarget`, `VolumeModulationTarget`, …),
   of `Pointee`, and of `ControllerTargets.N`. Unique in the whole document.
   `LiveSet/NextPointeeId` holds the next free value and must be greater than all
   of them.
2. **List-local space.** Every other `Id` attribute (tracks, clip slots, clips,
   automation envelopes, events, scenes, locators, devices, …) only needs to be
   unique among its siblings. Live rejects duplicates with "Non-unique list ids".
   Ids are not necessarily contiguous: never allocate one as `len(list)`.

MIDI notes: `MidiNoteEvent@NoteId` is unique within a `MidiClip`, and
`MidiClip/Notes/NoteIdGenerator/NextId` must be greater than every `NoteId`.

## References

| From | To |
|---|---|
| `AutomationEnvelope/EnvelopeTarget/PointeeId@Value` | a pointee `Id` on the same track |
| `TrackGroupId@Value` | `GroupTrack@Id`, or `-1` |
| `DeviceChain/AudioOutputRouting/Target@Value` | `AudioOut/Main`, `AudioOut/GroupTrack` (only inside a group), `AudioOut/Track.N/…` (track `Id` N) |
| `Mixer/Sends/TrackSendHolder` | one per `ReturnTrack`, in order |
| `ClipSlotList/ClipSlot` (audio, MIDI) and `Slots/GroupTrackSlot` (group) | one per `Scene` |

## Track layout (Live 12)

```
Tracks/{AudioTrack,MidiTrack,GroupTrack,ReturnTrack}@Id
  Name/EffectiveName, Name/UserName
  TrackGroupId
  AutomationEnvelopes/Envelopes/AutomationEnvelope@Id
    EnvelopeTarget/PointeeId
    Automation/Events/{FloatEvent,EnumEvent,BoolEvent}@Id@Time@Value
  DeviceChain/
    AudioOutputRouting/Target
    Mixer/{Volume,Pan,Sends/TrackSendHolder/Send}/{Manual,AutomationTarget}
    MainSequencer/ClipSlotList/ClipSlot
    MainSequencer/ClipTimeable/ArrangerAutomation/Events/MidiClip   (MIDI)
    MainSequencer/Sample/ArrangerAutomation/Events/AudioClip        (audio)
    DeviceChain/Devices/…
MainTrack/DeviceChain/Mixer/{Tempo,TimeSignature}/{Manual,AutomationTarget}
Scenes/Scene@Id
Locators/Locators/Locator@Id {Time, Name}
```

The first event of every envelope sits at `Time="-63072000"` and holds the
default value. The main track always has envelopes for Tempo and TimeSignature;
sets without them crashed Live 12 on load.

`TimeSignature/Manual` encodes the signature as one integer. Only `201` (4/4) has
been observed in saved sets; `99·log2(denominator) + numerator − 1` fits it, and a
set written with `200` opened in Live 12.0 as 3/4 **[verified in Live]**. Other
signatures are untested.

## Mixer, routing, scenes, locators (Live 12)

- Volume and send faders store linear gain: `Manual` = 10^(dB/20), so 1 is
  0 dB. Each parameter carries its limits in `MidiControllerRange/Min|Max`
  (volume 0.0003162277571..1.99526238 = -70..+6 dB, sends up to 1 = 0 dB).
  Pan is -1..1. Mute is `Mixer/Speaker/Manual` = false (the track activator).
- Solo: every track's `Mixer/SoloSink` was `false` in every set seen, so
  where Live stores a soloed track is unconfirmed **(hypothesis: SoloSink)**.
- When a parameter has an automation envelope, its default event (the one at
  `-63072000`) holds the value Live shows; alsctl sets it with `Manual`.
- Routing elements hold `Target`, `UpperDisplayString`, `LowerDisplayString`.
  Seen in sets Live wrote: `AudioOut/Main` ("Master" in sets begun before
  Live 12, "Main" after), `AudioOut/GroupTrack` ("Group"), `AudioOut/None`
  ("Sends Only"); inputs `AudioIn/External/S0` ("Ext. In", "1/2"),
  `AudioIn/External/M0` ("1"), `AudioIn/None` ("No Input"),
  `AudioIn/Track.N/TrackOut` (track name, "Post Mixer").
- Scene `Id`s and each track's slot `Id`s were 0..n-1 in order in every set
  seen; alsctl renumbers them that way after inserting or removing a scene.
- A locator has `LomId` (0), `Time` (beats), `Name`, `Annotation`,
  `IsSongStart`; Live keeps them sorted by time.
- Track names: `Name/UserName` is what the user typed (empty for a default
  name), `Name/EffectiveName` what Live shows. Colors are indexes 0..69. A default
  name carries the track's number ("16-SoundBites"); Live renumbers it on load
  when tracks moved **[verified in Live]**, so such a name is not a stable selector.
- Scene slots: every audio and MIDI track holds one slot per scene twice, in
  `MainSequencer/ClipSlotList` and in `FreezeSequencer/ClipSlotList` (same shape,
  never holding a clip in the corpus); group tracks in `Slots`. Group and return
  tracks keep an empty freeze list. Seen in all 2,465 audio and MIDI tracks of the
  corpus.

## MIDI clips, notes and automation (Live 12)

Observed in 22,230 MIDI clips and 1,175 automation envelopes of 81 Live 12.0 sets:

- Every `MidiClip` has the same 41 children, in the same order.
- Session clips sit in `ClipSlot/ClipSlot/Value/MidiClip` with `Id="0"` and
  `Time="0"`. Arrangement clips sit in
  `MainSequencer/ClipTimeable/ArrangerAutomation/Events`, sorted by time, never
  overlapping; their `Time` always equals `CurrentStart`, and `CurrentEnd` is
  where the clip ends on the arrangement. Their `Id`s are unique but not always
  0..n-1.
- `Loop/LoopStart`, `LoopEnd` and `LoopOn`: with the loop on, `OutMarker` equals
  `LoopEnd`, and an arrangement clip may be longer than its loop (it repeats).
  With the loop off, `LoopStart`/`LoopEnd` match the clip's played region in
  most clips (215 of 233) and `HiddenLoop*` keep the inactive brace
  **(hypothesis: start and end markers)**.
- Notes: `Notes/KeyTracks/KeyTrack@Id` with `Notes/MidiNoteEvent` and `MidiKey`;
  one `KeyTrack` per key (usually in ascending key order, not always), events in
  time order, never overlapping on one key. `MidiNoteEvent` attributes, in this
  order: `Time Duration Velocity VelocityDeviation OffVelocity Probability
  IsEnabled NoteId`; times are beats from the clip's content start. A muted note
  is `IsEnabled="false"`. Velocities may be fractional.
- `NoteId`s are unique within a clip and `NoteIdGenerator/NextId` is greater
  than all of them. `PerNoteEventStore/EventLists` (MPE) and
  `NoteProbabilityGroups` were always empty, so how they refer to notes is
  unconfirmed **(hypothesis: by NoteId)**.
- Envelopes: `AutomationEnvelope@Id` with `EnvelopeTarget/PointeeId` and
  `Automation/{Events, AutomationTransformViewState}`. The event element follows
  the parameter: `FloatEvent` for ranged parameters, `BoolEvent` for switches,
  `EnumEvent` for integers without a range. Events are in time order with ids
  0..n-1; several events may share a time (steps). Some `FloatEvent`s carry
  `CurveControl1X/1Y/2X/2Y` (curved segments). The default event's value is not
  always the parameter's `Manual`.
- The tempo's `MidiControllerRange` is 60..200 in every set: the range of a MIDI
  mapping, not of the tempo (20..999).
- Clip envelopes (`MidiClip/Envelopes/Envelopes/ClipEnvelope`) add `LoopSlot`
  and `ScrollerTimePreserver`; alsctl does not write them yet.

## Known crash causes

From failures seen in practice:

- duplicate list ids (Live refuses the set);
- a slot list whose length is not the number of scenes, e.g. a freeze list one
  short after adding a scene (Live refuses the set: "Slot count mismatch",
  **[verified in Live]**);
- an ungrouped track routed to `AudioOut/GroupTrack` (crash);
- the main track missing its Tempo/TimeSignature envelopes (crash);
- a VST2 `PluginDevice` copied to another track with an empty `ParameterList`
  while `LastSelectedTimeableIndex` still pointed into it (crash on restore,
  **hypothesis** on the exact cause).

## Devices (Live 12)

- A track's own chain is `DeviceChain/DeviceChain/Devices`; each device is an
  element named after the device (`Eq8`, `Compressor2`, `OriginalSimpler`,
  `PluginDevice`...) with a list `Id`. Racks hold further chains under `Branches`.
- Order on MIDI tracks: MIDI effects (tags starting with `Midi`), the instrument,
  audio effects. In every MIDI track of the corpus the first device that is not a
  MIDI effect was the instrument (8 tags, 2,000+ tracks).
- A parameter is any element with `Manual` and `AutomationTarget`. Its limits are
  `MidiControllerRange/Min|Max` when present. Booleans are written `true`/`false`;
  integer parameters without a range are choices (modes).
- `LastSelectedTimeableIndex` and `LastSelectedClipEnvelopeIndex` are UI state. A
  copied plug-in device with an emptied `ParameterList` and these indexes kept
  crashed Live; alsctl resets them to 0 and never empties `ParameterList`.
- Side-chains: `SideChain/RoutedInput/Routable/Target`, `AudioIn/None` ("No Output")
  when unused, `AudioIn/Track.N/...` when fed by a track.
- `FileRef/RelativePathType`: 3 project-relative (`Samples/...`), 5 Live pack
  (`Core Library`), 6 User Library, 7 built-in devices, 1 a relative path whose
  base is unclear (seen for preset files; hypothesis),
  0 and 2 empty. `Path` is absolute.

## Plug-ins

VST2 devices keep their whole state in `PluginDesc/VstPluginInfo/Preset/VstPreset/Buffer`
as upper-case hex, 80 characters per line, each line indented one tab deeper than
`<Buffer>` and the closing tag on its own line at `<Buffer>`'s depth (alsctl
reproduces all 367 buffers of the corpus byte for byte). `VstPreset/Type` was
`FBCh` (1178747752) for every Serum. An `.fxp` program (`CcnK`, then `FPCh`) holds the
plug-in id at bytes 16–20 (equal to `VstPluginInfo/UniqueId`), the program name at
28–56, the chunk length (big-endian) at 56–60 and the chunk from byte 60; written
into the Buffer, Serum loads it **[verified in Live]**. `ParameterList/PluginFloatParameter`
lists 128 slots; those with `ParameterId` other than -1 are the parameters
configured in Live, and Live applies their `Manual` values over the preset.
`VstPluginInfo/Category` is the VST category: 2 for synths (hypothesis: 1 for
effects; no effect plug-in in the corpus).
