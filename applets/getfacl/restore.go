package getfacl

import (
	"bufio"
	"context"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// maxPath is the longest name of a file for -P, as PATH_MAX of Linux.
const maxPath = 4096

// record is the part of a file of --restore about one file.
type record struct {
	path    string
	hasPath bool
	// uid and gid are the owner and the group, or -1.
	uid, gid int
	// flags holds the special bits.
	flags fs.FileMode
	cmds  []command
	// start is the number of lines before the record, and commented is true
	// when the record has a comment.
	start     int
	commented bool
	// line is the line of an error, or 0 for an error in the comments.
	line int
}

// comments reads the comments at the start of a record, with the empty lines
// before them and after them. It returns false for a comment that it knows and
// that is wrong or comes twice.
func (s *setter) comments(l *lines, r *record) (ok bool, err error) {
	r.start = l.n
	seen := make(map[string]bool)
	for {
		line, err := l.next()
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		trimmed := strings.TrimLeft(line, space)
		if trimmed == "" {
			continue
		}
		text, comment := strings.CutPrefix(trimmed, "#")
		if !comment {
			l.back(line)
			return true, nil
		}
		r.commented = true
		key, value, found := strings.Cut(strings.TrimLeft(text, " \t"), ":")
		if !found {
			continue
		}
		if value != "" && isSpace(value[0]) {
			value = value[1:]
		}
		switch key {
		case "file":
			r.path, r.hasPath = unescape(value), true
		case "owner":
			if id, ok := s.names.id(vfs.ACLUser, unescape(value)); ok {
				r.uid = int(id)
			}
		case "group":
			if id, ok := s.names.id(vfs.ACLGroup, unescape(value)); ok {
				r.gid = int(id)
			}
		case "flags":
			var ok bool
			if r.flags, ok = parseFlags(value); !ok {
				return false, nil
			}
		default:
			continue
		}
		if seen[key] {
			return false, nil
		}
		seen[key] = true
	}
}

// parseFlags returns the special bits in s, such as s-t.
func parseFlags(s string) (fs.FileMode, bool) {
	if len(s) != len(flagBits) {
		return 0, false
	}
	var mode fs.FileMode
	for i, f := range flagBits {
		switch s[i] {
		case f.letter:
			mode |= f.bit
		case '-':
		default:
			return 0, false
		}
	}
	return mode, true
}

// entries reads the entries of a record, up to an empty line.
func (s *setter) entries(l *lines, r *record) (ok bool, err error) {
	p := &parser{names: s.names, prefix: true}
	var cmds []command
	for {
		line, err := l.next()
		if err != nil && err != io.EOF {
			return false, err
		}
		if err == io.EOF || strings.TrimLeft(line, space) == "" {
			break
		}
		c, empty, ok := p.parseLine(line)
		if !ok {
			r.line = l.n
			return false, nil
		}
		if !empty {
			cmds = append(cmds, c)
		}
	}
	r.cmds = append(r.cmds, command{act: clearACL}, command{act: clearACL, kind: vfs.DefaultACL})
	r.cmds = append(r.cmds, cmds...)
	return true, nil
}

// restoreFile sets what the file p says, which getfacl -R wrote. The status is
// that of an error that ends the run, or 0.
//
// The file can name any file that the user can change. A name can be absolute,
// go through "..", and go through a symbolic link unless -P is set. The
// reference takes such a name, and so does hail.
func (s *setter) restoreFile(ctx context.Context, p string) (status int) {
	in, shown := s.inv.Stdin, "standard input"
	if p != "-" {
		f, err := s.inv.Open(p)
		if err != nil {
			fileError(s.inv, s.ttyErr, p, err)
			return 2
		}
		defer f.Close()
		in, shown = f, p
	}
	if in == nil {
		return 0
	}
	l := &lines{r: bufio.NewReader(in)}
	for ctx.Err() == nil {
		r := record{uid: -1, gid: -1}
		ok, err := s.comments(l, &r)
		if ok && err == nil {
			switch {
			case r.hasPath:
			case !r.commented:
				// This is the end, or an entry that belongs to no file.
				// The reference ends here in both cases, without a message.
				return 0
			case p == "-":
				s.failed = true
				s.inv.Errorf("No filename found in line %d of standard input, aborting", r.start)
				return 1
			default:
				s.failed = true
				s.inv.Errorf("%s: No filename found in line %d, aborting", s.message(p), r.start)
				return 1
			}
			ok, err = s.entries(l, &r)
		}
		switch {
		case err != nil:
			s.fail(shown, err)
			return 1
		case !ok && p == "-":
			s.failed = true
			s.inv.Errorf(invalidArgument)
			return 1
		case !ok && r.line > 0:
			s.failed = true
			s.inv.Errorf("%s: %s in line %d", s.message(shown), invalidArgument, r.line)
			return 1
		case !ok:
			s.failed = true
			s.inv.Errorf("%s: %s", s.message(shown), invalidArgument)
			return 1
		}
		s.warn()
		s.restoreRecord(&r)
	}
	return 1
}

// warn writes the warning of the reference about a file of --restore, once for
// a run.
func (s *setter) warn() {
	if s.warned || s.follow == walk.Physical {
		return
	}
	s.warned = true
	_, _ = io.WriteString(s.inv.Stderr, "Warning: option --restore=file is unsafe without option -P (--physical) as it traverses symbolic links in pathnames\n")
}

// restoreRecord sets what r says about one file.
func (s *setter) restoreRecord(r *record) {
	f, done, err := s.find(r.path)
	if err != nil {
		if err, ok := err.(*lookupError); ok {
			s.failed = true
			_ = s.out.Flush()
			s.inv.Errorf("lookup of directory %s without following symlinks: %s", s.message(err.dir), errText(err.err))
			return
		}
		s.fail(r.path, err)
		return
	}
	defer done()
	if !s.change(f, r.cmds) || s.test {
		return
	}
	special := f.info.Mode() & specialBits
	st, ok := vfs.StatOf(f.info)
	if ok && int(st.UID) == r.uid {
		r.uid = -1
	}
	if ok && int(st.GID) == r.gid {
		r.gid = -1
	}
	chowned := r.uid >= 0 || r.gid >= 0
	if chowned {
		if err := f.chown(r.uid, r.gid); err != nil {
			s.failed = true
			_ = s.out.Flush()
			s.inv.Errorf("%s: Cannot change owner/group: %s", s.message(r.path), errText(err))
		}
	}
	// A change of the owner clears these bits.
	if special == r.flags && !chowned {
		return
	}
	// change left the file with the rights of the entries.
	mode := apply([2]vfs.ACL{}, r.cmds, f.info.IsDir(), s.mask)[vfs.AccessACL].Mode()
	if err := f.chmod(mode | r.flags); err != nil {
		s.failed = true
		_ = s.out.Flush()
		s.inv.Errorf("%s: Cannot change mode: %s", s.message(r.path), errText(err))
	}
}

// lookupError is the error of a directory in a name of --restore with -P.
type lookupError struct {
	dir string
	err error
}

// Error returns the text of the error.
func (e *lookupError) Error() string { return e.dir + ": " + e.err.Error() }

// Unwrap returns the error of the lookup.
func (e *lookupError) Unwrap() error { return e.err }

// find finds the file p of a record. done closes what it opened. With -P, it
// opens each directory in p from the one before it, and refuses a symbolic
// link, so that a record cannot use a link to change a file elsewhere.
func (s *setter) find(p string) (f *file, done func(), err error) {
	done = func() {}
	// A slash at the end asks for a directory. The reference follows a link
	// before such a slash, and hail refuses it.
	name := strings.TrimRight(p, "/")
	dir, last := splitLast(name)
	if s.follow != walk.Physical || dir == "" && name != "" && name == p {
		f, err = openFile(s.inv, p, s.follow == walk.Physical)
		return f, done, err
	}
	switch last {
	case "":
		dir, last = "/", "."
	case "..":
		dir, last = name, "."
	}
	if dir == "" {
		dir = "."
	}
	if len(p) >= maxPath {
		return nil, done, &lookupError{dir, syscall.ENAMETOOLONG}
	}
	d, err := walk.OpenPhysical(s.inv, dir)
	if err != nil {
		return nil, done, &lookupError{dir, err}
	}
	done = func() { d.Close() }
	var info fs.FileInfo
	if last == "." {
		info, err = d.Stat()
	} else {
		info, err = d.Lstat(last)
	}
	switch {
	case err != nil:
	case info.Mode()&fs.ModeSymlink != 0:
		err = syscall.ELOOP
	case name != p && !info.IsDir():
		err = syscall.ENOTDIR
	default:
		f, err = inDir(d, p, last, info)
	}
	if err != nil {
		done()
		return nil, func() {}, err
	}
	return f, done, nil
}

// splitLast splits the path p into its directory, with the slash at its
// end, and its last element. A path that ends in a slash is all directory.
func splitLast(p string) (dir, last string) {
	i := strings.LastIndexByte(p, '/')
	return p[:i+1], p[i+1:]
}
