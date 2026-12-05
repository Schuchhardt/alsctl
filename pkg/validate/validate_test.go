package validate

import (
	"os"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/xmltree"
	"github.com/Schuchhardt/alsctl/pkg/als"
)

func load(t *testing.T) *als.LiveSet {
	t.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/minimal12.xml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := als.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func codes(r Report) map[string]Severity {
	m := map[string]Severity{}
	for _, f := range r.Findings {
		m[f.Code] = f.Severity
	}
	return m
}

func TestFixtureIsClean(t *testing.T) {
	r := Run(load(t), Options{})
	if len(r.Findings) != 0 {
		t.Fatalf("findings on the clean fixture: %+v", r.Findings)
	}
}

// Each case seeds one defect seen in practice and expects its finding.
func TestSeededDefects(t *testing.T) {
	cases := []struct {
		name string
		code string
		sev  Severity
		edit func(ls *xmltree.Node)
	}{
		{"duplicate pointee", "duplicate_pointee_id", Critical, func(ls *xmltree.Node) {
			ls.Find("Tracks/ReturnTrack/DeviceChain/Mixer/Sends/TrackSendHolder/Send/AutomationTarget").SetAttr("Id", "1004")
		}},
		{"NextPointeeId too low", "next_pointee_id", Critical, func(ls *xmltree.Node) {
			ls.Child("NextPointeeId").SetValue("1008")
		}},
		{"non-unique list ids", "non_unique_list_id", Critical, func(ls *xmltree.Node) {
			ls.Find("Scenes").Children[1].SetAttr("Id", "0")
		}},
		{"broken PointeeId", "broken_pointee_ref", Critical, func(ls *xmltree.Node) {
			ls.Find("Tracks/MidiTrack/AutomationEnvelopes/Envelopes/AutomationEnvelope/EnvelopeTarget/PointeeId").SetValue("999")
		}},
		{"envelope on another track", "envelope_targets_other_track", High, func(ls *xmltree.Node) {
			ls.Find("Tracks/MidiTrack/AutomationEnvelopes/Envelopes/AutomationEnvelope/EnvelopeTarget/PointeeId").SetValue("1002")
		}},
		{"duplicate NoteId", "duplicate_note_id", Critical, func(ls *xmltree.Node) {
			for _, n := range ls.FindAll("Tracks/MidiTrack/DeviceChain/MainSequencer/ClipTimeable/ArrangerAutomation/Events/MidiClip/Notes/KeyTracks/KeyTrack/Notes/MidiNoteEvent") {
				n.SetAttr("NoteId", "1")
			}
		}},
		{"NoteIdGenerator behind", "note_id_generator", Critical, func(ls *xmltree.Node) {
			ls.Find("Tracks/MidiTrack/DeviceChain/MainSequencer/ClipTimeable/ArrangerAutomation/Events/MidiClip/Notes/NoteIdGenerator/NextId").SetValue("2")
		}},
		{"ungrouped track routed to group", "ungrouped_track_routed_to_group", Critical, func(ls *xmltree.Node) {
			ls.Find("Tracks/MidiTrack/TrackGroupId").SetValue("-1")
		}},
		{"group id missing", "track_group_missing", Critical, func(ls *xmltree.Node) {
			ls.Find("Tracks/MidiTrack/TrackGroupId").SetValue("77")
		}},
		{"clip slots vs scenes", "clipslots_vs_scenes", High, func(ls *xmltree.Node) {
			list := ls.Find("Tracks/MidiTrack/DeviceChain/MainSequencer/ClipSlotList")
			list.RemoveChild(list.Children[1])
		}},
		{"sends vs returns", "sends_vs_returns", High, func(ls *xmltree.Node) {
			sends := ls.Find("Tracks/GroupTrack/DeviceChain/Mixer/Sends")
			sends.RemoveChild(sends.Children[0])
		}},
		{"routing to missing track", "routing_to_missing_track", High, func(ls *xmltree.Node) {
			ls.Find("Tracks/ReturnTrack/DeviceChain/AudioOutputRouting/Target").SetValue("AudioOut/Track.99/TrackIn")
		}},
		{"main tempo envelope missing", "main_envelope_missing", High, func(ls *xmltree.Node) {
			envs := ls.Find("MainTrack/AutomationEnvelopes/Envelopes")
			envs.RemoveChild(envs.Children[0])
		}},
		{"duplicate track id", "duplicate_track_id", Critical, func(ls *xmltree.Node) {
			ls.Find("Tracks/ReturnTrack").SetAttr("Id", "11")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := load(t)
			tc.edit(s.LiveSetNode())
			got := codes(Run(s, Options{}))
			sev, ok := got[tc.code]
			if !ok {
				t.Fatalf("expected %s, got %v", tc.code, got)
			}
			if sev != tc.sev {
				t.Fatalf("%s severity = %s, want %s", tc.code, sev, tc.sev)
			}
		})
	}
}

func TestDuplicateNamesAndDocuments(t *testing.T) {
	s := load(t)
	ls := s.LiveSetNode()
	ls.Find("Tracks/ReturnTrack/Name/EffectiveName").SetValue("Bass")
	got := codes(Run(s, Options{}))
	if got["duplicate_track_name"] != Medium {
		t.Fatalf("got %v", got)
	}
}
