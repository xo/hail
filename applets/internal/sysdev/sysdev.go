// Package sysdev holds what the applets lspci, lsusb and lsscsi share: the
// reader of the files of sysfs, the lists of the names of devices, and the
// writer that keeps control characters from a terminal.
//
// Everything that these applets read can come from a device, so each read
// has a bound.
package sysdev

import (
	"bufio"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// The bounds of a file and of a folder. A file of sysfs holds at most a page,
// except the binary ones, whose readers give their own bound.
const (
	maxText  = 64 << 10
	maxNames = 1 << 16
)

// Tree reads the files below the folder Root.
type Tree struct {
	Inv *applet.Invocation
	// Root is the folder, such as "/sys". An empty Root is the folder "/".
	Root string
}

// At returns the path of the file name, which starts with a slash.
func (t Tree) At(name string) string {
	return strings.TrimRight(t.Root, "/") + name
}

// Read returns at most limit bytes of the file name.
func (t Tree) Read(name string, limit int) ([]byte, error) {
	f, err := t.Inv.Open(t.At(name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)))
	if len(b) > 0 {
		// The kernel stops in the middle of the configuration space of a
		// device for a user without rights. What it gave is good.
		err = nil
	}
	return b, err
}

// Text returns the first line of the file name, and false when nobody can
// read it.
func (t Tree) Text(name string) (string, bool) {
	b, err := t.Read(name, maxText)
	if err != nil {
		return "", false
	}
	s, _, _ := strings.Cut(string(b), "\n")
	return s, true
}

// Uint returns the number in the file name, in the base base, and false when
// there is none. A number in base 16 can start with 0x.
func (t Tree) Uint(name string, base int) (uint64, bool) {
	s, _ := t.Text(name)
	s = strings.TrimSpace(s)
	if base == 16 {
		s = strings.TrimPrefix(s, "0x")
	}
	n, err := strconv.ParseUint(s, base, 64)
	return n, err == nil
}

// Names returns the names in the folder name, in order.
func (t Tree) Names(name string) ([]string, error) {
	fsys, p, err := t.Inv.Resolve(t.At(name))
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(fsys, p)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, min(len(list), maxNames))
	for _, e := range list[:min(len(list), maxNames)] {
		names = append(names, e.Name())
	}
	return names, nil
}

// Exists reports whether the file name is there, after each symbolic link.
func (t Tree) Exists(name string) bool {
	_, err := t.Inv.Stat(t.At(name))
	return err == nil
}

// Link returns the text of the symbolic link name, or "" when name is not a
// link.
func (t Tree) Link(name string) string {
	fsys, p, err := t.Inv.Resolve(t.At(name))
	if err != nil {
		return ""
	}
	s, err := fs.ReadLink(fsys, p)
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(s, `\`, "/")
}

// LinkName returns the last element of the symbolic link name, or "" when
// the file behind it is not there.
func (t Tree) LinkName(name string) string {
	s := t.Link(name)
	if s == "" || !t.Exists(name) {
		return ""
	}
	return path.Base(s)
}

// Real returns the path of the file name without its symbolic links. It
// follows each link of the path, and stops after 40 links as Linux does.
func (t Tree) Real(name string) string {
	const maxLinks = 40
	done, rest := "", strings.TrimPrefix(path.Clean(t.At(name)), "/")
	top := Tree{Inv: t.Inv}
	for links := 0; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, "/")
		link := top.Link(done + "/" + part)
		if link == "" || links == maxLinks {
			done += "/" + part
			continue
		}
		links++
		if !strings.HasPrefix(link, "/") {
			link = done + "/" + link
		}
		// The parts before the link have no links, so that ".." is the folder
		// above.
		rest = strings.Trim(path.Clean(link)+"/"+rest, "/")
		done = ""
	}
	return done
}

// NewWriter returns a writer to the standard output of inv. On a terminal,
// it writes ? for each control character of what it gets, other than a tab
// and a newline, because a device chooses its own strings (D82).
func NewWriter(inv *applet.Invocation) *bufio.Writer {
	if inv.IsTerminal(1) {
		return bufio.NewWriter(cleaner{inv.Stdout})
	}
	return bufio.NewWriter(inv.Stdout)
}

// cleaner is the writer to a terminal.
type cleaner struct {
	w io.Writer
}

// Write writes p without its control characters.
func (c cleaner) Write(p []byte) (int, error) {
	if _, err := io.WriteString(c.w, Clean(string(p), "\t\n")); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Clean returns s with ? for each control character that is not in keep. It
// looks at bytes: a terminal can read the bytes 0x80 to 0x9f as controls of
// C1, so they stay only as a part of a character of UTF-8 that is no control
// itself.
func Clean(s, keep string) string {
	clean := true
	for i := range len(s) {
		clean = clean && (s[i] >= ' ' && s[i] < 0x7f || strings.IndexByte(keep, s[i]) >= 0)
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		// An invalid byte comes as U+FFFD, and is written as that.
		if (r < ' ' || r >= 0x7f && r < 0xa0) && !strings.ContainsRune(keep, r) {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}
