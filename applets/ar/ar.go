// Package ar is the applet ar, which follows ar of GNU binutils 2.47 (D47,
// D51). It lists, prints, extracts, adds, moves and deletes the members of
// an archive, and writes the symbol table that a linker reads.
//
// It never writes a member outside the folder of the extraction, as ar
// does not (D56): it takes the last part of the name only.
package ar

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/arfile"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Ar is the applet ar.
var Ar = &applet.Command{Name: "ar", Run: run}

// statusNoArchive follows an archive that is missing, for an operation
// that only reads.
const statusNoArchive = 9

// options holds the command line.
type options struct {
	// op is the letter of the operation, or 0.
	op byte
	// pos is 'a' or 'b' when the members go beside the member posName.
	pos     byte
	posName string
	// count is the number of the instance that N chooses, or 0.
	count int

	real       bool
	truncate   bool
	fullPath   bool
	dates      bool
	offsets    bool
	newer      bool
	quietNew   bool
	index      bool
	noIndex    bool
	verbose    bool
	version    bool
	thin       bool
	libdeps    bool
	script     bool
	help       bool
	takesPos   bool
	takesCount bool

	output  string
	archive string
	files   []string
}

// archiver runs one command line.
type archiver struct {
	ctx     context.Context
	inv     *applet.Invocation
	o       *options
	out     *bufio.Writer
	members []*member
	// failed is true after an error that does not end ar at once.
	failed bool
}

// spec returns the flags, for the help.
func spec() applet.Spec {
	letter := func(fs *ox.FlagSet, c, usage string) *ox.FlagSet {
		return fs.Bool("letter-"+c, usage, ox.Short(c), ox.ShortOnly())
	}
	flags := ox.Flags()
	for _, f := range [][2]string{
		{"d", "delete the members FILE"},
		{"m", "move the members FILE to the end, or beside MEMBER with a or b"},
		{"p", "write the members to the standard output"},
		{"q", "add each FILE at the end"},
		{"r", "replace the members FILE, or add them"},
		{"s", "write the symbol table, alone or after another operation"},
		{"t", "list the members"},
		{"x", "extract the members"},
		{"a", "put the members after MEMBER"},
		{"b", "put the members before MEMBER, as i does"},
		{"c", "write no message for a new archive"},
		{"D", "store 0 for the times and the owners, which is the default"},
		{"f", "cut the names to 15 characters"},
		{"N", "use the instance COUNT of a name, with d or x"},
		{"o", "keep the times of the members, with x"},
		{"O", "show the offset of each member, with t"},
		{"P", "compare the whole path of a name"},
		{"S", "write no symbol table"},
		{"u", "replace only the members that are older than FILE, with U"},
		{"U", "store the times, the owners and the modes of the files"},
		{"v", "write what ar does"},
		{"V", "show the version"},
	} {
		flags = letter(flags, f[0], f[1])
	}
	return applet.Spec{
		Usage:    "make, change and extract an archive of files",
		Operands: "[MEMBER] [COUNT] ARCHIVE [FILE]...",
		Flags:    flags.String("output", "extract into the folder DIR", ox.Spec("DIR")),
	}
}

// help writes the help to w.
func help(inv *applet.Invocation, w io.Writer) {
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	c.Stdout = w
	c.Parse(spec())
}

// usage writes the message of a usage error, when there is one, and then
// the help.
func usage(inv *applet.Invocation, format string, args ...any) applet.Result {
	if format != "" {
		fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.Name(), quotestyle.Message(inv, format, args...))
	}
	help(inv, inv.Stderr)
	return applet.Exit(1)
}

// fatal writes a message and ends ar.
func fatal(inv *applet.Invocation, format string, args ...any) applet.Result {
	fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.Name(), quotestyle.Message(inv, format, args...))
	return applet.Exit(1)
}

// run runs ar.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o, res, ok := parse(inv)
	if !ok {
		return res
	}
	a := &archiver{ctx: ctx, inv: inv, o: o, out: bufio.NewWriterSize(inv.Stdout, 32*1024)}
	res = a.run()
	if err := a.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return res
}

