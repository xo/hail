package grep

import (
	"bufio"
	"context"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/regex"
)

// run runs grep.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{maxCount: -1, before: -1, after: -1, context: -1, directories: "read", groupSep: "--"}
	operands, res, ok := parseFlags(inv, o)
	if !ok {
		return res
	}
	if o.matcher == 'P' {
		inv.Errorf("Perl matching not supported in a --disable-perl-regexp build")
		return applet.Exit(statusTrouble)
	}
	if !o.hasPatterns {
		if len(operands) == 0 {
			_, _ = io.WriteString(inv.Stderr, "Usage: "+inv.ShortName()+" [OPTION]... PATTERNS [FILE]...\n")
			return inv.Usage(statusTrouble, "")
		}
		o.patterns = strings.Split(operands[0], "\n")
		operands = operands[1:]
	}
	re, err := compile(inv, o)
	if err != nil {
		inv.Errorf("%s", err.Error())
		return applet.Exit(statusTrouble)
	}
	for _, w := range re.Warnings() {
		inv.Errorf("warning: %s", w)
	}
	o.grouped = o.before >= 0 || o.after >= 0 || o.context >= 0
	if o.context < 0 {
		o.context = 0
	}
	if o.before < 0 {
		o.before = o.context
	}
	if o.after < 0 {
		o.after = o.context
	}
	s := &searcher{
		ctx:  ctx,
		inv:  inv,
		o:    o,
		re:   re,
		out:  bufio.NewWriterSize(inv.Stdout, 64*1024),
		utf8: inv.UTF8(),
		eol:  '\n',
	}
	if o.nullData {
		s.eol = 0
	}
	s.setColors()
	if o.maxCount == 0 && o.list != listNonMatching {
		return applet.Exit(statusNoMatch)
	}
	recurse := o.directories == "recurse"
	switch {
	case len(operands) == 0 && recurse:
		s.withName = o.filename == 1
		s.walk(".", "", false)
	case len(operands) == 0:
		s.withName = o.filename == 1
		s.operand("-")
	default:
		s.withName = o.filename == 1 || o.filename == 0 && len(operands) > 1
		for _, name := range operands {
			if s.quit || ctx.Err() != nil {
				break
			}
			s.operand(name)
		}
	}
	if err := s.out.Flush(); err != nil && s.writeErr == nil {
		s.writeErr = err
	}
	if s.writeErr != nil {
		return inv.WriteError(s.writeErr)
	}
	switch {
	case s.trouble && !(o.quiet && s.matched):
		return applet.Exit(statusTrouble)
	case s.matched:
		return applet.Exit(statusMatch)
	}
	return applet.Exit(statusNoMatch)
}

// compile compiles the patterns of o.
func compile(inv *applet.Invocation, o *options) (*regex.Regexp, error) {
	flags := regex.GrepSyntax
	switch o.matcher {
	case 'E':
		flags |= regex.Extended
	case 'F':
		flags |= regex.Fixed
	}
	if o.icase {
		flags |= regex.ICase
	}
	if o.line {
		flags |= regex.Line
	} else if o.word {
		flags |= regex.Word
	}
	if inv.UTF8() {
		flags |= regex.UTF8
	}
	return regex.CompileAll(o.patterns, flags)
}

// operand searches the file operand name.
func (s *searcher) operand(name string) {
	if name == "-" {
		label := s.o.label
		if label == "" {
			label = "(standard input)"
		}
		s.search(label, s.inv.Stdin, -1)
		return
	}
	info, err := s.inv.Stat(name)
	if err != nil {
		s.fileError(name, err)
		return
	}
	switch {
	case info.IsDir():
		switch s.o.directories {
		case "skip":
			return
		case "recurse":
			if s.excludedDir(name) {
				return
			}
			s.walk(name, name, true)
			return
		}
		s.fileError(name, syscall.EISDIR)
		return
	case !info.Mode().IsRegular() && s.o.devices == "skip":
		return
	case s.excluded(name):
		return
	}
	s.file(name, name)
}

// file searches the file at the path p, which it names name.
func (s *searcher) file(p, name string) {
	f, err := s.inv.Open(p)
	if err != nil {
		s.fileError(name, err)
		return
	}
	defer f.Close()
	size := int64(-1)
	if info, err := f.Stat(); err == nil && info.Mode().IsRegular() {
		size = info.Size()
	}
	s.search(name, f, size)
}

// walk searches the files under the directory at the path p. prefix is the
// name of the directory in the names of its files: "" for the working
// directory of grep -r with no file operand.
func (s *searcher) walk(p, prefix string, cmdline bool) {
	if !cmdline && s.excludedDir(p) {
		return
	}
	fsys, name, err := s.inv.Resolve(p)
	if err != nil {
		s.fileError(displayName(p, prefix), err)
		return
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		s.fileError(displayName(p, prefix), err)
		return
	}
	saved := s.withName
	if s.o.filename == 0 {
		s.withName = true
	}
	defer func() { s.withName = saved }()
	for _, e := range entries {
		if s.quit || s.ctx.Err() != nil {
			return
		}
		child := join(p, e.Name())
		shown := join(prefix, e.Name())
		mode := e.Type()
		if mode&fs.ModeSymlink != 0 {
			if !s.o.deref {
				continue
			}
			info, err := s.inv.Stat(child)
			if err != nil {
				s.fileError(shown, err)
				continue
			}
			mode = info.Mode().Type()
		}
		switch {
		case mode.IsDir():
			if s.matchGlob(s.o.excludeDirs, e.Name()) {
				continue
			}
			s.walk(child, shown, false)
		case mode.IsRegular():
			if s.excluded(e.Name()) {
				continue
			}
			s.file(child, shown)
		case s.o.devices == "read":
			if s.excluded(e.Name()) {
				continue
			}
			s.file(child, shown)
		}
	}
}

// displayName returns the name of the directory p in messages.
func displayName(p, prefix string) string {
	if prefix == "" {
		return p
	}
	return prefix
}

// join joins a directory and a name, as fts does: with no doubled "/".
func join(dir, name string) string {
	if dir == "" {
		return name
	}
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// excluded reports whether the rules of --include and --exclude skip the
// file name. The last rule that matches wins. When none matches, the file
// is skipped only if the first rule is an --include.
func (s *searcher) excluded(name string) bool {
	if len(s.o.rules) == 0 {
		return false
	}
	base := baseName(name)
	for i := len(s.o.rules) - 1; i >= 0; i-- {
		r := s.o.rules[i]
		if pattern.Match(r.glob, base, 0) || pattern.Match(r.glob, name, 0) {
			return !r.include
		}
	}
	return s.o.rules[0].include
}

// excludedDir reports whether --exclude-dir skips the directory p.
func (s *searcher) excludedDir(p string) bool {
	return s.matchGlob(s.o.excludeDirs, baseName(p))
}

// matchGlob reports whether name matches one of globs.
func (s *searcher) matchGlob(globs []string, name string) bool {
	for _, g := range globs {
		if t := strings.TrimRight(g, "/"); t != "" {
			g = t
		}
		if pattern.Match(g, name, 0) {
			return true
		}
	}
	return false
}

// baseName returns the last element of p, with no trailing "/".
func baseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// fileError writes the error err of the file name, unless -s is given.
func (s *searcher) fileError(name string, err error) {
	s.trouble = true
	if !s.o.noMessages {
		s.inv.Errorf("%s: %s", name, applet.ErrorText(err))
	}
}
