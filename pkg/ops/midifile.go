package ops

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
)

// MIDIOptions selects what ReadMIDI takes from a Standard MIDI File.
type MIDIOptions struct {
	// Track is the 0-based track chunk to read; -1 reads every track.
	Track int
	// Channel is the 1-based MIDI channel to read; 0 reads every channel.
	Channel int
}

// MIDIFile is what ReadMIDI found besides the notes.
type MIDIFile struct {
	Format   int     `json:"format"`
	Tracks   int     `json:"tracks"`
	PPQ      int     `json:"ppq"`
	Name     string  `json:"name,omitempty"`
	Tempo    float64 `json:"tempo,omitempty"`
	Length   float64 `json:"length_beats"`
	Notes    []Note  `json:"-"`
	Warnings []string
}

// ReadMIDI reads the notes of a Standard MIDI File (format 0 or 1). Times are
// in beats: ticks divided by the file's ticks per quarter note, so tempo
// changes do not move notes. Velocity comes from the note-on, release
// velocity from a note-off message when it carries one.
func ReadMIDI(data []byte, opt MIDIOptions) (MIDIFile, error) {
	var f MIDIFile
	r := bytes.NewReader(data)
	id, body, err := chunk(r)
	if err != nil || id != "MThd" || len(body) < 6 {
		return f, errors.New("not a Standard MIDI File (no MThd header)")
	}
	f.Format = int(binary.BigEndian.Uint16(body[0:2]))
	f.Tracks = int(binary.BigEndian.Uint16(body[2:4]))
	div := binary.BigEndian.Uint16(body[4:6])
	if div&0x8000 != 0 {
		return f, errors.New("SMPTE time division is not supported (only ticks per quarter note)")
	}
	if div == 0 {
		return f, errors.New("the file's time division is 0")
	}
	if f.Format == 2 {
		return f, errors.New("format 2 MIDI files (independent patterns) are not supported")
	}
	f.PPQ = int(div)
	if opt.Track >= f.Tracks {
		return f, fmt.Errorf("the file has %d tracks; track %d does not exist", f.Tracks, opt.Track)
	}
	var lastTick uint64
	ti := -1
	for r.Len() > 0 {
		id, body, err := chunk(r)
		if err != nil {
			return f, err
		}
		if id != "MTrk" {
			continue // alien chunk: skip, as the standard says
		}
		ti++
		if opt.Track >= 0 && ti != opt.Track {
			continue
		}
		end, err := f.readTrack(body, opt, ti)
		if err != nil {
			return f, fmt.Errorf("track %d: %w", ti, err)
		}
		lastTick = max(lastTick, end)
	}
	f.Length = float64(lastTick) / float64(f.PPQ)
	sortNotes(f.Notes)
	return f, nil
}

func chunk(r *bytes.Reader) (string, []byte, error) {
	var hdr [8]byte
	if _, err := r.Read(hdr[:]); err != nil {
		return "", nil, errors.New("truncated MIDI chunk header")
	}
	n := binary.BigEndian.Uint32(hdr[4:])
	if int64(n) > int64(r.Len()) {
		return "", nil, fmt.Errorf("MIDI chunk %q is truncated", hdr[:4])
	}
	b := make([]byte, n)
	_, _ = r.Read(b)
	return string(hdr[:4]), b, nil
}

func vlq(b []byte, i int) (uint64, int, error) {
	var v uint64
	for k := 0; k < 4; k++ {
		if i >= len(b) {
			return 0, i, errors.New("truncated variable-length number")
		}
		c := b[i]
		i++
		v = v<<7 | uint64(c&0x7f)
		if c&0x80 == 0 {
			return v, i, nil
		}
	}
	return 0, i, errors.New("variable-length number longer than 4 bytes")
}

