// Package find is the applet find, which follows find of GNU findutils
// (D47, D51).
//
// find walks the trees of its starting points and evaluates an expression
// for each file. -exec, -execdir, -ok and -okdir run programs through the
// runner of the invocation (D48). The walk takes the entries of a
// directory sorted by name, where GNU find takes them in the order of the
// directory.
package find

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Find is the applet find.
var Find = &applet.Command{Name: "find", Run: run}

// The ways of following symbolic links.
const (
	followNever = iota
	followArgs
	followAll
)

// finder holds the state of one run of find.
type finder struct {
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer
	now time.Time
	loc *time.Location

	follow   int
	maxDepth int
	minDepth int
	depth    bool
	xdev     bool
	dayStart bool
	regex    string
	// files0 is the file of -files0-from, which names the starting
	// points.
	files0    string
	files0Set bool
	// zone loads a time zone by its name, for the dates of -newerXt.
	zone func(string) *time.Location
	// mounts maps a device to the type of its file system, for -fstype.
	mounts map[uint64]string

	expr node
	// needStat is set when a primary needs more of a file than readdir
	// gives. Without it, the walk takes the kind of each entry from
	// readdir and calls no lstat, as GNU find does.
	needStat bool
	// status is 1 after an error.
	status int
	// quit ends the walk, for -quit.
	quit bool
	// errOut writes to the error output, for -fprint /dev/stderr.
	errOut *bufio.Writer
	// batches are the commands of -exec ... +.
	batches  []*batch
	files    []io.Closer
	writeErr error
}

// run runs find.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 1 && (args[0] == "--help" || args[0] == "--version") {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "search for files in trees of directories",
			Operands: "[-H] [-L] [-P] [-D DEBUG] [-Olevel] [STARTING-POINT...] [EXPRESSION]",
		})
		return res
	}
	f := &finder{
		ctx: ctx, inv: inv, now: inv.Now(), maxDepth: -1, regex: "emacs",
		out: bufio.NewWriterSize(inv.Stdout, 64*1024),
	}
	f.loc = inv.Zone()
	f.zone = func(name string) *time.Location {
		return inv.LoadZone(name, true)
	}
	defer f.closeFiles()
	// The options before the starting points.
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			args = args[1:]
			break
		}
		if len(a) < 2 || a[0] != '-' || !isOptionWord(a) {
			break
		}
		switch {
		case a == "-H":
			f.follow = followArgs
		case a == "-L":
			f.follow = followAll
		case a == "-P":
			f.follow = followNever
		case a == "-D":
			if len(args) < 2 {
				inv.Errorf("Missing argument after the -D option.")
				return applet.Exit(1)
			}
			args = args[1:]
			for _, w := range strings.Split(args[0], ",") {
				if !slices.Contains(debugWords, w) {
					inv.Errorf("Ignoring unrecognised debug flag %s", inv.Quote(w))
				}
			}
		case a == "-O":
			inv.Errorf("The -O option must be immediately followed by a decimal integer")
			return applet.Exit(1)
		case strings.HasPrefix(a, "-O"):
			if a[2] < '0' || a[2] > '9' {
				inv.Errorf("Please specify a decimal number immediately after -O")
				return applet.Exit(1)
			}
		default:
			// -HL and such.
			for _, c := range a[1:] {
				switch c {
				case 'H':
					f.follow = followArgs
				case 'L':
					f.follow = followAll
				case 'P':
					f.follow = followNever
				}
			}
		}
		args = args[1:]
	}
	var paths []string
	for len(args) > 0 {
		a := args[0]
		if a == "(" || a == "!" || len(a) > 1 && a[0] == '-' {
			break
		}
		paths = append(paths, a)
		args = args[1:]
	}
	// GNU find warns by default when its standard input is a terminal.
	p := &parser{f: f, args: args, warn: inv.IsTerminal(0)}
	expr, err := p.parse()
	if err != nil {
		inv.Errorf("%s", err.Error())
		return applet.Exit(1)
	}
	if f.files0Set {
		if len(paths) > 0 {
			inv.Errorf("extra operand %s", inv.Quote(paths[0]))
			inv.Errorf("file operands cannot be combined with -files0-from")
			return applet.Exit(1)
		}
		if f.files0 == "-" && p.usesOk {
			inv.Errorf("when -ok or -okdir is in use, the option -files0-from cannot also read from standard input")
			return applet.Exit(1)
		}
	}
	if !p.hasAction {
		if expr == nil {
			expr = &printNode{f: f, end: "\n"}
		} else {
			expr = &andNode{l: expr, r: &printNode{f: f, end: "\n"}}
		}
	}
	f.expr = expr
	switch {
	case f.files0Set:
		if !f.startList() {
			return applet.Exit(1)
		}
	case len(paths) == 0:
		paths = []string{"."}
	}
	for _, path := range paths {
		if f.quit || ctx.Err() != nil {
			break
		}
		f.start(path)
	}
	for _, b := range f.batches {
		b.flush()
	}
	if err := f.out.Flush(); err != nil && f.writeErr == nil {
		f.writeErr = err
	}
	if f.writeErr != nil {
		return inv.WriteError(f.writeErr)
	}
	return applet.Exit(f.status)
}

