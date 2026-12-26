package lsusb

import "fmt"

// This file writes the descriptors of audio, from the specifications "USB
// Device Class Definition for Audio Devices", its parts for data formats and
// for terminals, and "for MIDI Devices", all of the version 1.0.

// fields reads the fields of a descriptor one after the other, and writes
// each. It stops at the end of the descriptor.
type fields struct {
	p  *printer
	in int
	d  desc
	at int
	// short tells that a field was missing.
	short bool
}

// next returns the next number of size bytes, and false at the end.
func (f *fields) next(size int) (uint32, bool) {
	if f.short || f.at+size > len(f.d) {
		f.short = true
		return 0, false
	}
	v := f.d.bits(f.at, size)
	f.at += size
	return v, true
}

// num writes a field of size bytes as a decimal number, and returns it.
func (f *fields) num(name string, size int, note func(n int) string) int {
	v, ok := f.next(size)
	if !ok {
		return 0
	}
	text := ""
	if note != nil {
		text = note(int(v))
	}
	f.p.num(f.in, narrow, name, int(v), text)
	return int(v)
}

// hex writes a field of size bytes in base 16, and returns it.
func (f *fields) hex(name string, size int, note func(n int) string) uint32 {
	v, ok := f.next(size)
	if !ok {
		return 0
	}
	text := ""
	if note != nil {
		text = note(int(v))
	}
	f.p.hex(f.in, narrow, name, 2*size, v, text)
	return v
}

// str writes a field with the number of a string.
func (f *fields) str(name string) {
	f.num(name, 1, func(n int) string { return " " + f.p.dev.text(n) })
}

// each writes n fields of size bytes with one name.
func (f *fields) each(name string, n, size int) {
	for i := range n {
		f.num(indexed(name, 1, i), size, nil)
		if f.short {
			return
		}
	}
}

// end tells what is wrong with the length of the descriptor. in is where the
// warning starts.
func (f *fields) end(in int) {
	if f.short {
		f.p.line(in, "Warning: Length insufficient for descriptor type.")
	} else if rest := f.d.from(f.at); len(rest) > 0 {
		f.p.line(in, "Warning: Junk at end of descriptor (%d bytes):", len(rest))
		f.p.line(in+2, "%s", rest)
	}
}

// named returns a note with the name of a number.
func named(names []string, other string) func(int) string {
	return func(n int) string { return " " + pick(names, n, other) }
}

// start writes the title of a descriptor and its first three fields.
func (p *printer) start(in int, title string, d desc, names []string, other string) *fields {
	p.line(in, "%s", title)
	p.num(in+2, narrow, "bLength", d.u8(0), "")
	p.num(in+2, narrow, "bDescriptorType", d.u8(1), "")
	p.num(in+2, narrow, "bDescriptorSubtype", d.u8(2), " ("+pick(names, d.u8(2), other)+")")
	return &fields{p: p, in: in + 2, d: d, at: 3}
}

// The names of the kinds of descriptors.
var (
	controlKinds = []string{1: "HEADER", 2: "INPUT_TERMINAL", 3: "OUTPUT_TERMINAL", 4: "MIXER_UNIT", 5: "SELECTOR_UNIT", 6: "FEATURE_UNIT", 7: "PROCESSING_UNIT", 8: "EXTENSION_UNIT"}
	streamKinds  = []string{1: "AS_GENERAL", 2: "FORMAT_TYPE", 3: "FORMAT_SPECIFIC"}
	midiKinds    = []string{1: "HEADER", 2: "MIDI_IN_JACK", 3: "MIDI_OUT_JACK", 4: "ELEMENT"}
)

// channelNames holds the places of the speakers.
var channelNames = []string{
	"Left Front (L)", "Right Front (R)", "Center Front (C)", "Low Frequency Enhancement (LFE)", "Left Surround (LS)",
	"Right Surround (RS)", "Left of Center (LC)", "Right of Center (RC)", "Surround (S)", "Side Left (SL)",
	"Side Right (SR)", "Top (T)",
}

// featureNames holds what a feature unit can control.
var featureNames = []string{
	"Mute", "Volume", "Bass", "Mid", "Treble", "Graphic Equalizer", "Automatic Gain", "Delay", "Bass Boost", "Loudness",
}

// audio writes a descriptor of an interface of audio with the subclass sub.
func (p *printer) audio(d desc, sub int) {
	switch sub {
	case 1:
		p.audioControl(d)
	case 2:
		p.audioStream(d)
	default:
		p.midi(d)
	}
}