// parse reads the command line. The first word holds letters, with "-"
// before them or without it.
func parse(inv *applet.Invocation) (*options, applet.Result, bool) {
	o := &options{}
	args := slices.Clone(inv.Args[1:])
	if len(args) == 0 {
		return nil, usage(inv, ""), false
	}
	if !strings.HasPrefix(args[0], "-") {
		args[0] = "-" + args[0]
	}
	var operands []string
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			operands = append(operands, args[i+1:]...)
			break
		}
		if len(w) < 2 || w[0] != '-' {
			operands = append(operands, w)
			continue
		}
		var used int
		var res applet.Result
		var ok bool
		if w[1] == '-' {
			used, res, ok = o.long(inv, w[2:], args[i+1:])
		} else {
			used, res, ok = o.letters(inv, w[1:], args[i+1:])
		}
		if !ok {
			return nil, res, false
		}
		i += used
	}
	switch {
	case o.help:
		help(inv, inv.Stdout)
		return nil, applet.Exit(0), false
	case o.version:
		inv.WriteVersion()
		return nil, applet.Exit(0), false
	case o.script:
		return nil, fatal(inv, "a script of MRI is not supported"), false
	case o.thin:
		return nil, fatal(inv, "%s", errThin), false
	case o.libdeps:
		return nil, fatal(inv, "the dependencies of a library are not supported"), false
	case o.op == 0 && !o.index:
		return nil, usage(inv, ""), false
	}
	if o.newer && !o.real {
		o.newer = false
		if o.op == 'r' {
			fmt.Fprintf(inv.Stderr, "%s: `u' modifier ignored since `D' is the default (see `U')\n", inv.Name())
		}
	}
	take := func() (string, bool) {
		if len(operands) == 0 {
			return "", false
		}
		s := operands[0]
		operands = operands[1:]
		return s, true
	}
	var ok bool
	if o.takesPos {
		if o.posName, ok = take(); !ok {
			return nil, usage(inv, ""), false
		}
	}
	if o.takesCount {
		if o.op != 'x' && o.op != 'd' {
			return nil, fatal(inv, "`N' is only meaningful with the `x' and `d' options."), false
		}
		s, ok := take()
		if !ok {
			return nil, usage(inv, ""), false
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return nil, fatal(inv, "Value for `N' must be positive."), false
		}
		o.count = n
	}
	if o.archive, ok = take(); !ok {
		return nil, usage(inv, ""), false
	}
	o.files = operands
	return o, applet.Result{}, true
}

// long reads the long option w, with rest the words after it. It returns
// how many words of rest the option took.
func (o *options) long(inv *applet.Invocation, w string, rest []string) (int, applet.Result, bool) {
	name, value, has := strings.Cut(w, "=")
	used := 0
	switch name {
	case "output", "plugin", "target", "record-libdeps":
		if !has {
			if len(rest) == 0 {
				return 0, usage(inv, "option '--%s' requires an argument", name), false
			}
			value, used = rest[0], 1
		}
	case "help", "version", "thin":
		if has {
			return 0, usage(inv, "option '--%s' doesn't allow an argument", name), false
		}
	}
	switch name {
	case "output":
		o.output = value
	case "plugin", "target":
	case "record-libdeps":
		o.libdeps = true
	case "help":
		o.help = true
	case "version":
		o.version = true
	case "thin":
		o.thin = true
	default:
		return 0, usage(inv, "unrecognized option '--%s'", w), false
	}
	return used, applet.Result{}, true
}

