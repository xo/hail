package find

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/cfloat"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// node is a node of the expression.
type node interface {
	eval(e *entry) bool
}

// After a test that failed, no node evaluates what follows, so that no action
// runs on a file that the expression did not decide.

// andNode is l -a r.
type andNode struct{ l, r node }

func (n *andNode) eval(e *entry) bool { return n.l.eval(e) && !e.failed && n.r.eval(e) }

// orNode is l -o r.
type orNode struct{ l, r node }

func (n *orNode) eval(e *entry) bool { return n.l.eval(e) || !e.failed && n.r.eval(e) }

// listNode is l , r.
type listNode struct{ l, r node }

func (n *listNode) eval(e *entry) bool {
	n.l.eval(e)
	return !e.failed && n.r.eval(e)
}

// notNode is ! x.
type notNode struct{ x node }

func (n *notNode) eval(e *entry) bool { return !n.x.eval(e) }

// funcNode is a test or an action.
type funcNode func(e *entry) bool

func (n funcNode) eval(e *entry) bool { return n(e) }

// parser reads the expression.
type parser struct {
	f         *finder
	args      []string
	i         int
	hasAction bool
	// prev is the last word read, for messages.
	prev string
	// warn is true for the warnings of -warn, and first is the first word
	// of the expression that is not an option, for the warning about a
	// global option after it.
	warn  bool
	first string
	// last is the last primary, for the message about a word after it.
	last string
	// usesOk is true when -ok or -okdir reads the standard input.
	usesOk bool
}

// warnf writes a warning, when the warnings are on.
func (p *parser) warnf(format string, args ...any) {
	if p.warn {
		p.f.inv.Errorf("warning: "+format, args...)
	}
}

// errorf returns an error with the message of find.
func errorf(format string, args ...any) error {
	return errors.New(fmt.Sprintf(format, args...))
}

// parse reads the whole expression. It returns nil for an empty one.
func (p *parser) parse() (node, error) {
	if p.i >= len(p.args) {
		return nil, nil
	}
	n, err := p.list()
	if err != nil {
		return nil, err
	}
	if p.i < len(p.args) {
		if p.args[p.i] == ")" {
			return nil, errorf("you have too many ')'")
		}
		return nil, errorf("unexpected extra predicate '%s'", p.args[p.i])
	}
	return n, nil
}

// peek returns the next word, or "".
func (p *parser) peek() string {
	if p.i < len(p.args) {
		return p.args[p.i]
	}
	return ""
}

// binary checks that a binary operator has an expression after it.
func (p *parser) binary(op string) error {
	if p.i >= len(p.args) {
		return errorf("expected an expression after '%s'", op)
	}
	switch p.args[p.i] {
	case ")", "-o", "-or", "-a", "-and", ",":
		return errorf("invalid expression; you have used a binary operator '%s' with nothing before it.", p.args[p.i])
	}
	return nil
}

// list reads x , y.
func (p *parser) list() (node, error) {
	l, err := p.or()
	if err != nil {
		return nil, err
	}
	for p.peek() == "," {
		p.i++
		if err := p.binary(","); err != nil {
			return nil, err
		}
		r, err := p.or()
		if err != nil {
			return nil, err
		}
		l = &listNode{l: l, r: r}
	}
	return l, nil
}

// or reads x -o y.
func (p *parser) or() (node, error) {
	l, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.peek() == "-o" || p.peek() == "-or" {
		op := p.args[p.i]
		p.i++
		if err := p.binary(op); err != nil {
			return nil, err
		}
		r, err := p.and()
		if err != nil {
			return nil, err
		}
		l = &orNode{l: l, r: r}
	}
	return l, nil
}

// and reads x -a y, and x y.
func (p *parser) and() (node, error) {
	l, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		switch w := p.peek(); w {
		case "", ")", "-o", "-or", ",":
			return l, nil
		case "-a", "-and":
			p.i++
			if err := p.binary(w); err != nil {
				return nil, err
			}
		}
		r, err := p.unary()
		if err != nil {
			return nil, err
		}
		l = &andNode{l: l, r: r}
	}
}

