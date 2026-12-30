package rsync

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

// This file reaches the files of a tree through open directories, so that no
// name and no link of the other side leads out of it. The names come with
// "/" between the elements, and hold no "." and no "..".

// tree is a directory of the user, with the directories below it that are
// open. One goroutine uses it.
type tree struct {
	top vfs.TreeDir
	// name is the path of top as the user wrote it, for messages, and abs
	// the absolute one.
	name, abs string
	// open holds the directories from top down to the last one that was
	// used.
	open []openDir
	// follow says to follow a link to a directory inside the tree.
	follow bool
	// links holds the links to a directory that the user asked to follow,
	// wherever they lead, and inv finds their targets. Only the sender has
	// them.
	links map[string]bool
	inv   *applet.Invocation
}

type openDir struct {
	path string
	dir  vfs.TreeDir
}

// openTree opens the directory p of the invocation.
func openTree(inv *applet.Invocation, p string) (*tree, error) {
	abs := inv.Abs(p)
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	d, err := vfs.OpenDir(fsys, name)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
		// The user names a link to a directory. An open directory does not
		// follow it.
		d, err = openPhysical(inv, p)
	}
	if err != nil {
		return nil, err
	}
	t, ok := vfs.TreeDirOf(d)
	if !ok {
		_ = d.Close()
		return nil, &fs.PathError{Op: "open", Path: p, Err: errors.ErrUnsupported}
	}
	return &tree{top: t, name: p, abs: abs, inv: inv}, nil
}

// openPhysical opens the directory that the path p of the user leads to.
func openPhysical(inv *applet.Invocation, p string) (vfs.Dir, error) {
	real, err := inv.PhysicalPath(p, true)
	if err != nil {
		return nil, err
	}
	fsys, name, err := inv.Resolve(real)
	if err != nil {
		return nil, err
	}
	return vfs.OpenDir(fsys, name)
}

// again returns a tree with the same top for another goroutine. Only the one
// that openTree returned closes the top.
func (t *tree) again() *tree {
	n := *t
	n.open = nil
	return &n
}

// shut closes the directories below the top.
func (t *tree) shut() {
	for _, d := range t.open {
		_ = d.dir.Close()
	}
	t.open = nil
}

// close closes the tree.
func (t *tree) close() {
	if t != nil {
		t.shut()
		_ = t.top.Close()
	}
}

// split returns the directory and the last element of the path p. The
// directory of the top is "".
func split(p string) (dir, base string) {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

// splitEntry takes the path of an entry apart. The path of an absolute source
// of --relative starts with "/", as it does for the reference, which orders
// the list by that name.
func splitEntry(p string) (dir, base string) {
	if strings.LastIndexByte(p, '/') == 0 {
		return "", p
	}
	return split(p)
}

// inTree returns the path below the top for the path p of an entry.
func inTree(p string) string {
	if len(p) > 1 && p[0] == '/' {
		return p[1:]
	}
	return p
}

// join returns the path of the entry name of the directory dir.
func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// maxLinks is the number of links in one path.
const maxLinks = 40

// dir returns the open directory p. "" and "." name the top.
func (t *tree) dir(p string) (vfs.TreeDir, error) {
	if p = inTree(p); p == "" || p == "." {
		return t.top, nil
	}
	n := len(t.open)
	for n > 0 && !within(t.open[n-1].path, p) {
		n--
		_ = t.open[n].dir.Close()
	}
	t.open = t.open[:n]
	at, from := t.top, ""
	if n > 0 {
		at, from = t.open[n-1].dir, t.open[n-1].path
	}
	if from == p {
		return at, nil
	}
	rest := p
	if from != "" {
		rest = p[len(from)+1:]
	}
	for elem := range strings.SplitSeq(rest, "/") {
		from = join(from, elem)
		d, err := t.enter(at, from, elem)
		if err != nil {
			return nil, err
		}
		t.open = append(t.open, openDir{from, d})
		at = d
	}
	return at, nil
}

// enter opens the entry elem of the directory at, which is the path p.
func (t *tree) enter(at vfs.TreeDir, p, elem string) (vfs.TreeDir, error) {
	d, err := at.OpenDir(elem)
	if err != nil && t.links[p] {
		d, err = openPhysical(t.inv, path.Join(t.abs, p))
	}
	if err != nil {
		if t.follow && (errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR)) {
			if d, ok := t.through(p); ok {
				return d, nil
			}
		}
		return nil, err
	}
	td, ok := vfs.TreeDirOf(d)
	if !ok {
		_ = d.Close()
		return nil, &fs.PathError{Op: "open", Path: p, Err: errors.ErrUnsupported}
	}
	return td, nil
}