// letters reads the word of letters w, with rest the words after it. It
// returns how many words of rest a letter took.
func (o *options) letters(inv *applet.Invocation, w string, rest []string) (int, applet.Result, bool) {
	for i := range len(w) {
		switch c := w[i]; c {
		case 'd', 'm', 'p', 'q', 'r', 't', 'x':
			if o.op != 0 && o.op != c {
				return 0, fatal(inv, "two different operation options specified"), false
			}
			o.op = c
		case 'a':
			o.pos, o.takesPos = 'a', true
		case 'b', 'i':
			o.pos, o.takesPos = 'b', true
		case 'c':
			o.quietNew = true
		case 'D':
			o.real = false
		case 'f':
			o.truncate = true
		case 'h', 'H':
			o.help = true
		case 'l':
			// The text of the dependencies is the rest of the word, or
			// the next word.
			o.libdeps = true
			if i+1 < len(w) {
				return 0, applet.Result{}, true
			}
			if len(rest) == 0 {
				return 0, usage(inv, "option requires an argument -- 'l'"), false
			}
			return 1, applet.Result{}, true
		case 'M':
			o.script = true
		case 'N':
			o.takesCount = true
		case 'o':
			o.dates = true
		case 'O':
			o.offsets = true
		case 'P':
			o.fullPath = true
		case 's':
			o.index = true
		case 'S':
			o.noIndex = true
		case 'T':
			o.thin = true
		case 'u':
			o.newer = true
		case 'U':
			o.real = true
		case 'v':
			o.verbose = true
		case 'V':
			o.version = true
		default:
			return 0, usage(inv, "invalid option -- '%c'", c), false
		}
	}
	return 0, applet.Result{}, true
}

// run runs the operation.
func (a *archiver) run() applet.Result {
	o := a.o
	writes := strings.IndexByte("dmqr", o.op) >= 0 && o.op != 0
	f, err := a.inv.Open(o.archive)
	created := false
	switch {
	case errors.Is(err, fs.ErrNotExist) && writes:
		if !o.quietNew {
			fmt.Fprint(a.inv.Stderr, quotestyle.Message(a.inv, "%s: creating %s\n", a.inv.Name(), o.archive))
		}
		created = true
	case errors.Is(err, fs.ErrNotExist) && o.op == 0:
		return a.fatal("'%s': No such file", o.archive)
	case errors.Is(err, fs.ErrNotExist):
		a.fatal("%s: %s", o.archive, applet.ErrorText(err))
		return applet.Exit(statusNoArchive)
	case err != nil:
		return a.fatal("%s: %s", o.archive, applet.ErrorText(err))
	}
	if !created {
		defer func() { _ = f.Close() }()
		if err := a.read(f); err != nil {
			return a.fatal("%s: %s", o.archive, text(err))
		}
	}
	switch o.op {
	case 't', 'p', 'x':
		res := a.each()
		if res.Status != 0 || !o.index {
			return res
		}
		return a.write(created)
	case 'd':
		a.remove()
	case 'm':
		if res, ok := a.move(); !ok {
			return res
		}
	case 'q', 'r':
		if res, ok := a.add(); !ok {
			return res
		}
	}
	return a.write(created)
}

// fatal writes what the standard output holds and then a message, and
// ends ar.
func (a *archiver) fatal(format string, args ...any) applet.Result {
	_ = a.out.Flush()
	return fatal(a.inv, format, args...)
}

// text returns the text of err: the text of ar for an error of the format,
// and the text of glibc for another.
func text(err error) string {
	for _, e := range []error{arfile.ErrFormat, arfile.ErrMalformed, errThin, errTooLarge} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return applet.ErrorText(err)
}

// read reads the archive f.
func (a *archiver) read(f vfs.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return arfile.ErrFormat
	}
	r, err := readerAt(f)
	if err != nil {
		return err
	}
	a.members, err = readArchive(r, fi.Size())
	return err
}

// key returns the name of the file name as ar compares it.
func (a *archiver) key(name string) string {
	if a.o.fullPath {
		return name
	}
	return lastPart(name)
}

// lastPart returns the text after the last "/" of name.
func lastPart(name string) string {
	return name[strings.LastIndexByte(name, '/')+1:]
}

// each runs p, t or x on the members that the files name, or on all.
func (a *archiver) each() applet.Result {
	act := a.print
	switch a.o.op {
	case 't':
		act = a.list
	case 'x':
		act = a.extract
	}
	all := func(name string, any bool) (bool, applet.Result, bool) {
		found, seen := false, 0
		for _, m := range a.members {
			if a.ctx.Err() != nil {
				return found, applet.Canceled(a.ctx), false
			}
			if !any && m.name != name {
				continue
			}
			seen++
			if !any && seen < a.o.count {
				continue
			}
			found = true
			if res, ok := act(m); !ok {
				return found, res, false
			}
			if !any {
				// A name gives one member, the first or that of N.
				break
			}
		}
		return found, applet.Result{}, true
	}
	if len(a.o.files) == 0 {
		_, res, _ := all("", true)
		return res
	}
	for _, name := range a.o.files {
		found, res, ok := all(a.key(name), false)
		if !ok {
			return res
		}
		if !found {
			_ = a.out.Flush()
			fmt.Fprint(a.inv.Stderr, quotestyle.Message(a.inv, "no entry %s in archive\n", name))
		}
	}
	return applet.Exit(0)
}