func (f *MIDIFile) readTrack(b []byte, opt MIDIOptions, ti int) (uint64, error) {
	type open struct {
		tick uint64
		vel  byte
	}
	pending := map[[2]byte][]open{} // channel, key -> note-ons waiting for their off
	var tick uint64
	var status byte
	unmatched := 0
	beats := func(t uint64) float64 { return float64(t) / float64(f.PPQ) }
	closeNote := func(ch, key byte, rel *float64) {
		k := [2]byte{ch, key}
		q := pending[k]
		if len(q) == 0 {
			unmatched++
			return
		}
		on := q[0]
		pending[k] = q[1:]
		if tick == on.tick {
			return // zero-length note: nothing to play
		}
		n := Note{Pitch: int(key), StartTime: beats(on.tick), Duration: beats(tick - on.tick), Velocity: float64(max(on.vel, 1))}
		if rel != nil && *rel != 64 {
			n.ReleaseVelocity = rel
		}
		f.Notes = append(f.Notes, n)
	}
	for i := 0; i < len(b); {
		d, j, err := vlq(b, i)
		if err != nil {
			return tick, err
		}
		i = j
		tick += d
		if i >= len(b) {
			return tick, errors.New("truncated event")
		}
		c := b[i]
		switch {
		case c == 0xff: // meta
			if i+2 > len(b) {
				return tick, errors.New("truncated meta event")
			}
			typ := b[i+1]
			n, j, err := vlq(b, i+2)
			if err != nil || j+int(n) > len(b) {
				return tick, errors.New("truncated meta event")
			}
			data := b[j : j+int(n)]
			switch {
			case typ == 0x03 && f.Name == "" && (opt.Track < 0 || opt.Track == ti):
				f.Name = string(data)
			case typ == 0x51 && len(data) == 3 && f.Tempo == 0:
				us := int(data[0])<<16 | int(data[1])<<8 | int(data[2])
				if us > 0 {
					f.Tempo = math.Round(60e6/float64(us)*1000) / 1000
				}
			}
			i = j + int(n)
			if typ == 0x2f {
				i = len(b)
			}
			continue
		case c == 0xf0 || c == 0xf7: // sysex
			n, j, err := vlq(b, i+1)
			if err != nil || j+int(n) > len(b) {
				return tick, errors.New("truncated sysex event")
			}
			i = j + int(n)
			continue
		case c&0x80 != 0:
			status = c
			i++
		case status == 0:
			return tick, errors.New("running status without a previous status byte")
		}
		nd := 2
		if status&0xf0 == 0xc0 || status&0xf0 == 0xd0 {
			nd = 1
		}
		if i+nd > len(b) {
			return tick, errors.New("truncated channel event")
		}
		d1, d2 := b[i], byte(0)
		if nd == 2 {
			d2 = b[i+1]
		}
		i += nd
		ch := status & 0x0f
		if opt.Channel > 0 && int(ch)+1 != opt.Channel {
			continue
		}
		switch status & 0xf0 {
		case 0x90:
			if d2 > 0 {
				k := [2]byte{ch, d1}
				pending[k] = append(pending[k], open{tick, d2})
				continue
			}
			closeNote(ch, d1, nil)
		case 0x80:
			rel := float64(d2)
			closeNote(ch, d1, &rel)
		}
	}
	left := 0
	for k, q := range pending {
		for _, on := range q {
			if tick > on.tick {
				f.Notes = append(f.Notes, Note{Pitch: int(k[1]), StartTime: beats(on.tick), Duration: beats(tick - on.tick), Velocity: float64(max(on.vel, 1))})
			}
			left++
		}
	}
	if left > 0 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("track %d: %d notes had no note-off and were ended at the end of the track", ti, left))
	}
	if unmatched > 0 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("track %d: %d note-offs had no note-on", ti, unmatched))
	}
	return tick, nil
}

// MIDIExport holds what WriteMIDI writes besides the notes.
type MIDIExport struct {
	Name        string
	Tempo       float64 // BPM; 0 writes none
	Numerator   int     // time signature; 0 writes none
	Denominator int
	// Length, in beats, places the end of the track (at least the last note-off).
	Length float64
}

// ppqOut is the resolution alsctl writes: 960 ticks per quarter note.
const ppqOut = 960

