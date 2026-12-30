package getfacl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// Setfacl is the applet setfacl.
var Setfacl = &applet.Command{Name: "setfacl", Run: runSet}

// The lines of a usage error, as the reference writes them.
const (
	setSynopsis      = "Usage: setfacl [-bkndRLP] { -m|-M|-x|-X ... } file ..."
	setSynopsisPOSIX = "Usage: setfacl [-bknd] {-m|-M|-x|-X ... } file ..."
	setHint          = "Try `setfacl --help' for more information."
)

// setter holds the options and the state of one run of setfacl. The options
// stay from one group of files to the next.
type setter struct {
	inv    *applet.Invocation
	out    *bufio.Writer
	names  *names
	ttyOut bool
	ttyErr bool

	cmds    []command
	dflt    bool
	mask    maskMode
	recurse bool
	follow  walk.Follow
	test    bool
	posix   bool
	restore []string

	// lastValue is the value of the last flag with one.
	lastValue string
	// told is true after a message about the value of a flag.
	told bool
	// warned is true after the warning about links in a file of --restore.
	warned bool
	failed bool
}

// runSet runs setfacl.
//
// A group of options works on the files after it, and another group with files
// can follow. So runSet reads the options up to a file, works on the files,
// and goes on with the next option. An error in a later option leaves the
// changes of the earlier groups.
func runSet(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &setter{
		inv: inv, out: bufio.NewWriter(inv.Stdout), names: newNames(inv, false), follow: walk.CommandLine,
		ttyOut: inv.IsTerminal(1), ttyErr: inv.IsTerminal(2),
	}
	_, s.posix = inv.Env.Lookup("POSIXLY_CORRECT")
	res := s.run(ctx)
	if err := s.out.Flush(); err != nil && res.Status == 0 {
		return inv.WriteError(err)
	}
	return res
}

// run reads the options and works on the files.
func (s *setter) run(ctx context.Context) applet.Result {
	// Without an argument, the reference does nothing and gives no message.
	for args := s.inv.Args[1:]; len(args) > 0; {
		// getopt of the reference is silent, so the message of Parse goes
		// away and only the usage stays.
		sub := *s.inv
		sub.Stderr = io.Discard
		sub.Args = append([]string{s.inv.Args[0]}, args...)
		ops, res, ok := sub.Parse(s.spec())
		switch {
		case !ok && res.Status == 0:
			return res
		case s.told:
			return applet.Exit(2)
		case !ok:
			return s.usage()
		}
		if len(s.restore) > 0 {
			if len(ops) > 0 || len(s.cmds) > 0 || s.dflt || s.recurse || s.mask != maskAuto || s.follow == walk.Logical {
				return s.usage()
			}
			for _, p := range s.restore {
				if status := s.restoreFile(ctx, p); status != 0 {
					return applet.Exit(status)
				}
			}
			return s.result(ctx)
		}
		if len(ops) == 0 || len(s.cmds) == 0 {
			return s.usage()
		}
		var files []string
		files, args = s.split(args, ops)
		for _, p := range files {
			if p == "-" {
				if err := readNames(s.inv.Stdin, func(p string) error { return s.operand(ctx, p) }); err != nil && ctx.Err() == nil {
					s.fail("standard input", err)
				}
			} else {
				_ = s.operand(ctx, p)
			}
			if ctx.Err() != nil {
				return applet.Exit(1)
			}
		}
		s.cmds = nil
	}
	return s.result(ctx)
}

// split returns the files at the start of ops, the operands that the parse of
// args gave, and the arguments after them. The next option ends the files, and
// after the argument -- each argument is a file.
func (s *setter) split(args, ops []string) (files, rest []string) {
	if at := len(args) - len(ops); at > 0 && args[at-1] == "--" {
		value := at > 1 && s.lastValue == "--" && len(args[at-2]) > 1 && args[at-2] != "--"
		if !value {
			return ops, nil
		}
	}
	i := slices.IndexFunc(ops, func(a string) bool { return len(a) > 1 && a[0] == '-' })
	switch {
	case i < 0:
		return ops, nil
	case ops[i] == "--":
		return append(slices.Clone(ops[:i]), ops[i+1:]...), nil
	}
	return ops[:i], ops[i:]
}