// list writes the line of the member m.
func (a *archiver) list(m *member) (applet.Result, bool) {
	if a.o.verbose {
		t := time.Unix(m.date, 0).In(a.inv.Zone())
		fmt.Fprintf(a.out, "%s %d/%d %6d %s ", modeText(m.mode), m.uid, m.gid, m.size, t.Format("Jan _2 15:04 2006"))
	}
	a.out.WriteString(a.shown(m.name))
	if a.o.offsets {
		fmt.Fprintf(a.out, " 0x%x", m.off)
	}
	a.out.WriteByte('\n')
	return applet.Result{}, true
}

// shown returns the name s of a member for the standard output: as GNU ar
// writes it, but on a terminal with no control character.
func (a *archiver) shown(s string) string {
	return quotestyle.Terminal(a.inv, 1, s)
}

// modeText returns the permissions of mode as ls shows them.
func modeText(mode uint32) string {
	b := []byte("---------")
	for i, c := range "rwxrwxrwx" {
		if mode&(1<<(8-i)) != 0 {
			b[i] = byte(c)
		}
	}
	for _, s := range []struct {
		bit        uint32
		i          int
		set, unset byte
	}{{0o4000, 2, 's', 'S'}, {0o2000, 5, 's', 'S'}, {0o1000, 8, 't', 'T'}} {
		if mode&s.bit == 0 {
			continue
		}
		if b[s.i] == 'x' {
			b[s.i] = s.set
		} else {
			b[s.i] = s.unset
		}
	}
	return string(b)
}

// print writes the data of the member m to the standard output.
func (a *archiver) print(m *member) (applet.Result, bool) {
	if m.cut {
		return a.fatal("%s is not a valid archive", a.o.archive), false
	}
	if a.o.verbose {
		fmt.Fprintf(a.out, "\n<%s>\n\n", a.shown(m.name))
	}
	if err := a.copy(a.out, m); err != nil {
		return a.copyFailed(err), false
	}
	return applet.Result{}, true
}

// writeError is an error of the output of a copy.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

// copy copies the data of the member m to w, and stops when the applet is
// canceled.
func (a *archiver) copy(w io.Writer, m *member) error {
	buf := make([]byte, 64*1024)
	for off := int64(0); off < m.size; {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		n, err := m.data.ReadAt(buf[:min(int64(len(buf)), m.size-off)], off)
		if n == 0 {
			return cmpErr(err, io.ErrUnexpectedEOF)
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return &writeError{err}
		}
		off += int64(n)
	}
	return nil
}

// cmpErr returns err, or other when err is nil.
func cmpErr(err, other error) error {
	if err == nil {
		return other
	}
	return err
}

// copyFailed returns the result of a failed copy to the standard output.
func (a *archiver) copyFailed(err error) applet.Result {
	var we *writeError
	switch {
	case a.ctx.Err() != nil:
		return applet.Canceled(a.ctx)
	case errors.As(err, &we):
		return a.inv.WriteError(we.err)
	}
	return a.fatal("%s: %s", a.o.archive, applet.ErrorText(err))
}

