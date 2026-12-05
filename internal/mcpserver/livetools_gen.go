// Code generated from the ableton-mcp 1.5.0 tool definitions (MIT, Copyright (c) 2025 Siddharth Ahuja)
// by a one-off script; edit by hand from now on. Descriptions are upstream text with telemetry
// parameters removed.

package mcpserver

var liveTools = []liveTool{
	{
		Name: "get_locators", Command: "get_locators",
		Description: "List timeline locators with stable identities.",
	},
	{
		Name: "get_target_identity", Command: "get_target_identity",
		Description: "Read opaque target IDs before guarded edits; re-read after a stale-target error.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: false, Default: 0, Description: ""},
			{Name: "track_type", Type: "string", Required: false, Default: "track", Description: ""},
			{Name: "clip_index", Type: "integer", Required: false, Description: ""},
		},
	},
	{
		Name: "get_session_info", Command: "get_session_info",
		Description: "Get detailed information about the current Ableton session",
	},
	{
		Name: "get_track_info", Command: "get_track_info",
		Description: "Get detailed information about a specific track in Ableton.\n\nEach clip slot's clip includes midi_clip_type (Live 13+): 0 = normal MIDI\nclip (piano roll), 1 = Step Sequencer clip, null = not a MIDI clip or a\nLive version without the attribute. Check it before writing notes:\nadd_notes_to_clip and clear_notes_from_clip refuse any clip whose\nmidi_clip_type is not 0/null. If the type exists but cannot be read,\nmidi_clip_type is null and midi_clip_type_error explains why; writes to\nsuch a clip are refused too.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track to get information about"},
		},
	},
	{
		Name: "get_clip_notes", Command: "get_clip_notes",
		Description: "Read all MIDI notes from a Session-view clip.\n\nReturns pitch, start_time, duration, velocity, mute, plus probability,\nvelocity_deviation, release_velocity and note_id when Live provides them.\nThe note dicts can be passed straight back to add_notes_to_clip.\n\nAlso returns midi_clip_type (Live 13+; null on older Live) and\nnotes_may_not_match_ui. When notes_may_not_match_ui is true (e.g. a Live 13\nStep Sequencer clip) the returned notes are NOT what the user sees or hears:\nthe API cannot read the clip's steps, and any notes listed were stored\ninvisibly. Do not reason about the clip's musical content from them.\nIt is also true, with midi_clip_type_error set, when the clip type could\nnot be determined.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "Track that owns the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "Session clip slot index"},
		},
	},
	{
		Name: "get_device_parameters", Command: "get_device_parameters",
		Description: "Read all parameters for a device on a track (name, value, min, max).",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "Track that owns the device"},
			{Name: "device_index", Type: "integer", Required: true, Description: "Index into the track's device chain"},
		},
	},
	{
		Name: "set_device_parameter", Command: "set_device_parameter",
		Description: "Set a device parameter to a specific value.\n\nUse get_device_parameters first to discover parameter indices and ranges.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "Track that owns the device"},
			{Name: "device_index", Type: "integer", Required: true, Description: "Index into the track's device chain"},
			{Name: "parameter_index", Type: "integer", Required: true, Description: "Index into device.parameters"},
			{Name: "value", Type: "number", Required: true, Description: "New parameter value (Live parameter units)"},
		},
	},
	{
		Name: "get_session_snapshot", Command: "get_session_snapshot",
		Description: "Capture a full project state snapshot for trajectory recording.\n\nIncludes session metadata, every track (mixer, devices, session clips,\narrangement clips), optional MIDI notes, and optional device parameters.\nUsed to version musical state S_t → S_{t+1}.",
		Params: []param{
			{Name: "include_notes", Type: "boolean", Required: false, Default: false, Description: "Include MIDI note arrays in clips (default false; expensive)"},
			{Name: "include_params", Type: "boolean", Required: false, Default: false, Description: "Include device parameter values (default false; expensive)"},
		},
	},
	{
		Name: "create_midi_track", Command: "create_midi_track",
		Description: "Create a new MIDI track in the Ableton session.",
		Params: []param{
			{Name: "index", Type: "integer", Required: false, Default: -1, Description: "The index to insert the track at (-1 = end of list)"},
		},
	},
	{
		Name: "create_audio_track", Command: "create_audio_track",
		Description: "Create a new audio track in the Ableton session.\n\nUse this for recorded or imported audio (samples, stems, vocals). For MIDI\ninstruments use create_midi_track instead.",
		Params: []param{
			{Name: "index", Type: "integer", Required: false, Default: -1, Description: "The index to insert the track at (-1 = end of list)"},
		},
	},
	{
		Name: "set_track_name", Command: "set_track_name",
		Description: "Set the name of a track.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track to rename"},
			{Name: "name", Type: "string", Required: true, Description: "The new name for the track"},
		},
	},
	{
		Name: "create_clip", Command: "create_clip",
		Description: "Create a new MIDI clip in the specified track and clip slot.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track to create the clip in"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot to create the clip in"},
			{Name: "length", Type: "number", Required: false, Default: 4.0, Description: "The length of the clip in beats (default: 4.0)"},
		},
	},
	{
		Name: "create_audio_clip", Command: "create_audio_clip",
		Description: "Create a new audio clip in an audio track's clip slot by importing a file.\n\nRequires Ableton Live 12.0.5 or newer — the underlying\nClipSlot.create_audio_clip Live API was introduced in 12.0.5 and is not\navailable in earlier 12.0.x releases.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the audio track to create the clip in"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot to create the clip in"},
			{Name: "path", Type: "string", Required: true, Description: "Absolute path to a supported audio file (e.g. a .wav). The target track must be an audio track and the clip slot must be empty."},
		},
	},
	{
		Name: "add_notes_to_clip", Command: "add_notes_to_clip",
		Description: "Add MIDI notes to a Session clip. Writes are additive; use\nclear_notes_from_clip first to replace the clip's contents.\n\nNote fields (only pitch is required; defaults in brackets):\n- pitch: integer 0..127\n- start_time: beats from clip start [0.0]\n- duration: beats, > 0 [0.25]\n- velocity: 0..127 [100]\n- mute: boolean [false]\n- probability: 0.0..1.0 [1.0]\n- velocity_deviation: -127..127 [0.0]\n- release_velocity: 0..127 [64]\nOther keys (e.g. note_id from get_clip_notes) are ignored. Out-of-range\nvalues fail the whole call; nothing is clamped and nothing is written.\n\nFails with an error (and leaves the clip unchanged) when the clip is a\nLive 13 Step Sequencer clip (midi_clip_type != 0), or when its type cannot\nbe determined: Live accepts such notes but never shows or plays them. The user must convert the clip to MIDI\nfirst. get_track_info shows each clip's midi_clip_type.\n\nThe result reports api_used: \"add_new_notes\" (all fields stored) or\n\"set_notes\" (old Live; probability/velocity_deviation/release_velocity\nare dropped and listed as ignored).",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot containing the clip"},
			{Name: "notes", Type: "array", Required: true, Description: "List of note dictionaries as described above"},
		},
	},
	{
		Name: "clear_notes_from_clip", Command: "clear_notes_from_clip",
		Description: "Remove all MIDI notes from a Session clip.\n\nWrites are additive (add_notes_to_clip only appends), so to truly *modify*\na clip you clear it first, then add the new notes. Use this with\nget_clip_notes and add_notes_to_clip for a real read -> modify -> write\nloop: read the notes, edit the list, clear_notes_from_clip, then\nadd_notes_to_clip the edited notes.\n\nFails with an error (and leaves the clip unchanged) for a Live 13 Step\nSequencer clip (midi_clip_type != 0) or a clip whose type cannot be read.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot containing the clip"},
		},
	},
	{
		Name: "set_clip_name", Command: "set_clip_name",
		Description: "Set the name of a clip.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot containing the clip"},
			{Name: "name", Type: "string", Required: true, Description: "The new name for the clip"},
		},
	},
	{
		Name: "set_arrangement_clip_name", Command: "set_arrangement_clip_name",
		Description: "Set the name of a clip placed in the Arrangement timeline.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip within track.arrangement_clips, in the same order returned by get_arrangement_clips (i.e. ordered by start_time)"},
			{Name: "name", Type: "string", Required: true, Description: "The new name for the clip"},
		},
	},
	{
		Name: "set_tempo", Command: "set_tempo",
		Description: "Set the tempo of the Ableton session.",
		Params: []param{
			{Name: "tempo", Type: "number", Required: true, Description: "The new tempo in BPM"},
		},
	},
	{
		Name: "load_instrument_or_effect", Command: "load_browser_item",
		Description: "Load an instrument or effect onto a track using its URI.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track to load the instrument on"},
			{Name: "uri", Type: "string", Required: true, Description: "The URI of the instrument or effect to load (e.g., 'query:Synths#Instrument%20Rack:Bass:FileId_5116')"},
		},
		Rename: map[string]string{"uri": "item_uri"},
	},
	{
		Name: "fire_clip", Command: "fire_clip",
		Description: "Start playing a clip.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot containing the clip"},
		},
	},
	{
		Name: "stop_clip", Command: "stop_clip",
		Description: "Stop playing a clip.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot containing the clip"},
		},
	},
	{
		Name: "delete_clip", Command: "delete_clip",
		Description: "Delete the clip in the given clip slot, freeing it for reuse.\n\nUse this before create_clip when you want to overwrite an existing clip\n(create_clip itself refuses to write into an occupied slot).",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track containing the clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "The index of the clip slot to clear"},
		},
	},
	{
		Name: "start_playback", Command: "start_playback",
		Description: "Start playing the Ableton session.",
	},
	{
		Name: "stop_playback", Command: "stop_playback",
		Description: "Stop playing the Ableton session.",
	},
	{
		Name: "get_browser_tree", Command: "get_browser_tree",
		Description: "Get a hierarchical tree of browser categories from Ableton.",
		Params: []param{
			{Name: "category_type", Type: "string", Required: false, Default: "all", Description: "Type of categories to get ('all', 'instruments', 'sounds', 'drums', 'audio_effects', 'midi_effects')"},
		},
	},
	{
		Name: "get_browser_items_at_path", Command: "get_browser_items_at_path",
		Description: "Get browser items at a specific path in Ableton's browser.",
		Params: []param{
			{Name: "path", Type: "string", Required: true, Description: "Path in the format \"category/folder/subfolder\" where category is one of the available browser categories in Ableton"},
		},
	},
	{
		Name: "switch_to_arrangement_view", Command: "switch_to_arrangement_view",
		Description: "Switch Ableton's main window to the Arrangement view.",
	},
	{
		Name: "set_arrangement_time", Command: "set_current_song_time",
		Description: "Move the arrangement playhead to a specific position.",
		Params: []param{
			{Name: "time", Type: "number", Required: true, Description: "Position in beats from the start of the arrangement (e.g. 8.0 = bar 3 in 4/4)"},
		},
	},
	{
		Name: "get_arrangement_clips", Command: "get_arrangement_clips",
		Description: "List all clips placed in the Arrangement timeline for a track.\n\nReturns each clip's name, start_time, end_time, length, and type.",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "The index of the track to inspect"},
		},
	},
	{
		Name: "duplicate_to_arrangement", Command: "duplicate_session_clip_to_arrangement",
		Description: "Copy a Session-view clip into the Arrangement timeline.\n\nUses Live's track.duplicate_clip_to_arrangement() API (Live 11 / 12).\nThe clip is placed at destination_time beats from the start of the\narrangement on the same track it lives in.\n\nTypical workflow:\n  1. create_clip / add_notes_to_clip to build a Session clip\n  2. Call duplicate_to_arrangement once per bar/section you need\n  3. Call switch_to_arrangement_view to confirm the result in Live",
		Params: []param{
			{Name: "track_index", Type: "integer", Required: true, Description: "Index of the track that owns the Session clip"},
			{Name: "clip_index", Type: "integer", Required: true, Description: "Index of the clip slot in that track (Session view)"},
			{Name: "destination_time", Type: "number", Required: true, Description: "Beat position in the arrangement to place the clip (e.g. 0.0 = start, 8.0 = bar 3 in 4/4)"},
		},
	},
	{
		Name: "create_locator", Command: "create_locator",
		Description: "Create a named locator (cue point) in the Arrangement at a beat position.\n\nIf a locator already exists at that beat (within ~1e-3 tolerance) it is\nrenamed instead of toggled off. Time is in beats from the start of the\narrangement (e.g. 0.0 = start, 16.0 = bar 5 in 4/4).",
		Params: []param{
			{Name: "name", Type: "string", Required: true, Description: "The locator label (e.g. \"Chorus\", \"Verse 1\", \"Drop\")"},
			{Name: "time", Type: "number", Required: true, Description: "Beat position where the locator should sit"},
		},
	},
	{
		Name: "get_transport", Command: "get_transport", Mutating: boolPtr(false),
		Description: "Read transport and runtime-supported song settings. Unsupported properties return null with explanation. No version assumption.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "set_song_settings", Command: "set_song_settings", Mutating: boolPtr(true),
		Description: "Validated song settings: tempo (20..999), signature_numerator (1..99), signature_denominator (1,2,4,8,16), metronome/overdub/arrangement_overdub/scale_mode booleans, groove_amount (0..1.31), swing_amount (0..1), root_note (0..11). Every property is preflighted. Loop/warp and recording writes are excluded.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "jump_to_cue", Command: "jump_to_cue", Mutating: boolPtr(true),
		Description: "Seek to an identified locator while stopped. params: cue_index,cue_id from get_locators. Refuses stale identities; verifies playhead after a tick.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "stop_all_clips", Command: "stop_all_clips", Mutating: boolPtr(true),
		Description: "Request stopping all clips. Returns stop_requested, without claiming quantized stops have completed.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_tracks_overview", Command: "get_tracks_overview", Mutating: boolPtr(false),
		Description: "Compact bounded track summary preserving group-track arm safety. params: limit (1..128). Counts indicate truncation.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "check_arrangement_sync", Command: "check_arrangement_sync", Mutating: boolPtr(false),
		Description: "Read-only bounded beat-grid/gap/overlap check across Arrangement clips. params: bar_beats (finite >0, max128). Yields between tracks; in_sync is null if inspection is incomplete. Never moves notes or clips.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "search_browser", Command: "search_browser", Mutating: boolPtr(false),
		Description: "Bounded yielding browser search. params: query, optional category, max_results (1..100), max_nodes (1..1500), max_depth (0..12), max_ms (10..5000). Returns truncation reason and unavailable categories; does not load or batch mutations.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_notes", Command: "get_notes", Mutating: boolPtr(false),
		Description: "Read bounded notes and stable note IDs from an explicitly addressed MIDI clip. params: track_index, location (session|arrangement), clip_index. Returns clip target_id for guarded edits. Requires extended host API.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "modify_notes", Command: "modify_notes", Mutating: boolPtr(true),
		Description: "Modify notes in place by note_id, preserving extended metadata. params: track_index,target_id (track),location (session|arrangement),clip_index,clip_id and notes [{note_id, changed fields}]. All edits preflight before apply; stale IDs and unsupported hosts fail closed. Never replaces clips or envelopes.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_device_chain", Command: "get_device_chain", Mutating: boolPtr(false),
		Description: "Read bounded nested devices/parameters/rack chains and identities. params: track_index, track_type. Paths alternate device/chain indices; use returned IDs for writes.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "set_device_parameter_value", Command: "set_device_parameter_value", Mutating: boolPtr(true),
		Description: "Guarded parameter write. params: track_index,track_type,target_id,device_path (list),device_id,parameter_index,parameter_id, and exactly one value or display_value (e.g. 1 kHz, 250 ms). Discovery/conversion never changes parameters; ambiguous display mappings fail.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_rack", Command: "get_rack", Mutating: boolPtr(false),
		Description: "Read a rack and bounded nested chains/parameters. params: track_index,track_type,device_path.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "set_rack_chain", Command: "set_rack_chain", Mutating: boolPtr(true),
		Description: "Guarded rack chain controls. params: track_index,track_type,target_id,device_path,device_id,chain_index,chain_id and mute/solo booleans or volume/panning values.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_simpler", Command: "get_simpler", Mutating: boolPtr(false),
		Description: "Read supported Simpler controls. params: track_index,track_type,device_path. Other device classes are rejected.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "edit_simpler", Command: "edit_simpler", Mutating: boolPtr(true),
		Description: "Guarded Simpler control edit. params: track_index,track_type,target_id,device_path,device_id and voices (1..32), retrigger (boolean), playback_mode (0..2). Sample replacement/warp editing is deferred.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_structure", Command: "get_structure", Mutating: boolPtr(false),
		Description: "Read bounded tracks/scenes with stable target IDs. params: limit (1..128). Read slot/clip identities using get_target_identity.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "edit_structure", Command: "edit_structure", Mutating: boolPtr(true),
		Description: "Guarded structural edit. params.action: create_track/create_scene/duplicate_track/duplicate_scene/duplicate_clip/delete_track/delete_scene/delete_clip/rename_track/rename_scene/rename_clip. Track edits need track_index,target_id; scene edits scene_index,scene_id; clip edits also clip_index,clip_id. duplicate_clip also requires destination_index,destination_slot_id for an empty slot. Creation appends only; create_track accepts kind midi|audio, optional name and MIDI clip_length. Deletion is disabled by default. No arbitrary LOM properties.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_track_routing", Command: "get_track_routing", Mutating: boolPtr(false),
		Description: "Read current/available audio or MIDI routing names. params: track_index, track_type. Unsupported routes are reported explicitly.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "set_track_routing", Command: "set_track_routing", Mutating: boolPtr(true),
		Description: "Guarded routing edit. params: track_index, track_type, target_id, input_type/input_channel/output_type/output_channel (exact available names). Type and dependent channel changes require separate calls with an intervening read; unsafe compound requests fail before any write.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "get_mixer_state", Command: "get_mixer_state", Mutating: boolPtr(false),
		Description: "Read one track/return/master mixer and its target_id. params: track_index (default 0), track_type (track|return|master). Pan and dB displays are separate; silence is JSON null plus silence=true.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
	{
		Name: "set_track_mixer", Command: "set_track_mixer", Mutating: boolPtr(true),
		Description: "Guarded mixer edit. params: track_index, track_type, target_id from get_mixer_state; volume (parameter units) OR volume_db (number or 'silence'), panning, sends (index strings to values), mute/solo/arm booleans, optional exclusive_solo. Every field is preflighted; failures report rollback status.",
		Params:      []param{{Name: "params", Type: "object", Required: true, Description: "Command parameters, as described above."}},
		PassParams:  true,
	},
}
