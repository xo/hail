package icdiff

import (
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// readFile returns the bytes of the file name.
func readFile(inv *applet.Invocation, name string) ([]byte, error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// exists reports whether the file name is there, after its links.
func exists(inv *applet.Invocation, name string) bool {
	_, err := inv.Stat(name)
	return err == nil
}

// isDir reports whether the file name is a directory, after its links.
func isDir(inv *applet.Invocation, name string) bool {
	fi, err := inv.Stat(name)
	return err == nil && fi.IsDir()
}

// listDir returns the names in the directory name, sorted.
func listDir(inv *applet.Invocation, name string) ([]string, error) {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for k, e := range entries {
		names[k] = e.Name()
	}
	slices.Sort(names)
	return names, nil
}

// join joins the directory dir and the name name, as icdiff joins them: a
// slash goes between them unless dir ends with one.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// chunkSize is the size of the blocks in which icdiff decodes a file. The
// place of an error in its message counts from the start of the block, and
// of the bytes that the block before it left (W133).
const chunkSize = 8192

// decodeError is a file that is not valid UTF-8, with the place of the
// error as icdiff gives it.
type decodeError struct {
	reason     string
	start, end int
}

// decode returns the text of the bytes data, as icdiff reads them in
// blocks, or the first error of UTF-8.
func decode(data []byte) (string, *decodeError) {
	var pending []byte
	for off := 0; off < len(data); off += chunkSize {
		in := append(pending, data[off:min(off+chunkSize, len(data))]...)
		n, err := check(in, false)
		if err != nil {
			return "", err
		}
		pending = slices.Clone(in[n:])
	}
	if len(pending) > 0 {
		if _, err := check(pending, true); err != nil {
			return "", err
		}
	}
	return string(data), nil
}

// check finds the first error of UTF-8 in the bytes in. Without final, a
// character cut at the end is not an error, and check returns the length
// of the bytes before it.
func check(in []byte, final bool) (int, *decodeError) {
	for i := 0; i < len(in); {
		b := in[i]
		if b < 0x80 {
			i++
			continue
		}
		var need int
		lo, hi := byte(0x80), byte(0xbf)
		switch {
		case b >= 0xc2 && b <= 0xdf:
			need = 1
		case b == 0xe0:
			need, lo = 2, 0xa0
		case b == 0xed:
			need, hi = 2, 0x9f
		case b >= 0xe1 && b <= 0xef:
			need = 2
		case b == 0xf0:
			need, lo = 3, 0x90
		case b == 0xf4:
			need, hi = 3, 0x8f
		case b >= 0xf1 && b <= 0xf3:
			need = 3
		default:
			return 0, &decodeError{"invalid start byte", i, i + 1}
		}
		for k := 1; k <= need; k++ {
			if i+k >= len(in) {
				if !final {
					return i, nil
				}
				return 0, &decodeError{"unexpected end of data", i, len(in)}
			}
			c := in[i+k]
			if k > 1 {
				lo, hi = 0x80, 0xbf
			}
			if c < lo || c > hi {
				return 0, &decodeError{"invalid continuation byte", i, i + k}
			}
		}
		i += need + 1
	}
	return len(in), nil
}

// splitLines splits the text s after each line end: a newline, a carriage
// return, or both. Each line keeps its end.
func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\n':
			lines = append(lines, s[start:i+1])
			start = i + 1
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			lines = append(lines, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// expandTabs turns each tab of the line s into the tab characters that
// reach the next stop, as icdiff shows a tab: a space that a change can
// color. A NUL of the line becomes a space (W133). A size of 0 or less
// removes the tabs.
func expandTabs(s string, size int) []rune {
	var out []rune
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			if size > 0 {
				n := size - col%size
				for range n {
					out = append(out, '\t')
				}
				col += n
			}
		case '\r', '\n':
			out = append(out, r)
			col = 0
		case 0:
			out = append(out, ' ')
			col++
		default:
			out = append(out, r)
			col++
		}
	}
	return out
}

// fileMode returns the mode of fi as the command ls shows it, and as an
// octal number with the type of the file, as in "-rw-r--r-- (100644)".
func fileMode(fi fs.FileInfo) string {
	m := fi.Mode()
	var typ byte = '-'
	var bits uint32 = 0o100000
	switch {
	case m&fs.ModeDir != 0:
		typ, bits = 'd', 0o040000
	case m&fs.ModeSymlink != 0:
		typ, bits = 'l', 0o120000
	case m&fs.ModeNamedPipe != 0:
		typ, bits = 'p', 0o010000
	case m&fs.ModeSocket != 0:
		typ, bits = 's', 0o140000
	case m&fs.ModeCharDevice != 0:
		typ, bits = 'c', 0o020000
	case m&fs.ModeDevice != 0:
		typ, bits = 'b', 0o060000
	}
	perm := uint32(m.Perm())
	bits |= perm
	b := []byte{typ}
	const rwx = "rwxrwxrwx"
	for k := range 9 {
		c := byte('-')
		if perm&(1<<(8-k)) != 0 {
			c = rwx[k]
		}
		b = append(b, c)
	}
	special := func(set bool, at int, on, off byte) {
		if !set {
			return
		}
		if b[at] == '-' {
			b[at] = off
		} else {
			b[at] = on
		}
	}
	special(m&fs.ModeSetuid != 0, 3, 's', 'S')
	special(m&fs.ModeSetgid != 0, 6, 's', 'S')
	special(m&fs.ModeSticky != 0, 9, 't', 'T')
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return fmt.Sprintf("%s (%s)", b, strconv.FormatUint(uint64(bits), 8))
}
