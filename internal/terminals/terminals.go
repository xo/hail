// Package terminals holds the terminfo entries of common terminals, for a
// system with no database of terminals, or with a database that lacks the
// terminal: Windows, FreeBSD, NetBSD, a bare container and a web page. The
// applets and the port of tmux read it after the database of the system.
//
// The entries come from the database of ncurses 6.6, which is under the
// license of ncurses in LICENSE.ncurses. They are compiled entries, as term(5)
// describes them, with every capability. The test of this package writes
// list.gz with -update.
package terminals

import (
	"compress/gzip"
	_ "embed" // for list.gz
	"encoding/binary"
	"io"
	"iter"
	"slices"
	"strings"

	"github.com/xo/terminfo"
)

// data holds the entries, packed by gzip. Each entry has its length before it,
// as two bytes with the low byte first.
//
//go:embed list.gz
var data string

// maxList is the largest size of the list that All unpacks.
const maxList = 1 << 20

// All returns the entries, in the order of their names. It unpacks the list at
// each call, so that the start of a program pays nothing for it.
func All() iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		z, err := gzip.NewReader(strings.NewReader(data))
		if err != nil {
			return
		}
		list, err := io.ReadAll(io.LimitReader(z, maxList))
		if err != nil {
			return
		}
		for len(list) >= 2 {
			n := int(binary.LittleEndian.Uint16(list))
			list = list[2:]
			if n > len(list) || !yield(list[:n:n]) {
				return
			}
			list = list[n:]
		}
	}
}

// Read returns the compiled entry of the terminal name, or nil when the list
// lacks it. The name can be any name of the entry, but not the description at
// its end. Kitty and Ghostty give their own entries the names xterm-kitty and
// xterm-ghostty, which ncurses does not use.
func Read(name string) []byte {
	switch name {
	case "xterm-ghostty":
		name = "ghostty"
	case "xterm-kitty":
		name = "kitty"
	}
	for entry := range All() {
		if slices.Contains(names(entry), name) {
			return entry
		}
	}
	return nil
}

// Load returns the entry of the terminal name, or nil when the list lacks it.
// Each call returns an entry of its own, which the caller can change.
func Load(name string) *terminfo.Terminfo {
	entry := Read(name)
	if entry == nil {
		return nil
	}
	ti, err := terminfo.Decode(entry)
	if err != nil {
		return nil
	}
	return ti
}

// headerSize is the size of the header of an entry. Its second number is the
// size of the names, which follow it.
const headerSize = 12

// names returns the names of a compiled entry, without the description.
func names(entry []byte) []string {
	if len(entry) < headerSize {
		return nil
	}
	size := int(binary.LittleEndian.Uint16(entry[2:]))
	if size == 0 || headerSize+size > len(entry) {
		return nil
	}
	list := strings.Split(string(entry[headerSize:headerSize+size-1]), "|")
	if len(list) > 1 {
		list = list[:len(list)-1]
	}
	return list
}
