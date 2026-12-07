package stty

import "github.com/xo/hail/applet"

// kind is the field of the settings that a mode changes.
type kind uint8

const (
	control kind = iota
	input
	output
	local
)

// The marks of a mode.
const (
	// rev marks a mode that takes a "-" before it, to clear it.
	rev = 1 << iota
	// saneOn marks a mode that sane sets. stty without arguments prints
	// "-NAME" when it is clear.
	saneOn
	// saneOff marks a mode that sane clears, or a value of a field that
	// sane does not pick. stty without arguments prints it when it is set.
	saneOff
	// alias marks a second name of a mode, which no listing prints.
	alias
)

// mode is a setting that changes bits of one flag of the settings.
type mode struct {
	name string
	kind kind
	// bits are the bits that the mode sets. mask is the field that holds
	// them, when the mode is one value of a field of several bits, such
	// as cs7.
	bits, mask uint32
	marks      uint8
}

// modes holds the modes in the order in which stty -a prints them.
var modes = [...]mode{
	{"parenb", control, parenb, 0, rev},
	{"parodd", control, parodd, 0, rev},
	{"cmspar", control, cmspar, 0, rev},
	{"cs5", control, cs5, csize, 0},
	{"cs6", control, cs6, csize, 0},
	{"cs7", control, cs7, csize, 0},
	{"cs8", control, cs8, csize, 0},
	{"hupcl", control, hupcl, 0, rev},
	{"hup", control, hupcl, 0, rev | alias},
	{"cstopb", control, cstopb, 0, rev},
	{"cread", control, cread, 0, rev | saneOn},
	{"clocal", control, clocal, 0, rev},
	{"crtscts", control, crtscts, 0, rev},

	{"ignbrk", input, ignbrk, 0, rev | saneOff},
	{"brkint", input, brkint, 0, rev | saneOn},
	{"ignpar", input, ignpar, 0, rev},
	{"parmrk", input, parmrk, 0, rev},
	{"inpck", input, inpck, 0, rev},
	{"istrip", input, istrip, 0, rev},
	{"inlcr", input, inlcr, 0, rev | saneOff},
	{"igncr", input, igncr, 0, rev | saneOff},
	{"icrnl", input, icrnl, 0, rev | saneOn},
	{"ixon", input, ixon, 0, rev},
	{"ixoff", input, ixoff, 0, rev | saneOff},
	{"tandem", input, ixoff, 0, rev | alias},
	{"iuclc", input, iuclc, 0, rev | saneOff},
	{"ixany", input, ixany, 0, rev | saneOff},
	{"imaxbel", input, imaxbel, 0, rev | saneOn},
	{"iutf8", input, iutf8, 0, rev | saneOff},

	{"opost", output, opost, 0, rev | saneOn},
	{"olcuc", output, olcuc, 0, rev | saneOff},
	{"ocrnl", output, ocrnl, 0, rev | saneOff},
	{"onlcr", output, onlcr, 0, rev | saneOn},
	{"onocr", output, onocr, 0, rev | saneOff},
	{"onlret", output, onlret, 0, rev | saneOff},
	{"ofill", output, ofill, 0, rev | saneOff},
	{"ofdel", output, ofdel, 0, rev | saneOff},
	{"nl1", output, nl1, nldly, saneOff},
	{"nl0", output, nl0, nldly, saneOn},
	{"cr3", output, cr3, crdly, saneOff},
	{"cr2", output, cr2, crdly, saneOff},
	{"cr1", output, cr1, crdly, saneOff},
	{"cr0", output, cr0, crdly, saneOn},
	{"tab3", output, tab3, tabdly, saneOff},
	{"tab2", output, tab2, tabdly, saneOff},
	{"tab1", output, tab1, tabdly, saneOff},
	{"tab0", output, tab0, tabdly, saneOn},
	{"bs1", output, bs1, bsdly, saneOff},
	{"bs0", output, bs0, bsdly, saneOn},
	{"vt1", output, vt1, vtdly, saneOff},
	{"vt0", output, vt0, vtdly, saneOn},
	{"ff1", output, ff1, ffdly, saneOff},
	{"ff0", output, ff0, ffdly, saneOn},

	{"isig", local, isig, 0, rev | saneOn},
	{"icanon", local, icanon, 0, rev | saneOn},
	{"iexten", local, iexten, 0, rev | saneOn},
	{"echo", local, echo, 0, rev | saneOn},
	{"echoe", local, echoe, 0, rev | saneOn},
	{"crterase", local, echoe, 0, rev | alias},
	{"echok", local, echok, 0, rev | saneOn},
	{"echonl", local, echonl, 0, rev | saneOff},
	{"noflsh", local, noflsh, 0, rev | saneOff},
	{"xcase", local, xcase, 0, rev | saneOff},
	{"tostop", local, tostop, 0, rev | saneOff},
	{"echoprt", local, echoprt, 0, rev | saneOff},
	{"prterase", local, echoprt, 0, rev | alias},
	{"echoctl", local, echoctl, 0, rev | saneOn},
	{"ctlecho", local, echoctl, 0, rev | alias},
	{"echoke", local, echoke, 0, rev | saneOn},
	{"crtkill", local, echoke, 0, rev | alias},
	{"flusho", local, flusho, 0, rev | saneOff},
	{"extproc", local, extproc, 0, rev | saneOff},
}

// char is a control character that a setting names.
type char struct {
	name  string
	index int
	// def is the value that sane gives it.
	def uint8
}

