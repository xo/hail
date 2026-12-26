package mount

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/vfs"
)

// defaultFstab is the list of the file systems of the host.
const defaultFstab = "/etc/fstab"

// maxFstab is the size of an fstab that mount reads at most, and maxFstabs is
// the number of files in a folder of them.
const (
	maxFstab  = 1 << 24
	maxFstabs = 1024
)

// utabPath is the file where mount of util-linux keeps the options that the
// kernel does not.
const utabPath = "/run/mount/utab"

// fstabEntry is one line of an fstab.
type fstabEntry struct {
	source, target, fstype, options string
}

// swap reports whether the entry is no file system to mount.
func (e *fstabEntry) swap() bool {
	return e.fstype == "swap" || e.target == "none" || e.target == "swap"
}

var errParse = errors.New("failed to parse")

// readFstab reads the fstab of the flag -T, of LIBMOUNT_FSTAB, or of the
// host. A line that it cannot read gives a warning. The file of the host does
// not have to exist.
func (c *caller) readFstab(flag string) ([]fstabEntry, error) {
	p := flag
	if p == "" {
		if p, _ = c.inv.Env.Lookup("LIBMOUNT_FSTAB"); p == "" {
			p = defaultFstab
		}
	}
	c.fstab = p
	names := []string{p}
	if info, err := c.inv.Stat(p); err == nil && info.IsDir() {
		if names, err = c.fstabNames(p); err != nil {
			return nil, errParse
		}
	}
	var list []fstabEntry
	empty := true
	for _, name := range names {
		data, err := readFile(c.inv, name, maxFstab)
		if err != nil {
			if flag == "" && errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, errParse
		}
		empty = empty && data == ""
		got, bad := parseFstab(data)
		for _, n := range bad {
			c.inv.Errorf("%s: parse error at line %d -- ignored", c.show(name), n)
		}
		list = append(list, got...)
	}
	if flag != "" && empty {
		return nil, errParse
	}
	return list, nil
}

// fstabNames returns the files of the folder dir that end in .fstab.
func (c *caller) fstabNames(dir string) ([]string, error) {
	fsys, name, err := c.inv.Resolve(dir)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".fstab") && !strings.HasPrefix(n, ".") && len(names) < maxFstabs {
			names = append(names, n)
		}
	}
	slices.SortFunc(names, compareVersions)
	for i, n := range names {
		names[i] = path.Join(dir, n)
	}
	return names, nil
}

// compareVersions compares two names, and reads a run of digits as a number,
// so that 9.fstab comes before 10.fstab.
func compareVersions(a, b string) int {
	digits := func(s string) string {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return s[:i]
	}
	for x, y := a, b; x != "" && y != ""; {
		dx, dy := digits(x), digits(y)
		if dx != "" && dy != "" {
			nx, ny := strings.TrimLeft(dx, "0"), strings.TrimLeft(dy, "0")
			if len(nx) != len(ny) {
				return len(nx) - len(ny)
			}
			if n := strings.Compare(nx, ny); n != 0 {
				return n
			}
			x, y = x[len(dx):], y[len(dy):]
			continue
		}
		if x[0] != y[0] {
			return int(x[0]) - int(y[0])
		}
		x, y = x[1:], y[1:]
	}
	return strings.Compare(a, b)
}

// parseFstab reads the lines of an fstab. It returns the numbers of the lines
// that hold no entry too.
func parseFstab(data string) (list []fstabEntry, bad []int) {
	n := 0
	for line := range strings.SplitSeq(data, "\n") {
		n++
		f := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' })
		if len(f) == 0 || f[0][0] == '#' {
			continue
		}
		if len(f) < 3 {
			bad = append(bad, n)
			continue
		}
		e := fstabEntry{source: mounts.Unescape(f[0]), target: mounts.Unescape(f[1]), fstype: mounts.Unescape(f[2])}
		if len(f) > 3 && f[3][0] != '#' {
			e.options = mounts.Unescape(f[3])
		}
		if e.target != "/" {
			e.target = strings.TrimRight(e.target, "/")
		}
		list = append(list, e)
	}
	return list, bad
}

// readFile reads the file p, up to limit bytes.
func readFile(inv *applet.Invocation, p string, limit int64) (string, error) {
	f, err := inv.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit))
	return string(b), err
}

// userOptions returns the options of the mount e that mount of util-linux
// wrote down, such as uhelper=udisks2.
func (c *caller) userOptions(e *mounts.Entry) string {
	if !c.utabRead {
		c.utabRead = true
		// Without the file, no mount has such options.
		data, _ := readFile(c.inv, utabPath, maxFstab)
		for line := range strings.SplitSeq(data, "\n") {
			m := make(map[string]string)
			for f := range strings.FieldsSeq(line) {
				if name, value, ok := strings.Cut(f, "="); ok {
					m[name] = mounts.Unescape(value)
				}
			}
			if m["TARGET"] != "" {
				c.utab = append(c.utab, m)
			}
		}
	}
	for _, m := range slices.Backward(c.utab) {
		if m["TARGET"] == e.Target && (m["ROOT"] == "" || m["ROOT"] == e.Root) && (m["SRC"] == "" || m["SRC"] == e.Source) {
			return m["OPTS"]
		}
	}
	return ""
}

// canonical returns the path p with no symbolic link in it, and false when
// a part of it does not exist.
func (c *caller) canonical(p string) (string, bool) {
	s, err := canonicalize(c.inv, p)
	return s, err == nil
}

// isDir reports whether p is a folder.
func (c *caller) isDir(p string) bool {
	info, err := c.inv.Stat(p)
	return err == nil && info.IsDir()
}

// statRdev returns the number of the block device with the information info,
// and false when it is no block device.
func statRdev(info fs.FileInfo) (uint64, bool) {
	st, ok := vfs.StatOf(info)
	if !ok || info.Mode()&fs.ModeDevice == 0 || info.Mode()&fs.ModeCharDevice != 0 {
		return 0, false
	}
	return st.Rdev, true
}
