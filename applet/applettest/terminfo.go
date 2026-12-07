package applettest

import (
	"encoding/binary"
	"io/fs"
	"strconv"
	"testing/fstest"
)

// A case runs in memory, so the harness also puts a small terminfo
// database at /usr/share/terminfo. Its entries hold the names and the
// number of colors of some common terminals, and nothing else, so that an
// applet that asks whether a terminal has colors, as cal of util-linux
// does, answers as on the host. An applet that needs the strings of an
// entry, such as clear, is tested with the database of the host in its
// own tests.

// TerminfoDir is the folder of the terminfo database of a case.
const TerminfoDir = "/usr/share/terminfo"

// terminals holds the entries of the database: the name of each terminal,
// and its number of colors, or -1 when it has none.
var terminals = []struct {
	name   string
	colors int
}{
	{"ansi", 8},
	{"dumb", -1},
	{"linux", 8},
	{"rxvt", 8},
	{"screen", 8},
	{"screen-256color", 256},
	{"tmux-256color", 256},
	{"vt100", -1},
	{"vt220", -1},
	{"xterm", 8},
	{"xterm-256color", 256},
	{"xterm-color", 8},
	{"xterm-mono", -1},
}

// terminfoFS returns the terminfo database of a case.
func terminfoFS() fs.FS {
	m := fstest.MapFS{}
	for _, t := range terminals {
		m[t.name[:1]+"/"+t.name] = &fstest.MapFile{Data: terminfoEntry(t.name, t.colors), Mode: 0o644}
		hex := strconv.FormatInt(int64(t.name[0]), 16)
		m[hex+"/"+t.name] = &fstest.MapFile{Data: terminfoEntry(t.name, t.colors), Mode: 0o644}
	}
	return m
}

// terminfoEntry returns a compiled terminfo entry in the legacy format of
// ncurses, with the name name and the number colors of colors, or no
// colors when it is negative.
func terminfoEntry(name string, colors int) []byte {
	// The number max_colors is the 14th number of an entry.
	const maxColors = 13
	names := name + "|" + name + " (hail test)\x00"
	var b []byte
	for _, n := range []int{0o432, len(names), 0, maxColors + 1, 0, 0} {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(n)))
	}
	b = append(b, names...)
	if len(b)%2 != 0 {
		b = append(b, 0)
	}
	for i := range maxColors + 1 {
		v := -1
		if i == maxColors {
			v = colors
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(v)))
	}
	return b
}