// chars holds the control characters in the order in which stty prints
// them.
var chars = [...]char{
	{"intr", vintr, 'C' & 0x1f},
	{"quit", vquit, 0x1c},
	{"erase", verase, 0x7f},
	{"kill", vkill, 'U' & 0x1f},
	{"eof", veof, 'D' & 0x1f},
	{"eol", veol, 0},
	{"eol2", veol2, 0},
	{"swtch", vswtc, 0},
	{"start", vstart, 'Q' & 0x1f},
	{"stop", vstop, 'S' & 0x1f},
	{"susp", vsusp, 'Z' & 0x1f},
	{"rprnt", vreprint, 'R' & 0x1f},
	{"werase", vwerase, 'W' & 0x1f},
	{"lnext", vlnext, 'V' & 0x1f},
	{"discard", vdiscard, 'O' & 0x1f},
}

// speeds maps the codes of the speeds in the flags to bits per second.
var speeds = [...]struct {
	code  uint32
	speed uint32
}{
	{b0, 0}, {b50, 50}, {b75, 75}, {b110, 110}, {b134, 134}, {b150, 150},
	{b200, 200}, {b300, 300}, {b600, 600}, {b1200, 1200}, {b1800, 1800},
	{b2400, 2400}, {b4800, 4800}, {b9600, 9600}, {b19200, 19200},
	{b38400, 38400}, {b57600, 57600}, {b115200, 115200}, {b230400, 230400},
	{b460800, 460800}, {b500000, 500000}, {b576000, 576000},
	{b921600, 921600}, {b1000000, 1000000}, {b1152000, 1152000},
	{b1500000, 1500000}, {b2000000, 2000000}, {b2500000, 2500000},
	{b3000000, 3000000}, {b3500000, 3500000}, {b4000000, 4000000},
}

// field returns the flag of t that holds the modes of the kind k.
func field(t *applet.Termios, k kind) *uint32 {
	switch k {
	case control:
		return &t.Cflag
	case input:
		return &t.Iflag
	case output:
		return &t.Oflag
	}
	return &t.Lflag
}

// findMode returns the mode name, or nil.
func findMode(name string) *mode {
	for i := range modes {
		if modes[i].name == name {
			return &modes[i]
		}
	}
	return nil
}

// findChar returns the control character name, or nil.
func findChar(name string) *char {
	for i := range chars {
		if chars[i].name == name {
			return &chars[i]
		}
	}
	return nil
}

// set sets the mode m in t, or clears it when off is true.
func (m *mode) set(t *applet.Termios, off bool) {
	f := field(t, m.kind)
	switch {
	case m.mask != 0:
		*f = *f&^m.mask | m.bits
	case off:
		*f &^= m.bits
	default:
		*f |= m.bits
	}
}

// isSet reports whether the mode m is set in t.
func (m *mode) isSet(t *applet.Termios) bool {
	mask := m.mask
	if mask == 0 {
		mask = m.bits
	}
	return *field(t, m.kind)&mask == m.bits
}

// combo returns the modes that the combination name sets, and the modes
// that "-NAME" sets. A combination that takes no "-" has no second list.
// Some also set control characters, in apply. ok is false when name is not
// a combination.
func combo(name string) (on, off []string, ok bool) {
	switch name {
	case "cooked":
		return cookedModes, rawModes, true
	case "raw":
		return rawModes, cookedModes, true
	case "cbreak":
		return []string{"-icanon"}, []string{"icanon"}, true
	case "evenp", "parity":
		return []string{"parenb", "-parodd", "cs7"}, []string{"-parenb", "cs8"}, true
	case "oddp":
		return []string{"parenb", "parodd", "cs7"}, []string{"-parenb", "cs8"}, true
	case "nl":
		return []string{"-icrnl", "-onlcr"}, []string{"icrnl", "-inlcr", "-igncr", "onlcr", "-ocrnl", "-onlret"}, true
	case "ek":
		return []string{}, nil, true
	case "sane":
		return saneModes, nil, true
	case "crt":
		return []string{"echoe", "echoctl", "echoke"}, nil, true
	case "dec":
		return []string{"echoe", "echoctl", "echoke", "-ixany"}, nil, true
	case "decctlq":
		return []string{"-ixany"}, []string{"ixany"}, true
	case "lcase", "LCASE":
		return []string{"xcase", "iuclc", "olcuc"}, []string{"-xcase", "-iuclc", "-olcuc"}, true
	case "litout":
		return []string{"-parenb", "-istrip", "-opost", "cs8"}, []string{"parenb", "istrip", "opost", "cs7"}, true
	case "pass8":
		return []string{"-parenb", "-istrip", "cs8"}, []string{"parenb", "istrip", "cs7"}, true
	case "tabs":
		return []string{"tab0"}, []string{"tab3"}, true
	}
	return nil, nil, false
}

var (
	cookedModes = []string{"brkint", "ignpar", "istrip", "icrnl", "ixon", "opost", "isig", "icanon"}
	rawModes    = []string{
		"-ignbrk", "-brkint", "-ignpar", "-parmrk", "-inpck", "-istrip", "-inlcr", "-igncr",
		"-icrnl", "-ixon", "-ixoff", "-icanon", "-opost", "-isig", "-iuclc", "-ixany",
		"-imaxbel", "-xcase",
	}
	saneModes = []string{
		"cread", "-ignbrk", "brkint", "-inlcr", "-igncr", "icrnl", "icanon", "iexten", "echo",
		"echoe", "echok", "-echonl", "-noflsh", "-ixoff", "-iutf8", "-iuclc", "-ixany",
		"imaxbel", "-xcase", "-olcuc", "-ocrnl", "opost", "-ofill", "onlcr", "-onocr",
		"-onlret", "nl0", "cr0", "tab0", "bs0", "vt0", "ff0", "isig", "-tostop", "-ofdel",
		"-echoprt", "echoctl", "echoke", "-extproc", "-flusho",
	}
)