// unary reads ! x, ( x ) and the primaries.
func (p *parser) unary() (node, error) {
	w := p.peek()
	switch w {
	case "!", "-not":
		p.note(w)
		p.i++
		if p.i >= len(p.args) {
			return nil, errorf("expected an expression after '%s'", w)
		}
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &notNode{x: x}, nil
	case "(":
		p.note(w)
		p.i++
		if p.peek() == ")" {
			return nil, errorf("invalid expression; empty parentheses are not allowed.")
		}
		if p.i >= len(p.args) {
			return nil, errorf("invalid expression; expected to find a ')' but didn't see one. Perhaps you need an extra predicate after '('")
		}
		x, err := p.list()
		if err != nil {
			return nil, err
		}
		if p.peek() != ")" {
			return nil, errorf("invalid expression; expected to find a ')' but didn't see one. Perhaps you need an extra predicate after '('")
		}
		p.i++
		return x, nil
	case "-o", "-or", "-a", "-and", ",":
		return nil, errorf("invalid expression; you have used a binary operator '%s' with nothing before it.", w)
	case ")":
		return nil, errorf("invalid expression; you have too many ')'")
	}
	p.i++
	n, err := p.primary(w)
	if err == nil {
		p.last = w
	}
	return n, err
}

// arg returns the argument of the primary name.
func (p *parser) arg(name string) (string, error) {
	if p.i >= len(p.args) {
		return "", errorf("missing argument to `%s'", name)
	}
	p.i++
	return p.args[p.i-1], nil
}

// note records the word w of the expression, for the warning about a
// global option after a word that is not an option.
func (p *parser) note(w string) {
	switch w {
	case "-daystart", "-follow", "-regextype", "-warn", "-nowarn":
		// the positional options
	case "-d", "-depth", "-files0-from", "-ignore_readdir_race", "-maxdepth", "-mindepth", "-mount",
		"-noignore_readdir_race", "-noleaf", "-xdev":
		if p.first != "" {
			p.warnf("you have specified the global option %s after the argument %s, but global options are not positional, i.e., %s affects tests specified before it as well as those specified after it.  Please specify global options before other arguments.", w, p.first, w)
		}
	default:
		if p.first == "" {
			p.first = w
		}
	}
}

