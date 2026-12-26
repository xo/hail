package lsusb

import "fmt"

// This file writes the descriptors of video, from the specification "USB
// Device Class Definition for Video Devices" 1.5 and its parts for formats.

// The names of the kinds of descriptors.
var (
	videoControlKinds = []string{1: "HEADER", 2: "INPUT_TERMINAL", 3: "OUTPUT_TERMINAL", 4: "SELECTOR_UNIT", 5: "PROCESSING_UNIT", 6: "EXTENSION_UNIT", 7: "ENCODING UNIT"}
	videoStreamKinds  = []string{
		1: "INPUT_HEADER", 2: "OUTPUT_HEADER", 3: "STILL_IMAGE_FRAME", 4: "FORMAT_UNCOMPRESSED", 5: "FRAME_UNCOMPRESSED",
		6: "FORMAT_MJPEG", 7: "FRAME_MJPEG", 10: "FORMAT_MPEG2TS", 13: "COLORFORMAT", 16: "FORMAT_FRAME_BASED", 17: "FRAME_FRAME_BASED",
	}
)

// cameraNames, processNames and encodeNames hold what a camera, a processing
// unit and an encoding unit can control.
var (
	cameraNames = []string{
		"Scanning Mode", "Auto-Exposure Mode", "Auto-Exposure Priority", "Exposure Time (Absolute)", "Exposure Time (Relative)",
		"Focus (Absolute)", "Focus (Relative)", "Iris (Absolute)", "Iris (Relative)", "Zoom (Absolute)", "Zoom (Relative)",
		"PanTilt (Absolute)", "PanTilt (Relative)", "Roll (Absolute)", "Roll (Relative)", "Reserved", "Reserved", "Focus, Auto", "Privacy",
	}
	processNames = []string{
		"Brightness", "Contrast", "Hue", "Saturation", "Sharpness", "Gamma", "White Balance Temperature", "White Balance Component",
		"Backlight Compensation", "Gain", "Power Line Frequency", "Hue, Auto", "White Balance Temperature, Auto",
		"White Balance Component, Auto", "Digital Multiplier", "Digital Multiplier Limit", "Analog Video Standard", "Analog Video Lock Status",
	}
	encodeNames = []string{
		"Select Layer", "Profile and Toolset", "Video Resolution", "Minimum Frame Interval", "Slice Mode", "Rate Control Mode",
		"Average Bit Rate", "CPB Size", "Peak Bit Rate", "Quantization Parameter", "Synchronization and Long-Term Reference Frame",
		"Long-Term Buffer", "Picture Long-Term Reference", "LTR Validation", "Level IDC", "SEI Message", "QP Range", "Priority ID",
		"Start or Stop Layer/View", "Error Resiliency",
	}
	standardNames = []string{"None", "NTSC - 525/60", "PAL - 625/50", "SECAM - 625/50", "NTSC - 625/50", "PAL - 525/60"}
)

// fits reports whether d has the n bytes that its fields need, and writes a
// warning when it does not.
func (p *printer) fits(d desc, n int) bool {
	if len(d) < n {
		p.line(6, tooShort)
		return false
	}
	return true
}

// junk writes the bytes of d from at on, which no field holds.
func (p *printer) junk(d desc, at int) {
	if rest := d.from(at); len(rest) > 0 {
		p.line(8, "junk at descriptor end: %s", rest)
	}
}