// audioControl writes a descriptor of the controls of audio.
func (p *printer) audioControl(d desc) {
	f := p.start(6, "AudioControl Interface Descriptor:", d, controlKinds, "unknown")
	terminal := func(n int) string { return " " + p.name("AT", hex4(n)) }
	switch d.u8(2) {
	case 1:
		if v, ok := f.next(2); ok {
			p.field(8, narrow, "bcdADC", bcd(int(v)), "")
		}
		f.hex("wTotalLength", 2, nil)
		f.each("baInterfaceNr", f.num("bInCollection", 1, nil), 1)
	case 2:
		f.num("bTerminalID", 1, nil)
		f.hex("wTerminalType", 2, terminal)
		f.num("bAssocTerminal", 1, nil)
		f.channels()
		f.str("iTerminal")
	case 3:
		f.num("bTerminalID", 1, nil)
		f.hex("wTerminalType", 2, terminal)
		f.num("bAssocTerminal", 1, nil)
		f.num("bSourceID", 1, nil)
		f.str("iTerminal")
	case 4:
		f.num("bUnitID", 1, nil)
		f.sources()
		f.channels()
		// The controls take what is left before the last byte.
		for i := 0; f.at < len(d)-1; i++ {
			f.hex(indexed("bmControls", 1, i), 1, nil)
		}
		f.str("iMixer")
	case 5:
		f.num("bUnitID", 1, nil)
		f.sources()
		f.str("iSelector")
	case 6:
		f.num("bUnitID", 1, nil)
		f.num("bSourceID", 1, nil)
		size := f.num("bControlSize", 1, nil)
		for i := 0; size > 0 && f.at < len(d)-1 && !f.short; i++ {
			v := f.hex(indexed("bmaControls", 1, i), size, nil)
			for bit, name := range featureNames {
				if v>>bit&1 != 0 {
					p.line(10, "%s Control", name)
				}
			}
		}
		f.str("iFeature")
	case 7:
		f.num("bUnitID", 1, nil)
		process := f.hex("wProcessType", 2, named([]string{"Undefined", "Up/Down-mix", "Dolby Prologic", "3D Stereo Extender", "Reverberation", "Chorus", "Dyn Range Comp"}, ""))
		f.sources()
		f.channels()
		f.controls()
		f.str("iProcessing")
		if process == 1 || process == 2 {
			modes := f.num("bNrModes", 1, nil)
			for i := 0; i < modes && !f.short; i++ {
				f.hex(indexed("waModes", 1, i), 2, nil)
			}
		}
	case 8:
		f.num("bUnitID", 1, nil)
		f.hex("wExtensionCode", 2, nil)
		f.sources()
		f.channels()
		f.controls()
		f.str("iExtension")
	default:
		p.line(8, "Invalid desc subtype: %s", d.from(3))
		return
	}
	f.end(6)
}

// sources writes the units that a unit gets its sound from.
func (f *fields) sources() {
	f.each("baSourceID", f.num("bNrInPins", 1, nil), 1)
}

// channels writes the channels of a sound.
func (f *fields) channels() {
	f.num("bNrChannels", 1, nil)
	f.p.set(f.in+2, f.hex("wChannelConfig", 2, nil), channelNames)
	f.str("iChannelNames")
}

// controls writes the set of controls of a unit.
func (f *fields) controls() {
	size := f.num("bControlSize", 1, nil)
	for i := 0; i < size && !f.short; i++ {
		f.hex(indexed("bmControls", 1, i), 1, nil)
	}
}

// audioFormat returns the name of a format of sound.
func audioFormat(n int) string {
	names := map[int][]string{
		0: {"TYPE_I_UNDEFINED", "PCM", "PCM8", "IEEE_FLOAT", "ALAW", "MULAW"},
		1: {"TYPE_II_UNDEFINED", "MPEG", "AC-3"},
		2: {
			"TYPE_III_UNDEFINED", "IEC1937_AC-3", "IEC1937_MPEG-1_Layer1", "IEC1937_MPEG-Layer2/3/NOEXT",
			"IEC1937_MPEG-2_EXT", "IEC1937_MPEG-2_Layer1_LS", "IEC1937_MPEG-2_Layer2/3_LS",
		},
	}
	return " " + pick(names[n>>12], n&0xfff, "undefined")
}