// WriteMIDI writes notes as a format-0 Standard MIDI File on channel 1.
// Muted notes are left out (MIDI files cannot mark them). It reports how many
// notes were left out.
func WriteMIDI(notes []Note, x MIDIExport) ([]byte, int) {
	type ev struct {
		tick uint64
		off  bool
		key  byte
		vel  byte
	}
	var evs []ev
	muted := 0
	tick := func(beats float64) uint64 { return uint64(math.Round(beats * ppqOut)) }
	clamp := func(v float64) byte { return byte(math.Max(0, math.Min(127, math.Round(v)))) }
	var end uint64
	for _, n := range notes {
		if n.Mute {
			muted++
			continue
		}
		on, off := tick(n.StartTime), tick(n.StartTime+n.Duration)
		if off <= on {
			off = on + 1
		}
		rel := 64.0
		if n.ReleaseVelocity != nil {
			rel = *n.ReleaseVelocity
		}
		evs = append(evs, ev{on, false, byte(n.Pitch), max(clamp(n.Velocity), 1)}, ev{off, true, byte(n.Pitch), clamp(rel)})
		end = max(end, off)
	}
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].tick != evs[j].tick {
			return evs[i].tick < evs[j].tick
		}
		return evs[i].off && !evs[j].off
	})
	var t bytes.Buffer
	putVLQ := func(v uint64) {
		var b [5]byte
		i := len(b) - 1
		b[i] = byte(v & 0x7f)
		for v >>= 7; v > 0; v >>= 7 {
			i--
			b[i] = byte(v&0x7f) | 0x80
		}
		t.Write(b[i:])
	}
	meta := func(typ byte, data []byte) {
		putVLQ(0)
		t.Write([]byte{0xff, typ})
		putVLQ(uint64(len(data)))
		t.Write(data)
	}
	if x.Name != "" {
		meta(0x03, []byte(x.Name))
	}
	if x.Tempo > 0 {
		us := uint32(math.Round(60e6 / x.Tempo))
		meta(0x51, []byte{byte(us >> 16), byte(us >> 8), byte(us)})
	}
	if x.Numerator > 0 && x.Denominator > 0 {
		dd := byte(math.Round(math.Log2(float64(x.Denominator))))
		meta(0x58, []byte{byte(x.Numerator), dd, 24, 8})
	}
	var last uint64
	for _, e := range evs {
		putVLQ(e.tick - last)
		last = e.tick
		st := byte(0x90)
		if e.off {
			st = 0x80
		}
		t.Write([]byte{st, e.key, e.vel})
	}
	putVLQ(max(end, tick(x.Length)) - last)
	t.Write([]byte{0xff, 0x2f, 0x00})
	var out bytes.Buffer
	out.WriteString("MThd")
	_ = binary.Write(&out, binary.BigEndian, uint32(6))
	_ = binary.Write(&out, binary.BigEndian, [3]uint16{0, 1, ppqOut})
	out.WriteString("MTrk")
	_ = binary.Write(&out, binary.BigEndian, uint32(t.Len()))
	out.Write(t.Bytes())
	return out.Bytes(), muted
}

// LoadNotes reads notes from a .mid file (by extension or by its MThd header)
// or from JSON: a list of notes, or an object with "notes". Unknown JSON
// fields are an error. For a .mid it also returns the file's length in beats
// and its warnings.
func LoadNotes(b []byte, name string, m MIDIOptions) ([]Note, float64, []string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".mid" || ext == ".midi" || bytes.HasPrefix(b, []byte("MThd")) {
		f, err := ReadMIDI(b, m)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("%s: %w", name, err)
		}
		return f.Notes, f.Length, f.Warnings, nil
	}
	b = bytes.TrimSpace(b)
	var notes []Note
	var err error
	if bytes.HasPrefix(b, []byte("[")) {
		err = StrictJSON(b, &notes)
	} else {
		var c struct {
			Notes []Note `json:"notes"`
		}
		d := json.NewDecoder(bytes.NewReader(b))
		err = d.Decode(&c)
		notes = c.Notes
		if err == nil {
			// an exported clip carries more fields; only check the notes strictly
			var raw struct {
				Notes json.RawMessage `json:"notes"`
			}
			_ = json.Unmarshal(b, &raw)
			if len(raw.Notes) > 0 {
				err = StrictJSON(raw.Notes, &notes)
			}
		}
	}
	if err != nil {
		return nil, 0, nil, fmt.Errorf("%s: %w", name, err)
	}
	return notes, 0, nil, nil
}

// StrictJSON decodes one JSON value refusing unknown fields, so a misspelled
// field is an error rather than a silent default.
func StrictJSON(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}