// videoControl writes a descriptor of the controls of video.
func (p *printer) videoControl(d desc) {
	const in = 8
	kind := d.u8(2)
	p.line(6, "VideoControl Interface Descriptor:")
	p.num(in, narrow, "bLength", d.u8(0), "")
	p.num(in, narrow, "bDescriptorType", d.u8(1), "")
	p.num(in, narrow, "bDescriptorSubtype", kind, " ("+pick(videoControlKinds, kind, "unknown")+")")
	end := 0
	switch kind {
	case 1:
		end = 12 + d.u8(11)
		if !p.fits(d, max(12, end)) {
			return
		}
		p.field(in, narrow, "bcdUVC", bcd(d.u16(3)), "")
		p.hex(in, narrow, "wTotalLength", 4, uint32(d.u16(5)), "")
		clock := d.u32(7)
		p.field(in, 35, "dwClockFrequency", fmt.Sprintf("%d.%06dMHz", clock/1000000, clock%1000000), "")
		p.num(in, narrow, "bInCollection", d.u8(11), "")
		for i := range d.u8(11) {
			p.num(in, narrow, indexed("baInterfaceNr", 2, i), d.u8(12+i), "")
		}
	case 2:
		camera := d.u16(4) == 0x201
		end = 8
		if camera {
			end = 15 + d.u8(14)
		}
		if !p.fits(d, end) {
			return
		}
		p.videoTerminal(d)
		p.str(in, narrow, "iTerminal", d.u8(7))
		if camera {
			p.num(in, 31, "wObjectiveFocalLengthMin", d.u16(8), "")
			p.num(in, 31, "wObjectiveFocalLengthMax", d.u16(10), "")
			p.num(in, 31, "wOcularFocalLength", d.u16(12), "")
			p.num(in, 31, "bControlSize", d.u8(14), "")
			controls := d.bits(15, d.u8(14))
			p.hex(in, 31, "bmControls", 8, controls, "")
			p.set(in+2, controls, cameraNames)
		}
	case 3:
		end = 9
		if !p.fits(d, end) {
			return
		}
		p.videoTerminal(d)
		p.num(in, narrow, "bSourceID", d.u8(7), "")
		p.str(in, narrow, "iTerminal", d.u8(8))
	case 4:
		pins := d.u8(4)
		end = 6 + pins
		if !p.fits(d, end) {
			return
		}
		p.num(in, narrow, "bUnitID", d.u8(3), "")
		p.num(in, narrow, "bNrInPins", pins, "")
		for i := range pins {
			p.num(in, narrow, indexed("baSource", 2, i), d.u8(5+i), "")
		}
		p.str(in, narrow, "iSelector", d.u8(5+pins))
	case 5:
		size := d.u8(7)
		end = 10 + size
		// The version 1.0 has no field for the standards.
		if !p.fits(d, 9+size) {
			return
		}
		p.num(in, narrow, "bUnitID", d.u8(3), "")
		p.num(in, narrow, "bSourceID", d.u8(4), "")
		p.num(in, narrow, "wMaxMultiplier", d.u16(5), "")
		p.num(in, narrow, "bControlSize", size, "")
		controls := d.bits(8, size)
		p.hex(in, narrow, "bmControls", 8, controls, "")
		p.set(in+2, controls, processNames)
		p.str(in, narrow, "iProcessing", d.u8(8+size))
		standards := uint32(d.u8(9 + size))
		p.hex(in, narrow, "bmVideoStandards", 2, standards, "")
		p.set(in+2, standards, standardNames)
	case 6:
		pins := d.u8(21)
		size := d.u8(22 + pins)
		end = 24 + pins + size
		if !p.fits(d, end) {
			return
		}
		p.num(in, narrow, "bUnitID", d.u8(3), "")
		p.left(in, "guidExtensionCode", "     "+d.guid(4))
		p.num(in, narrow, "bNumControls", d.u8(20), "")
		p.num(in, narrow, "bNrInPins", pins, "")
		for i := range pins {
			p.num(in, narrow, indexed("baSourceID", 2, i), d.u8(22+i), "")
		}
		p.num(in, narrow, "bControlSize", size, "")
		for i := range size {
			p.hex(in, narrow, indexed("bmControls", 2, i), 2, uint32(d.u8(23+pins+i)), "")
		}
		p.str(in, narrow, "iExtension", d.u8(23+pins+size))
	case 7:
		size := d.u8(6)
		end = 7 + 2*size
		if !p.fits(d, end) {
			return
		}
		p.num(in, narrow, "bUnitID", d.u8(3), "")
		p.num(in, narrow, "bSourceID", d.u8(4), "")
		p.str(in, narrow, "iEncoding", d.u8(5))
		p.num(in, narrow, "bControlSize", size, "")
		for i, name := range []string{"bmControls", "bmControlsRuntime"} {
			controls := d.bits(7+i*size, size)
			p.hex(in, middle, name, 8, controls, "")
			p.set(in+2, controls, encodeNames)
		}
	default:
		p.line(in, "Invalid desc subtype: %s", d.from(3))
		return
	}
	p.junk(d, end)
}