// debugWords holds the words that -D takes. hail has nothing to show for
// them.
var debugWords = []string{"exec", "opt", "rates", "search", "stat", "time", "tree", "all", "help"}

// startList walks the starting points that the file of -files0-from
// names, each ended by a NUL. It returns false when the file cannot be
// read.
func (f *finder) startList() bool {
	var r io.Reader = f.inv.Stdin
	if f.files0 != "-" {
		file, err := f.inv.Open(f.files0)
		if err != nil {
			f.inv.Errorf("cannot open %s for reading: %s", f.inv.Quote(f.files0), applet.ErrorText(err))
			return false
		}
		defer file.Close()
		r = file
	}
	br := bufio.NewReader(r)
	for n := 1; !f.quit && f.ctx.Err() == nil; n++ {
		name, err := br.ReadString(0)
		if err != nil && !errors.Is(err, io.EOF) {
			f.flushOut()
			f.inv.Errorf("%s: read error: %s", f.inv.Quote(f.files0), applet.ErrorText(err))
			return false
		}
		if name == "" && err != nil {
			break
		}
		name = strings.TrimSuffix(name, "\x00")
		if name == "" {
			f.status = 1
			f.flushOut()
			f.inv.Errorf("%s:%d: invalid zero-length file name", f.inv.Quote(f.files0), n)
		} else {
			f.start(name)
		}
		if err != nil {
			break
		}
	}
	return true
}

// fsType returns the type of the file system that holds e, from the
// mounts of /proc/self/mountinfo, or "unknown".
func (f *finder) fsType(e *entry) string {
	if f.mounts == nil {
		f.mounts = make(map[uint64]string)
		if file, err := f.inv.Open("/proc/self/mountinfo"); err == nil {
			data, _ := io.ReadAll(io.LimitReader(file, 16<<20))
			_ = file.Close()
			for _, line := range strings.Split(string(data), "\n") {
				dev, typ, ok := mountLine(line)
				if ok {
					// GNU find takes the last mount of a device.
					f.mounts[dev] = typ
				}
			}
		}
	}
	if st, ok := vfs.StatOf(e.info); ok {
		if typ, ok := f.mounts[st.Dev]; ok {
			return typ
		}
	}
	return "unknown"
}

// mountLine returns the device and the type of the file system of a line
// of /proc/self/mountinfo, with the device in the form of st_dev on Linux.
func mountLine(line string) (uint64, string, bool) {
	fields := strings.Fields(line)
	for i, v := range fields {
		if v != "-" || i < 6 || i+1 >= len(fields) {
			continue
		}
		maj, mnr, ok := strings.Cut(fields[2], ":")
		if !ok {
			return 0, "", false
		}
		a, err1 := strconv.ParseUint(maj, 10, 32)
		b, err2 := strconv.ParseUint(mnr, 10, 32)
		if err1 != nil || err2 != nil {
			return 0, "", false
		}
		dev := a<<8&0xfff00 | a<<32&^0xfffffffffff | b&0xff | b<<12&^0xfffff
		return dev, fields[i+1], true
	}
	return 0, "", false
}