// through opens the directory that the link p leads to. It walks from the
// top, and reads each link itself, so that it never leaves the tree.
func (t *tree) through(p string) (vfs.TreeDir, bool) {
	todo := strings.Split(p, "/")
	stack := []vfs.TreeDir{t.top}
	drop := func(n int) {
		for len(stack) > n {
			_ = stack[len(stack)-1].Close()
			stack = stack[:len(stack)-1]
		}
	}
	for links := 0; len(todo) > 0; {
		elem := todo[0]
		todo = todo[1:]
		switch elem {
		case "", ".":
			continue
		case "..":
			if len(stack) == 1 {
				return nil, false
			}
			drop(len(stack) - 1)
			continue
		}
		at := stack[len(stack)-1]
		if text, err := at.ReadLink(elem); err == nil {
			if links++; links > maxLinks || path.IsAbs(text) || vfs.IsAbs(text) {
				drop(1)
				return nil, false
			}
			todo = append(strings.Split(text, "/"), todo...)
			continue
		}
		d, err := at.OpenDir(elem)
		if err != nil {
			drop(1)
			return nil, false
		}
		td, ok := vfs.TreeDirOf(d)
		if !ok {
			_ = d.Close()
			drop(1)
			return nil, false
		}
		stack = append(stack, td)
	}
	if len(stack) == 1 {
		return nil, false
	}
	last := stack[len(stack)-1]
	stack = stack[:len(stack)-1]
	drop(1)
	return last, true
}

// at returns the open directory of the path p and its last element.
func (t *tree) at(p string) (vfs.TreeDir, string, error) {
	dir, base := split(inTree(p))
	d, err := t.dir(dir)
	return d, base, err
}

// lstat returns the information of the path p. "." names the top.
func (t *tree) lstat(p string) (*stat, error) {
	if p == "." || p == "" {
		fi, err := t.top.Stat()
		if err != nil {
			return nil, err
		}
		return statOf(fi), nil
	}
	d, base, err := t.at(p)
	if err != nil {
		return nil, err
	}
	fi, err := d.Lstat(base)
	if err != nil {
		return nil, err
	}
	return statOf(fi), nil
}

// readFile returns the text of the small file p, for the rules.
func (t *tree) readFile(p string) (string, error) {
	d, base, err := t.at(p)
	if err != nil {
		return "", err
	}
	fi, err := d.Lstat(base)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	f, err := d.OpenFile(base, vfs.O_RDONLY, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readLimited(f)
}

// maxRules is the largest file of rules.
const maxRules = 16 << 20

func readLimited(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxRules+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxRules {
		return "", errors.New("the file is too large")
	}
	return string(b), nil
}

// The types in the mode of a file on the wire, as stat(2) has them.
const (
	typeMask   = 0o170000
	typeSocket = 0o140000
	typeLink   = 0o120000
	typeFile   = 0o100000
	typeBlock  = 0o060000
	typeDir    = 0o040000
	typeChar   = 0o020000
	typeFifo   = 0o010000
	modeBits   = 0o7777
)

// stat is what the applet needs of a file.
type stat struct {
	mode         uint32
	size         int64
	mtime, atime stamp
	uid, gid     int32
	dev, ino     uint64
	nlink        uint64
	rdev         uint64
	blocks       int64
	fi           fs.FileInfo
}

// stamp is a time in seconds and nanoseconds.
type stamp struct {
	sec  int64
	nsec int32
}

func statOf(fi fs.FileInfo) *stat {
	m := fi.Mode()
	s := &stat{mode: mode.FromFileMode(m), size: fi.Size(), nlink: 1, fi: fi}
	switch {
	case m.IsRegular():
		s.mode |= typeFile
	case m.IsDir():
		s.mode |= typeDir
	case m&fs.ModeSymlink != 0:
		s.mode |= typeLink
	case m&fs.ModeCharDevice != 0:
		s.mode |= typeChar
	case m&fs.ModeDevice != 0:
		s.mode |= typeBlock
	case m&fs.ModeNamedPipe != 0:
		s.mode |= typeFifo
	case m&fs.ModeSocket != 0:
		s.mode |= typeSocket
	}
	t := fi.ModTime()
	s.mtime = stamp{t.Unix(), int32(t.Nanosecond())}
	s.atime = s.mtime
	if st, ok := vfs.StatOf(fi); ok {
		s.uid, s.gid, s.dev, s.ino = int32(st.UID), int32(st.GID), st.Dev, st.Ino
		s.nlink, s.rdev, s.blocks = st.Nlink, st.Rdev, st.Blocks
		s.atime = stamp{st.Atime.Unix(), int32(st.Atime.Nanosecond())}
	}
	return s
}

func (s *stat) kind() uint32 { return s.mode & typeMask }
func (s *stat) isDir() bool  { return s.kind() == typeDir }
func (s *stat) isFile() bool { return s.kind() == typeFile }

// fileMode returns the bits of a mode of the wire as an fs.FileMode with the
// type.
func fileMode(m uint32) fs.FileMode {
	out := mode.ToFileMode(m & modeBits)
	switch m & typeMask {
	case typeDir:
		out |= fs.ModeDir
	case typeLink:
		out |= fs.ModeSymlink
	case typeChar:
		out |= fs.ModeDevice | fs.ModeCharDevice
	case typeBlock:
		out |= fs.ModeDevice
	case typeFifo:
		out |= fs.ModeNamedPipe
	case typeSocket:
		out |= fs.ModeSocket
	}
	return out
}