// videoTerminal writes what each terminal of video has.
func (p *printer) videoTerminal(d desc) {
	p.num(8, narrow, "bTerminalID", d.u8(3), "")
	p.hex(8, narrow, "wTerminalType", 4, uint32(d.u16(4)), " "+p.name("VT", hex4(d.u16(4))))
	p.num(8, narrow, "bAssocTerminal", d.u8(6), "")
}

// videoStream writes a descriptor of a stream of video.
func (p *printer) videoStream(d desc) {
	const in = 8
	kind := d.u8(2)
	p.line(6, "VideoStreaming Interface Descriptor:")
	num := func(name string, n int) { p.num(in, wide, name, n, "") }
	num("bLength", d.u8(0))
	num("bDescriptorType", d.u8(1))
	p.num(in, wide, "bDescriptorSubtype", kind, " ("+pick(videoStreamKinds, kind, "unknown")+")")
	address := func(at int) {
		p.hex(in, wide, "bEndpointAddress", 2, uint32(d.u8(at)), "  "+endpoint(d.u8(at)))
	}
	end := 0
	switch kind {
	case 1, 2:
		formats, size, head := d.u8(3), d.u8(12), 13
		if kind == 2 {
			size, head = d.u8(8), 9
		}
		end = head + formats*size
		if !p.fits(d, max(end, head)) {
			return
		}
		num("bNumFormats", formats)
		p.hex(in, wide, "wTotalLength", 4, uint32(d.u16(4)), "")
		address(6)
		if kind == 1 {
			num("bmInfo", d.u8(7))
			num("bTerminalLink", d.u8(8))
			num("bStillCaptureMethod", d.u8(9))
			num("bTriggerSupport", d.u8(10))
			num("bTriggerUsage", d.u8(11))
		} else {
			num("bTerminalLink", d.u8(7))
		}
		num("bControlSize", size)
		for i := range formats {
			num(indexed("bmaControls", 2, i), int(d.bits(head+i*size, size)))
		}
	case 3:
		sizes := d.u8(4)
		kinds := d.u8(5 + 4*sizes)
		end = 6 + 4*sizes + kinds
		if !p.fits(d, end) {
			return
		}
		address(3)
		num("bNumImageSizePatterns", sizes)
		for i := range sizes {
			num(indexed("wWidth", 2, i), d.u16(5+4*i))
			num(indexed("wHeight", 2, i), d.u16(7+4*i))
		}
		num("bNumCompressionPatterns", kinds)
		for i := range kinds {
			num(indexed("bCompression", 2, i), d.u8(6+4*sizes+i))
		}
	case 4, 16:
		end = 27
		if kind == 16 {
			end = 28
		}
		if !p.fits(d, end) {
			return
		}
		num("bFormatIndex", d.u8(3))
		num("bNumFrameDescriptors", d.u8(4))
		p.field(in, 76, "guidFormat", d.guid(5), "")
		num("bBitsPerPixel", d.u8(21))
		p.videoShape(d, 22)
		if kind == 16 {
			p.num(in, wide-2, "bVariableSize", d.u8(27), "")
		}
	case 5, 7, 17:
		p.videoFrame(d)
		return
	case 6:
		end = 11
		if !p.fits(d, end) {
			return
		}
		num("bFormatIndex", d.u8(3))
		num("bNumFrameDescriptors", d.u8(4))
		num("bFlags", d.u8(5))
		p.line(in+2, "Fixed-size samples: %s", yes(d.u8(5)&1 != 0))
		p.videoShape(d, 6)
	case 10:
		end = 7
		if len(d) >= 23 {
			end = 23
		}
		if !p.fits(d, end) {
			return
		}
		num("bFormatIndex", d.u8(3))
		num("bDataOffset", d.u8(4))
		num("bPacketLength", d.u8(5))
		num("bStrideLength", d.u8(6))
		if end == 23 {
			p.field(in, 76, "guidStrideFormat", d.guid(7), "")
		}
	case 13:
		end = 6
		if !p.fits(d, end) {
			return
		}
		color := func(name string, at int, names []string) {
			p.num(in, wide, name, d.u8(at), " ("+pick(names, d.u8(at), "Unknown")+")")
		}
		color("bColorPrimaries", 3, []string{"Unspecified", "BT.709,sRGB", "BT.470-2 (M)", "BT.470-2 (B,G)", "SMPTE 170M", "SMPTE 240M"})
		color("bTransferCharacteristics", 4, []string{"Unspecified", "BT.709", "BT.470-2 (M)", "BT.470-2 (B,G)", "SMPTE 170M", "SMPTE 240M", "Linear", "sRGB"})
		color("bMatrixCoefficients", 5, []string{"Unspecified", "BT.709", "FCC", "BT.470-2 (B,G)", "SMPTE 170M (BT.601)", "SMPTE 240M"})
	default:
		p.line(in, "Invalid desc subtype: %s", d.from(3))
		return
	}
	p.junk(d, end)
}