// isOptionWord reports whether a is a word of the options -H, -L, -P, -D
// and -O, which come before the starting points.
func isOptionWord(a string) bool {
	if a == "-D" || strings.HasPrefix(a, "-O") {
		return true
	}
	return strings.Trim(a[1:], "HLP") == ""
}

// closeFiles closes the files of -fprint and its kin.
func (f *finder) closeFiles() {
	for _, c := range f.files {
		_ = c.Close()
	}
}

// fail writes an error about the file name, and sets the status.
func (f *finder) fail(name string, err error) {
	f.status = 1
	f.flushOut()
	f.inv.Errorf("%s: %s", f.inv.Quote(name), applet.ErrorText(err))
}

// flushOut flushes the standard output, before a message or a program.
func (f *finder) flushOut() {
	if err := f.out.Flush(); err != nil && f.writeErr == nil {
		f.writeErr = err
		f.quit = true
	}
}

// entry is one file of the walk.
type entry struct {
	// path is the name of the file as find writes it, and start is the
	// starting point that holds it.
	path, start string
	depth       int
	// info is the information of the file, from Lstat or from Stat when
	// links are followed. linfo is from Lstat.
	info, linfo fs.FileInfo
	// err is the error of Stat of a link that does not resolve.
	broken bool
	// prune stops the walk below a directory.
	prune bool
	// failed is true after a test that ended with an error, which find
	// wrote. The rest of the expression is not evaluated for the file.
	failed bool
}

// stat returns the details of the file e.
func (e *entry) stat() *vfs.FileStat {
	st, ok := vfs.StatOf(e.info)
	if !ok {
		return &vfs.FileStat{Mtime: e.info.ModTime(), Atime: e.info.ModTime(), Ctime: e.info.ModTime(), Nlink: 1}
	}
	return st
}

// start walks the starting point path.
func (f *finder) start(path string) {
	follow := f.follow != followNever
	e, err := f.entry(path, path, 0, follow)
	if err != nil {
		f.fail(path, err)
		return
	}
	var dev uint64
	if st, ok := vfs.StatOf(e.info); ok {
		dev = st.Dev
	}
	f.visit(e, dev, nil)
}

// entry returns the entry of the file at path.
func (f *finder) entry(path, start string, depth int, follow bool) (*entry, error) {
	linfo, err := f.inv.Lstat(path)
	if err != nil {
		return nil, err
	}
	e := &entry{path: path, start: start, depth: depth, info: linfo, linfo: linfo}
	if follow && linfo.Mode()&fs.ModeSymlink != 0 {
		info, err := f.inv.Stat(path)
		switch {
		case errors.Is(err, syscall.ELOOP):
			return nil, syscall.ELOOP
		case err != nil:
			e.broken = true
		default:
			e.info = info
		}
	}
	return e, nil
}

// visit evaluates the expression for e and walks below it. ancestors
// holds the directories above e, to find loops with -L.
func (f *finder) visit(e *entry, dev uint64, ancestors []fs.FileInfo) {
	if f.quit || f.ctx.Err() != nil {
		return
	}
	isDir := e.info.IsDir()
	if isDir && slices.ContainsFunc(ancestors, func(a fs.FileInfo) bool { return sameFile(a, e.info) }) {
		f.status = 1
		f.flushOut()
		f.inv.Errorf("File system loop detected; the following directory is part of the cycle: %s", f.inv.Quote(e.path))
		return
	}
	if !f.depth || !isDir {
		if e.depth >= f.minDepth {
			f.expr.eval(e)
		}
	}
	descend := isDir && !e.prune && !f.quit && (f.maxDepth < 0 || e.depth < f.maxDepth)
	if descend && f.xdev {
		if st, ok := vfs.StatOf(e.info); ok && st.Dev != dev {
			descend = false
		}
	}
	if descend {
		f.walkDir(e, dev, append(ancestors, e.info))
	}
	if f.depth && isDir && !f.quit && e.depth >= f.minDepth {
		f.expr.eval(e)
	}
}