// audioStream writes a descriptor of a stream of sound.
func (p *printer) audioStream(d desc) {
	kind, format := d.u8(2), d.u8(3)
	if kind != 1 && (kind != 2 || format < 1 || format > 3) {
		p.raw(6, unrecognized, d)
		return
	}
	f := p.start(6, "AudioStreaming Interface Descriptor:", d, streamKinds, "invalid")
	if kind == 1 {
		f.num("bTerminalLink", 1, nil)
		f.num("bDelay", 1, func(int) string { return " frames" })
		f.hex("wFormatTag", 2, audioFormat)
		f.end(6)
		return
	}
	f.num("bFormatType", 1, func(n int) string { return " (FORMAT_TYPE_" + []string{"I", "II", "III"}[n-1] + ")" })
	if format == 2 {
		f.num("wMaxBitRate", 2, nil)
		f.num("wSamplesPerFrame", 2, nil)
	} else {
		f.num("bNrChannels", 1, nil)
		f.num("bSubframeSize", 1, nil)
		f.num("bBitResolution", 1, nil)
	}
	rates := f.num("bSamFreqType", 1, func(n int) string {
		if n == 0 {
			return " Continuous"
		}
		return " Discrete"
	})
	if rates == 0 && !f.short {
		f.num("tLowerSamFreq", 3, nil)
		f.num("tUpperSamFreq", 3, nil)
	}
	for i := 0; i < rates && !f.short; i++ {
		f.num(fmt.Sprintf("tSamFreq[%2d]", i), 3, nil)
	}
	f.end(6)
}

// jack writes the kind of a jack of MIDI.
func (f *fields) jack() {
	f.num("bJackType", 1, named([]string{1: "Embedded", 2: "External"}, ""))
}

// pins writes the pins that a jack or an element of MIDI listens to.
func (f *fields) pins() {
	n := f.num("bNrInputPins", 1, nil)
	for i := 0; i < n && !f.short; i++ {
		f.hex(indexed("baSource", 1, i), 2, func(v int) string { return fmt.Sprintf(" (ID %d, Pin %d)", v&0xff, v>>8) })
	}
}

// midi writes a descriptor of MIDI.
func (p *printer) midi(d desc) {
	f := p.start(6, "MIDIStreaming Interface Descriptor:", d, midiKinds, "unknown")
	switch d.u8(2) {
	case 1:
		if v, ok := f.next(2); ok {
			p.field(8, narrow, "bcdMSC", bcd(int(v)), "")
		}
		f.hex("wTotalLength", 2, nil)
	case 2:
		f.jack()
		f.num("bJackID", 1, nil)
		f.str("iJack")
	case 3:
		f.jack()
		f.num("bJackID", 1, nil)
		f.pins()
		f.str("iJack")
	case 4:
		f.num("bElementID", 1, nil)
		f.pins()
		f.num("bNrOutputPins", 1, nil)
		f.num("bInTerminalLink", 1, nil)
		f.num("bOutTerminalLink", 1, nil)
		if size := f.num("bElCapsSize", 1, nil); size > 0 {
			p.set(10, f.hex("bmElementCaps", size, nil), []string{
				"Undefined", "MIDI Clock", "MTC (MIDI Time Code)", "MMC (MIDI Machine Control)", "GM1 (General MIDI v.1)",
				"GM2 (General MIDI v.2)", "GS MIDI Extension", "XG MIDI Extension", "EFX", "MIDI Patch Bay",
				"DLS1 (Downloadable Sounds Level 1)", "DLS2 (Downloadable Sounds Level 2)",
			})
		}
		f.str("iElement")
	default:
		p.line(8, "Invalid desc subtype: %s", d.from(3))
		return
	}
	f.end(6)
}

// audioEndpoint writes the descriptor of an endpoint of a stream of sound,
// or of MIDI with the subclass 3.
func (p *printer) audioEndpoint(d desc, sub int) {
	if sub == 3 {
		f := p.start(8, "MIDIStreaming Endpoint Descriptor:", d, []string{1: "GENERAL", 2: "GENERAL_2_0"}, "invalid")
		f.each("baAssocJackID", f.num("bNumEmbMIDIJack", 1, nil), 1)
		f.end(8)
		return
	}
	f := p.start(8, "AudioStreaming Endpoint Descriptor:", d, []string{1: "EP_GENERAL"}, "invalid")
	p.set(12, f.hex("bmAttributes", 1, nil), []string{0: "Sampling Frequency", 1: "Pitch", 7: "MaxPacketsOnly"})
	f.num("bLockDelayUnits", 1, named([]string{"Undefined", "Milliseconds", "Decoded PCM samples"}, ""))
	f.hex("wLockDelay", 2, nil)
	f.end(8)
}
