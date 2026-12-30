package terminals

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xo/terminfo"
)

// update writes list.gz again, from the database of this system, which must be
// that of the release of ncurses in the comment of the package:
//
//	go test ./internal/terminals -run TestList -update
var update = flag.Bool("update", false, "write list.gz from the database of this system")

// database is the database that -update reads.
const database = "/usr/share/terminfo"

// listed are the terminals of the list: the ones that a pane of tmux has,
// those of common terminal programs and consoles, and the ones that the
// applets name themselves.
var listed = strings.Fields(`
	alacritty ansi ansi+tabs cons25 contour cygwin dumb foot ghostty
	gnome-256color iterm2 kitty konsole-256color linux mlterm ms-terminal nsterm
	pccon putty-256color rxvt rxvt-256color screen screen-256color
	st-256color tmux tmux-256color tmux-direct vt100 vt102 vt220
	vte-256color wezterm wsvt25 xterm xterm-16color xterm-256color
	xterm-color xterm-direct`)

// TestList checks that the list holds each terminal, whole and once.
func TestList(t *testing.T) {
	if *update {
		writeList(t)
	}
	count := 0
	for range All() {
		count++
	}
	if count != len(listed) {
		t.Errorf("the list holds %d entries, want %d", count, len(listed))
	}
	for _, name := range listed {
		ti := Load(name)
		if ti == nil {
			t.Errorf("%s: the list lacks it", name)
			continue
		}
		if !slices.Contains(ti.Names, name) {
			t.Errorf("%s: got the entry %q", name, ti.Names)
		}
		if name == "dumb" || name == "ansi+tabs" {
			continue
		}
		for _, i := range []int{terminfo.ClearScreen, terminfo.CursorAddress, terminfo.EnterBoldMode} {
			if len(ti.Strings[i]) == 0 {
				t.Errorf("%s: the entry lacks %s", name, terminfo.StringCapNameShort(i))
			}
		}
	}
	for name, want := range map[string]string{"xterm-ghostty": "ghostty", "xterm-kitty": "kitty", "vt100-am": "vt100"} {
		if ti := Load(name); ti == nil || !slices.Contains(ti.Names, want) {
			t.Errorf("%s: got %v, want the entry %s", name, ti, want)
		}
	}
	for _, name := range []string{"", "no-such-terminal", "DEC VT100 (w/advanced video)"} {
		if ti := Load(name); ti != nil {
			t.Errorf("%q: got the entry %q, want none", name, ti.Names)
		}
	}
}

// TestListIsTheSystem compares the list with the database of this system, where
// that has the same entry. It only logs a difference, because another release of
// ncurses can change an entry.
func TestListIsTheSystem(t *testing.T) {
	for _, name := range listed {
		b, err := os.ReadFile(filepath.Join(database, name[:1], name))
		if err != nil {
			continue
		}
		if !bytes.Equal(b, Read(name)) {
			t.Logf("%s: the entry of this system is not that of the list", name)
		}
	}
}

// writeList writes list.gz from the database of this system.
func writeList(t *testing.T) {
	t.Helper()
	var list []byte
	for _, name := range listed {
		b, err := os.ReadFile(filepath.Join(database, name[:1], name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := terminfo.Decode(b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		list = binary.LittleEndian.AppendUint16(list, uint16(len(b)))
		list = append(list, b...)
	}
	var packed bytes.Buffer
	z, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := z.Write(list); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("list.gz", packed.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	data = packed.String()
}