// walkDir visits the entries of the directory e.
func (f *finder) walkDir(e *entry, dev uint64, ancestors []fs.FileInfo) {
	fsys, name, err := f.inv.Resolve(e.path)
	if err != nil {
		f.fail(e.path, err)
		return
	}
	// Without a primary that needs it, -L or -xdev, the kind that readdir
	// gives is enough.
	typeOnly := !f.needStat && f.follow != followAll && !f.xdev
	// Otherwise the walk calls lstat in the open directory, as fstatat(2)
	// does, which is faster than lstat of the whole path. A directory
	// that find reaches through a link, and a file system that cannot
	// open a directory, take lstat of the path.
	var dir vfs.Dir
	if !typeOnly {
		if d, err := vfs.OpenDir(fsys, name); err == nil {
			dir = d
			defer d.Close()
		}
	}
	var entries []fs.DirEntry
	if dir != nil {
		entries, err = dir.ReadDir()
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	} else {
		entries, err = fs.ReadDir(fsys, name)
	}
	if err != nil {
		f.fail(e.path, err)
		return
	}
	for _, de := range entries {
		if f.quit || f.ctx.Err() != nil {
			return
		}
		child := join(e.path, de.Name())
		if typeOnly {
			info := &typeInfo{name: de.Name(), mode: de.Type()}
			f.visit(&entry{path: child, start: e.start, depth: e.depth + 1, info: info, linfo: info}, dev, ancestors)
			continue
		}
		var ce *entry
		if dir != nil {
			ce, err = f.entryIn(de, child, e.start, e.depth+1, f.follow == followAll)
		} else {
			ce, err = f.entry(child, e.start, e.depth+1, f.follow == followAll)
		}
		if err != nil {
			f.fail(child, err)
			continue
		}
		f.visit(ce, dev, ancestors)
	}
}

// entryIn returns the entry of the file at path, whose entry in its open
// directory is de.
func (f *finder) entryIn(de fs.DirEntry, path, start string, depth int, follow bool) (*entry, error) {
	linfo, err := de.Info()
	if err != nil {
		return nil, applet.Unwrap(err)
	}
	e := &entry{path: path, start: start, depth: depth, info: linfo, linfo: linfo}
	if follow && linfo.Mode()&fs.ModeSymlink != 0 {
		info, err := f.inv.Stat(path)
		switch {
		case errors.Is(err, syscall.ELOOP):
			return nil, syscall.ELOOP
		case err != nil:
			e.broken = true
		default:
			e.info = info
		}
	}
	return e, nil
}

// typeInfo is the information of a file that readdir gives: its name and
// its kind. The walk uses it when no primary needs more.
type typeInfo struct {
	name string
	mode fs.FileMode
}

// Name returns the name of the file.
func (i *typeInfo) Name() string { return i.name }

// Size returns 0: readdir does not give the size.
func (i *typeInfo) Size() int64 { return 0 }

// Mode returns the kind of the file, without permission bits.
func (i *typeInfo) Mode() fs.FileMode { return i.mode }

// ModTime returns the zero time: readdir does not give the time.
func (i *typeInfo) ModTime() time.Time { return time.Time{} }

// IsDir reports whether the file is a directory.
func (i *typeInfo) IsDir() bool { return i.mode.IsDir() }

// Sys returns nil.
func (i *typeInfo) Sys() any { return nil }

// sameFile reports whether a and b describe one file.
func sameFile(a, b fs.FileInfo) bool {
	return vfs.SameFile(a, b)
}

// join joins a directory and a name with one "/".
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// baseName returns the name of the file at path, as %f gives it.
func baseName(path string) string {
	t := strings.TrimRight(path, "/")
	if t == "" {
		return "/"
	}
	if i := strings.LastIndexByte(t, '/'); i >= 0 {
		return t[i+1:]
	}
	return t
}

// dirName returns the directory of path, as %h gives it.
func dirName(path string) string {
	t := strings.TrimRight(path, "/")
	i := strings.LastIndexByte(t, '/')
	switch {
	case t == "":
		return "/"
	case i < 0:
		return "."
	case i == 0:
		return "/"
	}
	return t[:i]
}