// extract writes the member m to a file.
func (a *archiver) extract(m *member) (applet.Result, bool) {
	name := lastPart(m.name)
	if name != m.name {
		_ = a.out.Flush()
		fmt.Fprint(a.inv.Stderr, quotestyle.Message(a.inv, "%s: illegal output pathname for archive member: %s, using '%s' instead\n", a.inv.Name(), m.name, name))
	}
	if m.cut || name == "" || name == "." || name == ".." {
		return a.fatal("%s is not a valid archive", a.o.archive), false
	}
	if a.o.verbose {
		fmt.Fprintf(a.out, "x - %s\n", a.shown(name))
	}
	if a.o.output != "" {
		name = strings.TrimRight(a.o.output, "/") + "/" + name
	}
	fsys, rel, err := a.inv.Resolve(name)
	var f vfs.File
	if err == nil {
		f, err = a.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	}
	if err != nil {
		_ = a.out.Flush()
		fmt.Fprint(a.inv.Stderr, quotestyle.Message(a.inv, "%s: %s\n", name, applet.ErrorText(err)))
		return applet.Exit(1), false
	}
	err = a.copy(f, m)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if a.ctx.Err() != nil {
			return applet.Canceled(a.ctx), false
		}
		return a.fatal("%s: %s", name, applet.ErrorText(err)), false
	}
	// ar gives the file the mode of the member, whatever the umask is. A
	// file system without modes keeps its own.
	_ = vfs.Chmod(fsys, rel, fileMode(m.mode))
	if a.o.dates {
		t := time.Unix(m.date, 0)
		_ = vfs.Chtimes(fsys, rel, t, t, true)
	}
	return applet.Result{}, true
}

// fileMode returns the permissions of a mode of Unix. It leaves out the
// bits setuid, setgid and sticky, so that a member gives no more rights.
func fileMode(mode uint32) fs.FileMode {
	return fs.FileMode(mode & 0o777)
}

// find returns the index of the member name, or of its instance
// a.o.count, or -1.
func (a *archiver) find(name string) int {
	seen := 0
	for i, m := range a.members {
		if m.name != name {
			continue
		}
		if seen++; seen >= a.o.count {
			return i
		}
	}
	return -1
}

// place returns the index where a or b puts a member, or the end.
func (a *archiver) place() int {
	if a.o.pos != 0 {
		for i, m := range a.members {
			if m.name != a.key(a.o.posName) {
				continue
			}
			if a.o.pos == 'a' {
				return i + 1
			}
			return i
		}
	}
	return len(a.members)
}

// remove deletes the members that the files name.
func (a *archiver) remove() {
	for _, name := range a.o.files {
		i := a.find(a.key(name))
		if i < 0 {
			if a.o.verbose {
				fmt.Fprintf(a.out, "No member named `%s'\n", a.shown(name))
			}
			continue
		}
		if a.o.verbose {
			fmt.Fprintf(a.out, "d - %s\n", a.shown(name))
		}
		a.members = slices.Delete(a.members, i, i+1)
	}
}

// move moves the members that the files name.
func (a *archiver) move() (applet.Result, bool) {
	for _, name := range a.o.files {
		i := a.find(a.key(name))
		if i < 0 {
			return a.fatal("no entry %s in archive %s!", name, a.o.archive), false
		}
		m := a.members[i]
		a.members = slices.Delete(a.members, i, i+1)
		a.members = slices.Insert(a.members, a.place(), m)
		if a.o.verbose {
			fmt.Fprintf(a.out, "m - %s\n", a.shown(name))
		}
	}
	return applet.Result{}, true
}

// add adds the files, or replaces their members with r.
func (a *archiver) add() (applet.Result, bool) {
	for _, name := range a.o.files {
		if a.ctx.Err() != nil {
			return applet.Canceled(a.ctx), false
		}
		fi, err := a.inv.Stat(name)
		if err != nil {
			return a.fatal("%s: %s", name, applet.ErrorText(err)), false
		}
		if !fi.Mode().IsRegular() {
			if fi.IsDir() {
				return a.fatal("%s: error reading %s: %s", a.o.archive, name, applet.ErrorText(syscall.EISDIR)), false
			}
			return a.fatal("%s: %s is not a regular file", a.o.archive, name), false
		}
		m := a.newMember(name, fi)
		i := -1
		if a.o.op == 'r' {
			i = a.find(m.name)
		}
		if i < 0 {
			a.members = slices.Insert(a.members, a.place(), m)
			if a.o.verbose {
				fmt.Fprintf(a.out, "a - %s\n", a.shown(name))
			}
			continue
		}
		if a.o.newer && fi.ModTime().Unix() <= a.members[i].date {
			continue
		}
		if a.o.pos == 0 || a.members[i].name == a.key(a.o.posName) {
			a.members[i] = m
		} else {
			a.members = slices.Delete(a.members, i, i+1)
			a.members = slices.Insert(a.members, a.place(), m)
		}
		if a.o.verbose {
			fmt.Fprintf(a.out, "r - %s\n", a.shown(name))
		}
	}
	return applet.Result{}, true
}