// primary reads the primary name and its arguments.
func (p *parser) primary(name string) (node, error) {
	f := p.f
	p.note(name)
	if needsStat(name) {
		f.needStat = true
	}
	if strings.HasPrefix(name, "-newer") && len(name) == 8 {
		return p.newerTest(name)
	}
	switch name {
	case "-true":
		return funcNode(func(*entry) bool { return true }), nil
	case "-false":
		return funcNode(func(*entry) bool { return false }), nil
	case "-maxdepth", "-mindepth":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(a)
		if err != nil || n < 0 || a == "" || a[0] == '+' || a[0] == '-' {
			return nil, errorf("Expected a positive decimal integer argument to %s, but got %s", name, f.inv.Quote(a))
		}
		if name == "-maxdepth" {
			f.maxDepth = n
		} else {
			f.minDepth = n
		}
		return funcNode(func(*entry) bool { return true }), nil
	case "-depth", "-d":
		if name == "-d" {
			p.warnf("the -d option is deprecated; please use -depth instead, because the latter is a POSIX-compliant feature.")
		}
		f.depth = true
		return funcNode(func(*entry) bool { return true }), nil
	case "-xdev", "-mount":
		f.xdev = true
		return funcNode(func(*entry) bool { return true }), nil
	case "-noleaf", "-ignore_readdir_race", "-noignore_readdir_race":
		return funcNode(func(*entry) bool { return true }), nil
	case "-warn", "-nowarn":
		p.warn = name == "-warn"
		return funcNode(func(*entry) bool { return true }), nil
	case "-files0-from":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		f.files0, f.files0Set = a, true
		return funcNode(func(*entry) bool { return true }), nil
	case "-context":
		if _, err := p.arg(name); err != nil {
			return nil, err
		}
		// hail reads no contexts of SELinux.
		return nil, errorf("invalid predicate -context: SELinux is not enabled.")
	case "-fstype":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		return funcNode(func(e *entry) bool { return f.fsType(e) == a }), nil
	case "-used":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		return p.usedTest(a)
	case "-follow":
		f.follow = followAll
		return funcNode(func(*entry) bool { return true }), nil
	case "-daystart":
		f.dayStart = true
		return funcNode(func(*entry) bool { return true }), nil
	case "-regextype":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		switch a {
		case "findutils-default", "emacs", "posix-basic", "posix-extended", "egrep", "posix-egrep", "grep", "ed", "sed", "awk", "posix-awk", "gnu-awk", "posix-minimal-basic":
			f.regex = a
		default:
			var names []string
			for _, n := range []string{"findutils-default", "awk", "ed", "egrep", "emacs", "gnu-awk", "grep", "posix-awk", "posix-basic", "posix-egrep", "posix-extended", "posix-minimal-basic", "sed"} {
				names = append(names, f.inv.Quote(n))
			}
			return nil, errorf("Unknown regular expression type %s; valid types are %s.", f.inv.Quote(a), strings.Join(names, ", "))
		}
		return funcNode(func(*entry) bool { return true }), nil
	case "-name", "-iname", "-lname", "-ilname":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		mode := p.globMode(name[1] == 'i')
		match := globMatcher(a, mode)
		link := strings.HasSuffix(name, "lname")
		if !link && a != "/" && strings.Contains(a, "/") {
			p.warnf("%s matches against basenames only, but the given pattern contains a directory separator (%s), thus the expression will evaluate to false all the time.  Did you mean %s?",
				f.inv.Quote(name), f.inv.Quote("/"), f.inv.Quote("-"+name[1:len(name)-4]+"wholename"))
		}
		return funcNode(func(e *entry) bool {
			if link {
				if e.linfo.Mode()&fs.ModeSymlink == 0 {
					return false
				}
				target, err := f.readLink(e.path)
				return err == nil && pattern.Match(a, target, mode)
			}
			return match(baseName(e.path))
		}), nil
	case "-path", "-ipath", "-wholename", "-iwholename":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		match := globMatcher(a, p.globMode(name[1] == 'i'))
		return funcNode(func(e *entry) bool { return match(e.path) }), nil
	case "-regex", "-iregex":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		re, err := p.compileRegex(a, name == "-iregex")
		if err != nil {
			return nil, err
		}
		return funcNode(func(e *entry) bool {
			match, err := re.Match(e.path)
			if err != nil {
				p.f.status = 1
				p.f.flushOut()
				p.f.inv.Errorf("%s: %s", p.f.inv.Quote(e.path), err)
				e.failed = true
			}
			return match
		}), nil
	case "-type", "-xtype":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		var kinds []byte
		for i, part := range strings.Split(a, ",") {
			if len(part) != 1 || strings.IndexByte("bcdpflsD", part[0]) < 0 {
				if part == "" && i > 0 {
					return nil, errorf("Last file type in list argument to %s is missing, i.e., list is ending on: ','", name)
				}
				return nil, errorf("Unknown argument to %s: %s", name, part)
			}
			kinds = append(kinds, part[0])
		}
		x := name == "-xtype"
		return funcNode(func(e *entry) bool {
			info := e.info
			if x {
				info = f.otherInfo(e)
			}
			k := typeLetter(info.Mode())
			for _, c := range kinds {
				if c == k {
					return true
				}
			}
			return false
		}), nil
	case "-size":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		return p.sizeTest(a)
	case "-empty":
		return funcNode(func(e *entry) bool {
			switch {
			case e.info.Mode().IsRegular():
				return e.info.Size() == 0
			case e.info.IsDir():
				fsys, n, err := f.inv.Resolve(e.path)
				if err != nil {
					return false
				}
				entries, err := fs.ReadDir(fsys, n)
				return err == nil && len(entries) == 0
			}
			return false
		}), nil
	case "-mtime", "-atime", "-ctime", "-mmin", "-amin", "-cmin":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		return p.timeTest(name, a)
	case "-newer", "-anewer", "-cnewer":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		info, err := f.inv.Stat(a)
		if err != nil {
			return nil, errorf("%s: %s", f.inv.Quote(a), applet.ErrorText(err))
		}
		ref := fileTime(info, 'm')
		which := byte('m')
		if name != "-newer" {
			which = name[1]
		}
		return funcNode(func(e *entry) bool { return fileTime(e.info, which).After(ref) }), nil
	case "-perm":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		return p.permTest(a)
	case "-user", "-group":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		id, ok := f.lookupID(name == "-user", a)
		if !ok {
			kind := "user name or UID"
			if name == "-group" {
				kind = "group name or GID"
			}
			return nil, errorf("invalid %s argument to %s: %s", kind, name, f.inv.Quote(a))
		}
		user := name == "-user"
		return funcNode(func(e *entry) bool {
			st := e.stat()
			if user {
				return st.UID == id
			}
			return st.GID == id
		}), nil
	case "-uid", "-gid", "-links", "-inum":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		cmp, n, ok := numArg(a)
		if !ok {
			return nil, errorf("invalid argument %s to %s", quoteTick(a), quoteTick(name))
		}
		return funcNode(func(e *entry) bool {
			st := e.stat()
			var v float64
			switch name {
			case "-uid":
				v = float64(st.UID)
			case "-gid":
				v = float64(st.GID)
			case "-links":
				v = float64(st.Nlink)
			default:
				v = float64(st.Ino)
			}
			return compare(cmp, v, n)
		}), nil
	case "-nouser", "-nogroup":
		user := name == "-nouser"
		return funcNode(func(e *entry) bool {
			st := e.stat()
			if f.inv.Host.Users == nil {
				return false
			}
			if user {
				_, err := f.inv.Host.Users.LookupUser("", st.UID, true)
				return err != nil
			}
			_, err := f.inv.Host.Users.LookupGroup("", st.GID, true)
			return err != nil
		}), nil
	case "-samefile":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		ref, err := f.inv.Stat(a)
		if err != nil {
			return nil, errorf("%s: %s", f.inv.Quote(a), applet.ErrorText(err))
		}
		return funcNode(func(e *entry) bool { return sameFile(ref, e.info) }), nil
	case "-readable", "-writable", "-executable":
		mode := map[string]vfs.AccessMode{"-readable": vfs.AccessRead, "-writable": vfs.AccessWrite, "-executable": vfs.AccessExec}[name]
		return funcNode(func(e *entry) bool {
			fsys, n, err := f.inv.Resolve(e.path)
			return err == nil && vfs.Access(fsys, n, mode) == nil
		}), nil
	case "-prune":
		return funcNode(func(e *entry) bool {
			if !f.depth {
				e.prune = true
			}
			return true
		}), nil
	case "-quit":
		p.hasAction = true
		return funcNode(func(*entry) bool {
			f.quit = true
			return true
		}), nil
	}
	return p.action(name)
}