// videoShape writes the shape of the picture of a format, whose fields start
// at at.
func (p *printer) videoShape(d desc, at int) {
	const in = 8
	p.num(in, wide, "bDefaultFrameIndex", d.u8(at), "")
	p.num(in, wide, "bAspectRatioX", d.u8(at+1), "")
	p.num(in, wide, "bAspectRatioY", d.u8(at+2), "")
	flags := d.u8(at + 3)
	p.hex(in, wide, "bmInterlaceFlags", 2, uint32(flags), "")
	p.line(in+2, "Interlaced stream or variable: %s", yes(flags&1 != 0))
	// The bit is set when a frame has one field.
	p.line(in+2, "Fields per frame: %d fields", 2-flags>>1&1)
	p.line(in+2, "Field 1 first: %s", yes(flags&4 != 0))
	p.line(in+2, "Field pattern: %s", []string{
		"Field 1 only", "Field 2 only", "Regular pattern of fields 1 and 2", "Random pattern of fields 1 and 2",
	}[flags>>4&3])
	p.num(in, wide, "bCopyProtect", d.u8(at+4), "")
}

// videoFrame writes a size of the picture. The descriptor of a format that
// has frames of one size each has the fields in another order.
func (p *printer) videoFrame(d desc) {
	const in = 8
	num := func(name string, at int) { p.num(in, wide, name, int(d.u32(at)), "") }
	based := d.u8(2) == 17
	kinds, interval := 25, 21
	if based {
		kinds, interval = 21, 17
	}
	steps := d.u8(kinds)
	end := 26 + 4*steps
	if steps == 0 {
		end = 26 + 12
	}
	if !p.fits(d, end) {
		return
	}
	p.num(in, wide, "bFrameIndex", d.u8(3), "")
	p.hex(in, wide, "bmCapabilities", 2, uint32(d.u8(4)), "")
	if d.u8(4)&1 != 0 {
		p.line(in+2, "Still image supported")
	} else {
		p.line(in+2, "Still image unsupported")
	}
	if d.u8(4)&2 != 0 {
		p.line(in+2, "Fixed frame-rate")
	}
	p.num(in, wide, "wWidth", d.u16(5), "")
	p.num(in, wide, "wHeight", d.u16(7), "")
	num("dwMinBitRate", 9)
	num("dwMaxBitRate", 13)
	if !based {
		num("dwMaxVideoFrameBufferSize", 17)
	}
	num("dwDefaultFrameInterval", interval)
	p.num(in, wide, "bFrameIntervalType", steps, "")
	if based {
		num("dwBytesPerLine", 22)
	}
	if steps == 0 {
		num("dwMinFrameInterval", 26)
		num("dwMaxFrameInterval", 30)
		num("dwFrameIntervalStep", 34)
	}
	for i := range steps {
		num(indexed("dwFrameInterval", 2, i), 26+4*i)
	}
	p.junk(d, end)
}