// newMember returns the member for the file name, which fi describes.
func (a *archiver) newMember(name string, fi fs.FileInfo) *member {
	m := &member{name: a.key(name), file: name, size: fi.Size(), mode: 0o644}
	if a.o.truncate && len(m.name) > maxShort {
		m.name = m.name[:maxShort]
	}
	if a.o.real {
		m.date = fi.ModTime().Unix()
		m.mode = 0o100000 | mode.FromFileMode(fi.Mode())
		if st, ok := vfs.StatOf(fi); ok {
			m.uid, m.gid = st.UID, st.GID
		}
	}
	return m
}

// open gives the data of the member m, for writeArchive.
func (a *archiver) open(m *member) (io.ReaderAt, func(), error) {
	if err := a.ctx.Err(); err != nil {
		return nil, nil, err
	}
	if m.file == "" {
		return m.data, func() {}, nil
	}
	f, err := a.inv.Open(m.file)
	if err != nil {
		return nil, nil, &readError{m, err}
	}
	r, err := readerAt(f)
	if err != nil {
		_ = f.Close()
		return nil, nil, &readError{m, err}
	}
	return r, func() { _ = f.Close() }, nil
}

// write writes the archive to a new file beside it, and then copies that
// file over the archive, as ar does. The archive keeps its owner, its mode
// and its links, and an error before the copy leaves it as it was.
func (a *archiver) write(created bool) applet.Result {
	for _, m := range a.members {
		if m.cut {
			return a.fatal("%s is not a valid archive", a.o.archive)
		}
	}
	tmp, f, done, err := a.temp()
	if err != nil {
		return a.fatal("%s: %s", a.o.archive, applet.ErrorText(err))
	}
	defer done()
	defer func() {
		// Windows removes only a file that is closed. This runs after src
		// closes, and a second Close of f does nothing.
		_ = f.Close()
		if fsys, rel, err := a.inv.Resolve(tmp); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}()
	var date int64
	if a.o.real {
		date = a.inv.Now().Unix()
	}
	if err := writeArchive(f, a.members, !a.o.noIndex, date, a.open); err != nil {
		var re *readError
		switch {
		case a.ctx.Err() != nil:
			return applet.Canceled(a.ctx)
		case errors.As(err, &re):
			return a.fatal("%s: error reading %s: %s", a.o.archive, re.m.file, applet.ErrorText(re.err))
		}
		return a.fatal("%s: %s", a.o.archive, text(err))
	}
	if err := f.Close(); err != nil {
		return a.fatal("%s: %s", a.o.archive, applet.ErrorText(err))
	}
	src, err := a.inv.Open(tmp)
	if err != nil {
		return a.fatal("%s: %s", a.o.archive, applet.ErrorText(err))
	}
	defer func() { _ = src.Close() }()
	// The copy cuts the old archive first. A signal in the middle of the copy
	// must leave the new file, which is then the only whole archive.
	done()
	flag := vfs.O_WRONLY | vfs.O_TRUNC
	if created {
		flag |= vfs.O_CREATE
	}
	dst, err := a.inv.OpenFile(a.o.archive, flag, 0o666)
	if err == nil {
		_, err = io.Copy(dst, src)
		if cerr := dst.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return a.fatal("unable to copy file '%s'; reason: %s", a.o.archive, applet.ErrorText(err))
	}
	return applet.Exit(0)
}

// temp makes a new file in the folder of the archive. done is that of
// [applet.Invocation.OpenUnfinished].
func (a *archiver) temp() (name string, f vfs.File, done func(), err error) {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	for range 100 {
		b := []byte("stXXXXXX")
		for i := 2; i < len(b); i++ {
			b[i] = letters[rand.IntN(len(letters))]
		}
		name = path.Join(path.Dir(a.o.archive), string(b))
		f, done, err = a.inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil {
			return name, f, done, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, nil, err
}