// needsStat reports whether the primary name needs more of a file than
// its name, its path and its kind, which readdir gives without lstat.
func needsStat(name string) bool {
	switch name {
	case "-true", "-false", "-maxdepth", "-mindepth", "-depth", "-d",
		"-noleaf", "-ignore_readdir_race", "-noignore_readdir_race",
		"-warn", "-nowarn", "-files0-from", "-follow", "-daystart",
		"-regextype", "-name", "-iname", "-lname", "-ilname", "-path",
		"-ipath", "-wholename", "-iwholename", "-regex", "-iregex", "-type",
		"-readable", "-writable", "-executable", "-prune", "-quit",
		"-print", "-print0", "-fprint", "-fprint0", "-delete", "-exec",
		"-execdir", "-ok", "-okdir":
		return false
	}
	return true
}

// globMode returns the mode of the package pattern for -name and -path.
func (p *parser) globMode(icase bool) pattern.Mode {
	var mode pattern.Mode
	if icase {
		mode |= pattern.NoCase
	}
	if p.f.inv.UTF8() {
		mode |= pattern.UTF8
	}
	return mode
}

// globMatcher returns a function that matches a text against the glob
// pat. A pattern that holds only plain characters and "*" matches with
// the functions of strings, which give the same answer as [pattern.Match]
// for it, faster.
func globMatcher(pat string, mode pattern.Mode) func(string) bool {
	if mode&pattern.NoCase != 0 || strings.ContainsAny(pat, "?[\\") {
		return func(s string) bool { return pattern.Match(pat, s, mode) }
	}
	parts := strings.Split(pat, "*")
	if len(parts) == 1 {
		return func(s string) bool { return s == pat }
	}
	first, last, middle := parts[0], parts[len(parts)-1], parts[1:len(parts)-1]
	return func(s string) bool {
		if len(s) < len(first)+len(last) || !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
			return false
		}
		s = s[len(first) : len(s)-len(last)]
		for _, m := range middle {
			i := strings.Index(s, m)
			if i < 0 {
				return false
			}
			s = s[i+len(m):]
		}
		return true
	}
}