// result returns the result of the run.
func (s *setter) result(ctx context.Context) applet.Result {
	if s.failed || ctx.Err() != nil {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// usage writes the lines of a usage error.
func (s *setter) usage() applet.Result {
	_ = s.out.Flush()
	synopsis := setSynopsis
	if s.posix {
		synopsis = setSynopsisPOSIX
	}
	fmt.Fprintf(s.inv.Stderr, "%s\n%s\n", synopsis, setHint)
	return applet.Exit(2)
}

// spec returns the options of setfacl.
func (s *setter) spec() applet.Spec {
	// acl returns the hook of a flag whose value add reads.
	acl := func(letter string, add func(text string, letter string) bool) ox.Option {
		return ox.Default(func(_ *ox.Context, v string) error {
			s.lastValue = v
			if !add(v, letter) {
				s.told = true
				return &applet.Stop{Status: 2}
			}
			return nil
		})
	}
	strip := func(*ox.Context) {
		s.cmds = append(s.cmds, command{act: stripACL}, command{act: clearACL, kind: vfs.DefaultACL})
	}
	flags := ox.Flags().
		Var("modify", "set the entries of ACL, such as u:NAME:rx, and keep the others", ox.HookT, acl("m", s.text), ox.Short("m"), ox.Spec("ACL")).
		Var("modify-file", "set the entries in FILE, or in the standard input for -", ox.HookT, acl("m", s.file), ox.Short("M"), ox.Spec("FILE")).
		Var("remove", "remove the entries of ACL, such as u:NAME", ox.HookT, acl("x", s.text), ox.Short("x"), ox.Spec("ACL")).
		Var("remove-file", "remove the entries in FILE, or in the standard input for -", ox.HookT, acl("x", s.file), ox.Short("X"), ox.Spec("FILE")).
		Hook("remove-all", "remove every named entry, the mask and the default ACL", strip, ox.Short("b")).
		Hook("remove-default", "remove the default ACL", func(*ox.Context) {
			s.cmds = append(s.cmds, command{act: clearACL, kind: vfs.DefaultACL})
		}, ox.Short("k")).
		Var("set", "replace the ACL with the entries of ACL", ox.HookT, acl("s", s.text), ox.Spec("ACL")).
		Var("set-file", "replace the ACL with the entries in FILE, or in the standard input for -", ox.HookT, acl("s", s.file), ox.Spec("FILE")).
		Hook("mask", "compute the mask, even when an entry sets it", func(*ox.Context) { s.mask = maskAlways }).
		Hook("no-mask", "do not compute the mask", func(*ox.Context) { s.mask = maskKeep }, ox.Short("n")).
		Bool("default", "work on the default ACL", ox.Bind(&s.dflt), ox.Short("d")).
		Bool("test", "change nothing, and show the ACLs that would result", ox.Bind(&s.test))
	if !s.posix {
		flags = flags.
			Bool("recursive", "change the files in each directory too", ox.Bind(&s.recurse), ox.Short("R")).
			Hook("logical", "follow each symbolic link", func(*ox.Context) { s.follow = walk.Logical }, ox.Short("L")).
			Hook("physical", "refuse a symbolic link on the command line, or in a name of --restore", func(*ox.Context) { s.follow = walk.Physical }, ox.Short("P")).
			Var("restore", "set the owners, the flags and the ACLs in FILE, which getfacl -R wrote", ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
				s.lastValue = v
				s.restore = append(s.restore, v)
				return nil
			}), ox.Spec("FILE"))
	}
	return applet.Spec{
		Usage:         "change the access control lists of files",
		Operands:      "FILE...",
		Status:        2,
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "v",
		Flags:         flags,
	}
}

// parser returns a parser for the entries of the flag letter.
func (s *setter) parser(letter string) *parser {
	p := &parser{names: s.names, prefix: !s.posix && !s.dflt, remove: letter == "x", rights: letter == "x" && s.posix}
	if s.dflt {
		p.kind = vfs.DefaultACL
	}
	return p
}

// text adds the entries of the ACL in text, the value of the flag letter. It
// returns false after a message.
func (s *setter) text(text, letter string) bool {
	cmds, at, ok := s.parser(letter).parseACL(text)
	switch {
	case ok:
		s.add(cmds, letter)
	case at == 0:
		s.inv.Errorf("Option -%s incomplete", letter)
	default:
		s.inv.Errorf("Option -%s: %s near character %d", letter, invalidArgument, at)
	}
	return ok
}

// invalidArgument is the text of the error number EINVAL.
const invalidArgument = "Invalid argument"

// add adds the commands of the flag letter.
func (s *setter) add(cmds []command, letter string) {
	if letter == "s" {
		for _, kind := range []vfs.ACLKind{vfs.AccessACL, vfs.DefaultACL} {
			if slices.ContainsFunc(cmds, func(c command) bool { return c.kind == kind }) {
				s.cmds = append(s.cmds, command{act: clearACL, kind: kind})
			}
		}
	}
	s.cmds = append(s.cmds, cmds...)
}

// file adds the entries in the file p, the value of the flag letter. It
// returns false after a message.
func (s *setter) file(p, letter string) bool {
	in, shown := s.inv.Stdin, "standard input"
	if p != "-" {
		f, err := s.inv.Open(p)
		if err != nil {
			fileError(s.inv, s.ttyErr, p, err)
			return false
		}
		defer f.Close()
		in, shown = f, "file "+s.message(p)
	}
	if in == nil {
		return true
	}
	parse := s.parser(letter)
	var cmds []command
	r := &lines{r: bufio.NewReader(in)}
	for {
		line, err := r.next()
		if err == io.EOF {
			break
		}
		if err == nil {
			c, empty, ok := parse.parseLine(line)
			if ok && !empty {
				cmds = append(cmds, c)
			}
			if ok {
				continue
			}
			err = errEntry
		}
		s.inv.Errorf("%s in line %d of %s", errText(err), r.n, shown)
		return false
	}
	s.add(cmds, letter)
	return true
}

