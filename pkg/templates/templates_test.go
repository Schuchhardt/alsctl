package templates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Schuchhardt/alsctl/internal/ids"
	"github.com/Schuchhardt/alsctl/internal/xmltree"
)

const song = "../../testdata/fixtures/song12.xml"

func TestExtractTrackAndDevices(t *testing.T) {
	if _, _, err := Extract(song, ExtractOptions{}); err == nil {
		t.Fatal("a set without --track or --all imported something")
	}
	if _, _, err := Extract(song, ExtractOptions{Tracks: []string{"Nope"}}); err == nil {
		t.Fatal("unknown track accepted")
	}
	got, warns, err := Extract(song, ExtractOptions{Tracks: []string{"Kick"}})
	if err != nil || len(warns) > 0 {
		t.Fatal(err, warns)
	}
	var desc []string
	for _, tp := range got {
		desc = append(desc, tp.Kind+":"+tp.Name+":"+tp.Category)
		if tp.Live != "12.0_12049" || tp.SourceSHA256 == "" || !filepath.IsAbs(tp.Source) {
			t.Fatalf("provenance %+v", tp)
		}
		if id, _ := tp.Node.Attr("Id"); id != "0" {
			t.Fatalf("%s list id %s", tp.Name, id)
		}
		ix := ids.Build(tp.Node)
		min := int64(1 << 60)
		for id := range ix.Pointees {
			if id < min {
				min = id
			}
		}
		if min != 1 || ix.Max != int64(len(ix.Pointees)) {
			t.Fatalf("%s pointees not renumbered from 1: min %d max %d n %d", tp.Name, min, ix.Max, len(ix.Pointees))
		}
	}
	want := "track:Kick:,device:Kick - MidiPitcher:midi_effect,device:Kick - Synth:instrument,device:Kick - Limiter:audio_effect"
	if strings.Join(desc, ",") != want {
		t.Fatalf("got %v", desc)
	}
	// The track template keeps its envelopes pointing at its own parameters.
	ix := ids.Build(got[0].Node)
	for _, r := range ix.Refs {
		if ix.Target(r) == nil {
			t.Fatalf("dangling reference %s=%s", r.Path(), r.Value())
		}
	}
}

func TestSaveListFind(t *testing.T) {
	dir := t.TempDir()
	got, _, err := Extract(song, ExtractOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tp := range got {
		if _, err := Save(dir, tp, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Save(dir, got[0], false); err == nil {
		t.Fatal("overwrote without asking")
	}
	all, err := List(dir)
	if err != nil || len(all) != len(got) {
		t.Fatalf("%v: %d of %d", err, len(all), len(got))
	}
	tp, err := Find(dir, "Vox - Compressor2")
	if err != nil {
		t.Fatal(err)
	}
	if tp.Category != AudioEffect || tp.Node.Name != "Compressor2" || tp.Node.Find("SideChain/RoutedInput/Routable/Target").Value() != "AudioIn/Track.11/PostFxOut" {
		t.Fatalf("%+v", tp)
	}
	// Return tracks give device templates, never track templates.
	if _, err := Find(dir, "A-Reverb"); err == nil {
		t.Fatal("return track stored as a track template")
	}
}

func TestADV(t *testing.T) {
	got, _, err := Extract(song, ExtractOptions{Tracks: []string{"Vox"}, NoTracks: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "Presets", "Audio Effects", "EQ Eight")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root := &xmltree.Node{Name: "Ableton"}
	root.SetAttr("MajorVersion", "5")
	root.SetAttr("MinorVersion", "12.0_12049")
	root.AppendChild(got[0].Node.Clone())
	doc := &xmltree.Document{Prolog: []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"), Root: root, Epilog: []byte("\n"), Newline: "\n"}
	p := filepath.Join(dir, "Bright.adv")
	if err := os.WriteFile(p, doc.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	adv, _, err := Extract(p, ExtractOptions{})
	if err != nil || len(adv) != 1 {
		t.Fatal(err, adv)
	}
	if adv[0].Name != "Bright" || adv[0].Tag != "Eq8" || adv[0].Category != AudioEffect {
		t.Fatalf("%+v", adv[0])
	}
	if _, _, err := Extract(strings.TrimSuffix(p, ".adv")+".adg", ExtractOptions{}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf(".adg: %v", err)
	}
}