// compileRegex compiles the pattern of -regex in the syntax of -regextype.
// The pattern matches the whole path.
func (p *parser) compileRegex(a string, icase bool) (*regex.Regexp, error) {
	pattern, flags := a, regex.Line
	if icase {
		flags |= regex.ICase
	}
	if p.f.inv.UTF8() {
		flags |= regex.UTF8
	}
	switch p.f.regex {
	case "posix-extended", "egrep", "posix-egrep", "awk", "posix-awk", "gnu-awk":
		flags |= regex.Extended
	case "emacs", "findutils-default":
		a = emacsToBRE(a)
	}
	re, err := regex.Compile(a, flags)
	if err != nil {
		return nil, errorf("failed to compile regular expression '%s': %s", pattern, err)
	}
	return re, nil
}

// emacsToBRE turns an expression of the syntax of Emacs into a BRE of GNU:
// in Emacs, + and ? are operators without a backslash, and \+ and \? are
// literals.
func emacsToBRE(s string) string {
	var b strings.Builder
	inBracket := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inBracket:
			b.WriteByte(c)
			if c == ']' {
				inBracket = false
			}
		case c == '[':
			inBracket = true
			b.WriteByte(c)
			if i+1 < len(s) && s[i+1] == '^' {
				i++
				b.WriteByte('^')
			}
			if i+1 < len(s) && s[i+1] == ']' {
				i++
				b.WriteByte(']')
			}
		case c == '+' || c == '?':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case '+', '?':
				b.WriteByte(s[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// typeLetter returns the letter of -type for mode.
func typeLetter(m fs.FileMode) byte {
	switch {
	case m.IsDir():
		return 'd'
	case m&fs.ModeSymlink != 0:
		return 'l'
	case m&fs.ModeNamedPipe != 0:
		return 'p'
	case m&fs.ModeSocket != 0:
		return 's'
	case m&fs.ModeCharDevice != 0:
		return 'c'
	case m&fs.ModeDevice != 0:
		return 'b'
	}
	return 'f'
}

// otherInfo returns the information that -xtype looks at: from Stat when
// find does not follow links, and from Lstat when it does.
func (f *finder) otherInfo(e *entry) fs.FileInfo {
	if f.follow == followAll || f.follow == followArgs && e.depth == 0 {
		return e.linfo
	}
	if e.linfo.Mode()&fs.ModeSymlink != 0 {
		if info, err := f.inv.Stat(e.path); err == nil {
			return info
		}
	}
	return e.linfo
}

// readLink returns the target of the link at path.
func (f *finder) readLink(path string) (string, error) {
	fsys, n, err := f.inv.Resolve(path)
	if err != nil {
		return "", err
	}
	return fs.ReadLink(fsys, n)
}

// The comparisons of a numeric argument.
const (
	cmpEqual = iota
	cmpMore
	cmpLess
)

// numArg reads a numeric argument: N, +N or -N.
func numArg(a string) (int, float64, bool) {
	cmp := cmpEqual
	switch {
	case strings.HasPrefix(a, "+"):
		cmp, a = cmpMore, a[1:]
	case strings.HasPrefix(a, "-"):
		cmp, a = cmpLess, a[1:]
	}
	if a == "" || strings.Trim(a, "0123456789") != "" {
		return 0, 0, false
	}
	n, err := strconv.ParseFloat(a, 64)
	return cmp, n, err == nil
}

// floatArg reads a numeric argument that can have a fraction, with the decimal
// sign of the locale: N, +N or -N.
func (f *finder) floatArg(a string) (int, float64, bool) {
	cmp, s := cmpEqual, a
	switch {
	case strings.HasPrefix(s, "+"):
		cmp, s = cmpMore, s[1:]
	case strings.HasPrefix(s, "-"):
		cmp, s = cmpLess, s[1:]
	}
	n, ok := cfloat.Parse(f.inv.Numbers().Swap(s))
	return cmp, n, ok
}

// compare compares v with n as cmp asks.
func compare(cmp int, v, n float64) bool {
	switch cmp {
	case cmpMore:
		return v > n
	case cmpLess:
		return v < n
	}
	return v == n
}

// quoteTick quotes s as `s', as the messages of find do.
func quoteTick(s string) string {
	return "`" + s + "'"
}

// sizeTest reads the argument of -size.
func (p *parser) sizeTest(a string) (node, error) {
	orig := a
	unit := int64(512)
	if a != "" {
		switch a[len(a)-1] {
		case 'b':
			a = a[:len(a)-1]
		case 'c':
			unit, a = 1, a[:len(a)-1]
		case 'w':
			unit, a = 2, a[:len(a)-1]
		case 'k':
			unit, a = 1024, a[:len(a)-1]
		case 'M':
			unit, a = 1024*1024, a[:len(a)-1]
		case 'G':
			unit, a = 1024*1024*1024, a[:len(a)-1]
		default:
			if c := a[len(a)-1]; c < '0' || c > '9' {
				return nil, errorf("invalid -size type %s", quoteTick(string(c)))
			}
		}
	}
	cmp, n, ok := numArg(a)
	if !ok {
		return nil, errorf("Invalid argument %s to -size", quoteTick(orig))
	}
	return funcNode(func(e *entry) bool {
		size := e.info.Size()
		units := float64((size + unit - 1) / unit)
		return compare(cmp, units, n)
	}), nil
}

// fileTime returns the time of the kind which: 'a', 'c' or 'm'.
func fileTime(info fs.FileInfo, which byte) time.Time {
	st, ok := vfs.StatOf(info)
	if !ok {
		return info.ModTime()
	}
	switch which {
	case 'a':
		return st.Atime
	case 'c':
		return st.Ctime
	}
	return st.Mtime
}

// timeTest reads the argument of -mtime and its kin.
func (p *parser) timeTest(name, a string) (node, error) {
	cmp, n, ok := p.f.floatArg(a)
	if !ok {
		return nil, errorf("invalid argument %s to %s", quoteTick(a), quoteTick(name))
	}
	if math.IsNaN(n) {
		return nil, errorf("invalid not-a-number argument: %s", quoteTick(a))
	}
	which := name[1]
	period := 24 * time.Hour
	if strings.HasSuffix(name, "min") {
		period = time.Minute
	}
	f := p.f
	return funcNode(func(e *entry) bool {
		now := f.now
		if f.dayStart {
			y, m, d := now.In(f.loc).Date()
			now = time.Date(y, m, d, 0, 0, 0, 0, f.loc).Add(24 * time.Hour)
		}
		age := float64(now.Sub(fileTime(e.info, which))) / float64(period)
		// N of -mmin is the minute that ends at N, and N of -mtime the day
		// that starts at N.
		switch {
		case cmp == cmpLess:
			return age < n
		case period == time.Minute && cmp == cmpMore:
			return age > n
		case period == time.Minute:
			return age > n-1 && age <= n
		case cmp == cmpMore:
			return age >= n+1
		}
		return age >= n && age < n+1
	}), nil
}

// permTest reads the argument of -perm: MODE, -MODE or /MODE, in octal or
// in the symbolic form of chmod.
func (p *parser) permTest(a string) (node, error) {
	kind := byte('=')
	m := a
	if m != "" && (m[0] == '-' || m[0] == '/') {
		kind, m = m[0], m[1:]
	}
	want, ok := parseMode(m)
	if len(a) > 1 && a[0] == '+' && a[1] >= '0' && a[1] <= '7' {
		// GNU find dropped its old form +MODE of /MODE, and refuses a
		// number after "+" that chmod takes.
		ok = false
	}
	if !ok {
		return nil, errorf("invalid file mode %s", p.f.inv.Quote(a))
	}
	if kind == '/' && want == 0 {
		p.f.inv.Errorf("warning: you have specified a mode pattern %s (which is equivalent to /000). The meaning of -perm /000 was changed in 2007 to be consistent with -perm -000; that is, while it used to match no files, it now matches all files. This warning message will be removed in a future findutils release.", a)
	}
	return funcNode(func(e *entry) bool {
		have := uint32(e.info.Mode().Perm())
		mode := e.info.Mode()
		if mode&fs.ModeSetuid != 0 {
			have |= 0o4000
		}
		if mode&fs.ModeSetgid != 0 {
			have |= 0o2000
		}
		if mode&fs.ModeSticky != 0 {
			have |= 0o1000
		}
		switch kind {
		case '-':
			return have&want == want
		case '/':
			return want == 0 || have&want != 0
		}
		return have == want
	}), nil
}

// parseMode reads a mode in octal, or in the symbolic form of chmod applied
// to the mode 0.
func parseMode(s string) (uint32, bool) {
	if s == "" {
		return 0, false
	}
	if strings.Trim(s, "01234567") == "" {
		n, err := strconv.ParseUint(s, 8, 32)
		return uint32(n), err == nil && n <= 0o7777
	}
	m, err := mode.Parse(s)
	if err != nil {
		return 0, false
	}
	return m.Apply(0, false, 0), true
}

// lookupID returns the ID of a user or a group, by name or by number.
func (f *finder) lookupID(user bool, a string) (int, bool) {
	users := f.inv.Host.Users
	if users != nil {
		if user {
			if u, err := users.LookupUser(a, 0, false); err == nil {
				return u.UID, true
			}
		} else if g, err := users.LookupGroup(a, 0, false); err == nil {
			return g.GID, true
		}
	}
	if a != "" && strings.Trim(a, "0123456789") == "" {
		n, err := strconv.Atoi(a)
		return n, err == nil
	}
	return 0, false
}

// newerTest reads -newerXY: the time X of the file is after the time Y of
// the file of its argument, or after the time that the argument names
// when Y is t.
func (p *parser) newerTest(name string) (node, error) {
	f := p.f
	x, y := name[6], name[7]
	if x == 'B' || y == 'B' {
		// the file systems of hail give no time of birth
		f.inv.Errorf("This system does not provide a way to find the birth time of a file.")
		return nil, errorf("invalid predicate %s", quoteTick(name))
	}
	if !strings.ContainsRune("acm", rune(x)) || !strings.ContainsRune("acmt", rune(y)) {
		return nil, errorf("invalid predicate %s", quoteTick(name))
	}
	if p.i >= len(p.args) {
		return nil, errorf("The %s test needs to be followed by an argument", f.inv.Quote(name))
	}
	a := p.args[p.i]
	p.i++
	var ref time.Time
	if y == 't' {
		t, err := date.Parse(a, f.now, f.loc, f.zone)
		if err != nil {
			return nil, errorf("I cannot figure out how to interpret %s as a date or time", f.inv.Quote(a))
		}
		ref = t
	} else {
		info, err := f.inv.Stat(a)
		if err != nil {
			return nil, errorf("%s: %s", f.inv.Quote(a), applet.ErrorText(err))
		}
		ref = fileTime(info, y)
	}
	return funcNode(func(e *entry) bool { return fileTime(e.info, x).After(ref) }), nil
}

// usedTest reads the argument of -used: the file was read N days after
// the change of its status, more than N days with +N, and less with -N. A
// file read before the change of its status never matches.
func (p *parser) usedTest(a string) (node, error) {
	cmp, n, ok := p.f.floatArg(a)
	if !ok || math.IsNaN(n) {
		return nil, errorf("Invalid argument %s to -used", a)
	}
	const day = float64(24 * time.Hour)
	limit := n * day
	return funcNode(func(e *entry) bool {
		st := e.stat()
		if st.Atime.Before(st.Ctime) {
			return false
		}
		used := float64(st.Atime.Sub(st.Ctime))
		switch cmp {
		case cmpMore:
			return used > limit
		case cmpLess:
			return used < limit
		}
		d := limit - used
		return d >= 0 && d < day
	}), nil
}