// errEntry is the error of a line that holds no entry.
var errEntry = errors.New("invalid argument")

// message returns the name p for a message. A terminal gets no control
// character of it.
func (s *setter) message(p string) string {
	if s.ttyErr {
		return printable(p, pathEscapes, true)
	}
	return p
}

// maxLine is the longest line of a file with entries.
const maxLine = 1 << 20

// errLong is the error of a line that is longer than maxLine.
var errLong = errors.New("the line is too long")

// lines reads the lines of a file with entries.
type lines struct {
	r *bufio.Reader
	// n is the number of lines so far.
	n int
	// held is a line that back gave back.
	held   string
	isHeld bool
}

// next returns the next line, without the line feed at its end. At the end of
// the file, the error is [io.EOF].
func (l *lines) next() (string, error) {
	if l.isHeld {
		l.isHeld = false
		l.n++
		return l.held, nil
	}
	var buf []byte
	for {
		part, err := l.r.ReadSlice('\n')
		if len(buf)+len(part) > maxLine {
			return "", errLong
		}
		buf = append(buf, part...)
		switch {
		case err == bufio.ErrBufferFull:
			continue
		case err == io.EOF && len(buf) > 0:
		case err != nil:
			return "", err
		}
		l.n++
		return strings.TrimSuffix(string(buf), "\n"), nil
	}
}

// back gives the last line back, for the next call of next.
func (l *lines) back(line string) {
	l.held, l.isHeld = line, true
	l.n--
}

// fail writes the error err of the file p, and sets the status to 1.
func (s *setter) fail(p string, err error) {
	s.failed = true
	_ = s.out.Flush()
	fileError(s.inv, s.ttyErr, p, err)
}

// operand changes the file p, and with -R the files under it. The error is
// that of the context.
func (s *setter) operand(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w := &walk.AttrWalk{Inv: s.inv, Follow: s.follow, SkipLinks: true, Fail: s.fail, Visit: func(e walk.AttrFile) error {
		f, err := inTree(s.inv, e)
		if err != nil {
			s.fail(e.Path, err)
			return nil
		}
		s.change(f, s.cmds)
		return nil
	}}
	var d vfs.Dir
	var info fs.FileInfo
	if s.recurse {
		var err error
		if d, info, err = w.Open(p); err != nil {
			s.fail(p, err)
			return nil
		}
	}
	if d != nil {
		defer d.Close()
	}
	f, err := openFile(s.inv, p, s.follow == walk.Physical)
	if err != nil {
		s.fail(p, err)
		return nil
	}
	s.change(f, s.cmds)
	if d == nil {
		return nil
	}
	return w.Walk(ctx, p, d, info)
}

// aclNames are the names of the two ACLs in a message.
var aclNames = [2]string{vfs.AccessACL: "access", vfs.DefaultACL: "default"}

// change makes the changes cmds to the ACLs of f. It returns false after an
// error.
func (s *setter) change(f *file, cmds []command) bool {
	var old [2]vfs.ACL
	for kind := range old {
		var err error
		if old[kind], err = f.get(vfs.ACLKind(kind)); err != nil {
			s.fail(f.path, err)
			return false
		}
	}
	acls := apply(old, cmds, f.info.IsDir(), s.mask)
	for kind, a := range acls {
		at := a.Check()
		if at < 0 || kind == int(vfs.DefaultACL) && len(a) == 0 {
			continue
		}
		s.failed = true
		_ = s.out.Flush()
		s.inv.Errorf("%s: Malformed %s ACL `%s': Missing or wrong entry at entry %d", s.message(f.path), aclNames[kind], s.names.aclText(a, "", false, s.ttyErr), at+1)
		return false
	}
	if s.recurse && !f.info.IsDir() {
		// The default ACL is for the directories of the tree.
		acls[vfs.DefaultACL] = old[vfs.DefaultACL]
	}
	if s.test {
		text := [2]string{"*", "*"}
		for kind, a := range acls {
			if !slices.Equal(a, old[kind]) {
				prefix := ""
				if kind == int(vfs.DefaultACL) {
					prefix = "d:"
				}
				text[kind] = s.names.aclText(a, prefix, true, s.ttyOut)
			}
		}
		fmt.Fprintf(s.out, "%s: %s,%s\n", printable(f.path, pathEscapes, s.ttyOut), text[vfs.AccessACL], text[vfs.DefaultACL])
		return true
	}
	for kind, a := range acls {
		if slices.Equal(a, old[kind]) {
			continue
		}
		if kind == int(vfs.DefaultACL) && !f.info.IsDir() {
			s.failed = true
			_ = s.out.Flush()
			s.inv.Errorf("%s: Only directories can have default ACLs", s.message(f.path))
			return false
		}
		if err := f.set(vfs.ACLKind(kind), a); err != nil {
			s.fail(f.path, err)
			return false
		}
	}
	return true
}
