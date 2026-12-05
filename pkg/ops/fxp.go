package ops

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Schuchhardt/alsctl/pkg/als"
	"github.com/Schuchhardt/alsctl/pkg/templates"
)

// FXP is a VST2 program file (.fxp) holding an opaque chunk ('FPCh'), the
// format Serum and most synths save.
type FXP struct {
	PluginID    uint32
	PluginIDStr string
	Version     uint32
	Name        string
	Chunk       []byte
}

// Live stores a VST2 plug-in's state in VstPreset/Buffer and its format in
// VstPreset/Type as a four-character code. Every Serum in the corpus has
// 'FBCh' (opaque chunk), and Serum loaded program chunks ('FPCh' .fxp files)
// written into that Buffer; 'FPCh' itself is accepted as the same kind.
var chunkTypes = map[string]bool{"1178747752": true /* FBCh */, "1179665256": true /* FPCh */}

// ParseFXP reads a .fxp program file. Layout (VST2 SDK, big-endian): 'CcnK',
// byte size, 'FPCh', format version, plug-in id, plug-in version, number of
// parameters, 28-byte program name, chunk size, chunk.
func ParseFXP(b []byte) (FXP, error) {
	var f FXP
	if len(b) < 60 || string(b[0:4]) != "CcnK" {
		return f, fmt.Errorf("not a VST2 preset (.fxp): no CcnK header")
	}
	switch magic := string(b[8:12]); magic {
	case "FPCh":
	case "FxCk":
		return f, fmt.Errorf("this .fxp stores a parameter list (FxCk), not a chunk: not supported")
	case "FBCh", "FxBk":
		return f, fmt.Errorf("this is a bank (.fxb), not a single program")
	default:
		return f, fmt.Errorf("unknown .fxp type %q", magic)
	}
	f.PluginID = binary.BigEndian.Uint32(b[16:20])
	f.PluginIDStr = string(b[16:20])
	f.Version = binary.BigEndian.Uint32(b[20:24])
	f.Name = strings.TrimRight(string(b[28:56]), "\x00")
	if i := strings.IndexByte(f.Name, 0); i >= 0 {
		f.Name = f.Name[:i]
	}
	n := binary.BigEndian.Uint32(b[56:60])
	if uint64(n) > uint64(len(b)-60) {
		return f, fmt.Errorf("truncated .fxp: chunk of %d bytes, %d in the file", n, len(b)-60)
	}
	f.Chunk = b[60 : 60+int(n)]
	return f, nil
}

func decodeHex(h string) ([]byte, error) { return hex.DecodeString(h) }

// SetVst2Preset replaces a VST2 plug-in's state with a .fxp program: the chunk
// goes, as upper-case hex in Live's layout, into the device's
// VstPreset/Buffer. The .fxp must be for the same plug-in (its id matches
// VstPluginInfo/UniqueId) and the device must already keep its state as a
// chunk. Configured parameters keep their set values, which Live applies over
// the preset. A device named "PLUGIN - PRESET" is renamed after the new preset.
func SetVst2Preset(trackSel, devSel string, f FXP) Op {
	return func(s *als.LiveSet) (Result, error) {
		var r Result
		c, err := findChain(s, trackSel)
		if err != nil {
			return r, err
		}
		dev, _, err := findDevice(c, devSel)
		if err != nil {
			return r, err
		}
		name := templates.DeviceName(dev)
		info := dev.Find("PluginDesc/VstPluginInfo")
		if dev.Name != "PluginDevice" || info == nil {
			return r, fmt.Errorf("device %q is not a VST2 plug-in", name)
		}
		if id := info.Child("UniqueId").Value(); id != fmt.Sprint(f.PluginID) {
			return r, fmt.Errorf("the preset is for plug-in id %d (%q), %q has id %s", f.PluginID, f.PluginIDStr, name, id)
		}
		vp := info.Find("Preset/VstPreset")
		if vp == nil {
			return r, fmt.Errorf("device %q has no stored VST state (VstPreset)", name)
		}
		if t := vp.Child("Type").Value(); !chunkTypes[t] {
			return r, fmt.Errorf("device %q keeps its state as %s, not as a chunk: not supported", name, t)
		}
		buf := vp.Child("Buffer")
		if buf == nil {
			return r, fmt.Errorf("device %q has no VstPreset/Buffer", name)
		}
		old := len(strings.Join(strings.Fields(buf.Text), "")) / 2
		buf.HasText = true
		buf.Text = hexText(strings.ToUpper(hex.EncodeToString(f.Chunk)), depth(buf))
		r.changef("%q on track %q: preset %q loaded (%d bytes, was %d)", name, c.Name, f.Name, len(f.Chunk), old)
		// A device named "PLUGIN - PRESET" (how Live names a plug-in loaded
		// with a preset) follows the new preset's name.
		plug := info.Child("PlugName").Value()
		if un := dev.Child("UserName"); un != nil && f.Name != "" && strings.HasPrefix(un.Value(), plug+" - ") {
			nw := plug + " - " + f.Name
			un.SetValue(nw)
			r.changef("device renamed %q -> %q", name, nw)
		}
		if n := len(pluginParams(dev)); n > 0 {
			r.warnf("%d parameters are configured on this device: Live applies their values from the set over the preset", n)
		}
		return r, nil
	}
}
