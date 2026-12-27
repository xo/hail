package lzop

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
)

// This file reads the command line and the variable LZOP. lzop acts on some
// flags as it reads them, and takes others only from the command line, so
// the applet reads them by hand.

// maxSuffix is the largest number of bytes of a suffix, without its dot.
const maxSuffix = 31

// maxThreads is the largest number of threads that lzop takes.
const maxThreads = 64

// An argument says whether a long flag takes a value.
type argument int

const (
	argNone argument = iota
	argRequired
	argOptional
	// argAttached is a value that comes after "=" only.
	argAttached
)

// flag is one long flag. short is the letter that does the same.
type flag struct {
	name  string
	short byte
	arg   argument
	// env is true for a flag that the variable LZOP can hold.
	env bool
}

// The letters of the flags that have no short form.
const (
	flagBest = iota + 1
	flagCRC32
	flagIgnoreWarn
	flagInfo
	flagLs
	flagNoColor
	flagNoMode
	flagNoStdin
	flagNoTime
	flagNoWarn
	flagFilter
)

// flags holds the long flags. The order gives the messages about the start of
// a name the same two names as those of lzop, which are the first and the last
// flag that start with it.
var flags = []flag{
	{"best", flagBest, argNone, true},
	{"checksum", 'C', argNone, true},
	{"color", flagNoColor, argNone, true},
	{"crc32", flagCRC32, argNone, true},
	{"decompress", 'd', argNone, false},
	{"delete", 'U', argNone, true},
	{"extract", 'x', argNone, false},
	{"fast", '1', argNone, true},
	{"filter", flagFilter, argRequired, false},
	{"force", 'f', argNone, false},
	{"help", 'h', argNone, false},
	{"info", flagInfo, argNone, false},
	{"ignore-warn", flagIgnoreWarn, argNone, true},
	{"intro", 'h', argNone, false},
	{"keep", 'k', argNone, true},
	{"license", 'L', argNone, false},
	{"list", 'l', argNone, false},
	{"ls", flagLs, argOptional, false},
	{"mono", flagNoColor, argNone, true},
	{"name", 'N', argNone, true},
	{"no-checksum", 'F', argNone, true},
	{"no-mode", flagNoMode, argNone, true},
	{"no-name", 'n', argNone, true},
	{"no-stdin", flagNoStdin, argNone, true},
	{"no-time", flagNoTime, argNone, true},
	{"no-warn", flagNoWarn, argNone, true},
	{"no-color", flagNoColor, argNone, true},
	{"output", 'o', argRequired, false},
	{"path", 'p', argRequired, false},
	{"quiet", 'q', argNone, true},
	{"sysinfo", 'I', argNone, false},
	{"silent", 'q', argNone, true},
	{"stdout", 'c', argNone, false},
	{"suffix", 'S', argRequired, false},
	{"test", 't', argNone, false},
	{"threads", 'T', argAttached, true},
	{"to-stdout", 'c', argNone, false},
	{"uncompress", 'd', argNone, false},
	{"unlink", 'U', argNone, true},
	{"version", 'V', argNone, false},
	{"verbose", 'v', argNone, true},
}

// shortFlags holds the letters of the short flags, and envFlags those that
// the variable LZOP can hold. A colon follows a letter with a value.
const (
	shortFlags = "123456789CFILNPS:T:UVcdfhklno:p:qtvx"
	envFlags   = "123456789CFNPT:Uknqv"
)

// find returns the long flag with the name name, or the only one that name
// starts. The error has the text of lzop.
func find(name string, env bool) (*flag, error) {
	var first, last *flag
	for i := range flags {
		f := &flags[i]
		if env && !f.env || !strings.HasPrefix(f.name, name) {
			continue
		}
		switch {
		case f.name == name:
			return f, nil
		case first == nil:
			first = f
		case f.short != first.short:
			last = f
		}
	}
	switch {
	case first == nil:
		return nil, errors.New("unrecognized option '--%s'")
	case last != nil:
		return nil, errors.New("option '--%s' is ambiguous (could be '--" + first.name + "' or '--" + last.name + "')")
	}
	return first, nil
}

// environment reads the flags in the variable LZOP.
func (p *prog) environment() error {
	words := strings.FieldsFunc(p.inv.Env.Get("LZOP"), func(r rune) bool { return r == ' ' || r == '\t' })
	for _, w := range words {
		if len(w) < 2 || w[0] != '-' || w == "--" {
			p.message("invalid string '%s' in environment variable 'LZOP'", p.show(w))
			return &stop{statusError}
		}
	}
	_, err := p.parse(words, true)
	return err
}

// commandLine reads the environment and the arguments, and returns the names
// of the inputs. The name stdinName stands for the standard input.
func (p *prog) commandLine() ([]string, error) {
	if err := p.environment(); err != nil {
		return nil, err
	}
	names, err := p.parse(p.inv.Args[1:], false)
	if err != nil {
		return nil, err
	}
	p.mode = p.o.mode()
	switch o := &p.o; {
	case o.stdout && o.hasOutput:
		return nil, p.badUsage("cannot use both '-c' and '-o'")
	case o.stdout && o.hasPath:
		return nil, p.badUsage("cannot use both '-c' and '-p'")
	case o.hasOutput && o.hasPath:
		return nil, p.badUsage("cannot use both '-o' and '-p'")
	case o.hasOutput && o.hasSuffix:
		return nil, p.badUsage("cannot use both '-o' and '-S'")
	}
	if p.o.hasPath && p.o.path != "" {
		fi, err := p.inv.Stat(p.o.path)
		if err != nil {
			p.message("%s: invalid path: %s", p.show(p.o.path), applet.ErrorText(err))
			return nil, &stop{statusError}
		}
		if !fi.IsDir() {
			p.message("%s: invalid path - must be a directory", p.show(p.o.path))
			return nil, &stop{statusError}
		}
	}
	return p.inputs(names)
}

// inputs returns the inputs for the operands names, after the checks that
// need them.
func (p *prog) inputs(names []string) ([]string, error) {
	dash := slices.Contains(names, "-")
	if len(names) == 0 && !p.o.noStdin || dash {
		if slices.ContainsFunc(names, func(s string) bool { return s != "-" }) {
			return nil, p.badUsage("no filename allowed when reading from stdin")
		}
		if p.inv.IsTerminal(0) && !dash {
			if len(p.inv.Args) == 1 {
				p.help(p.inv.Stderr)
				return nil, &stop{statusError}
			}
			return nil, p.badUsage("nothing to do !")
		}
		names = []string{stdinName}
		if p.mode == modeCompress && p.o.hasPath {
			return nil, p.badUsage("cannot use '-p' when compressing stdin")
		}
		if !p.o.hasOutput && !p.o.hasPath {
			p.o.stdout = true
		}
	}
	if len(names) == 0 {
		if len(p.inv.Args) == 1 {
			p.help(p.inv.Stderr)
			return nil, &stop{statusError}
		}
		return nil, p.badUsage("nothing to do !")
	}
	if p.o.stdout && p.o.hasSuffix {
		return nil, p.badUsage("cannot use both '-c' and '-S'")
	}
	if p.o.stdout && names[0] != stdinName && p.o.remove && !p.o.keep && p.o.force == 0 && p.mode <= modeDecompress {
		return nil, p.badUsage("both '-c' and '-U' given (use '-f' to force)")
	}
	return names, nil
}

// parse reads the flags in args, and returns the operands. With env, the
// words come from the variable LZOP.
func (p *prog) parse(args []string, env bool) ([]string, error) {
	var names []string
	known := shortFlags
	if env {
		known = envFlags
	}
	// bad reports a flag that lzop does not know.
	bad := func(format string, a ...any) error {
		if !env {
			return p.badUsage(format, a...)
		}
		p.message("%s", p.show(fmt.Sprintf(format, a...)))
		p.message("illegal option in environment variable 'LZOP'")
		return &stop{statusError}
	}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" {
			return append(names, args...), nil
		}
		if len(a) < 2 || a[0] != '-' {
			names = append(names, a)
			continue
		}
		if name, ok := strings.CutPrefix(a, "--"); ok {
			name, value, given := strings.Cut(name, "=")
			f, err := find(name, env)
			if err != nil {
				if given && strings.HasPrefix(err.Error(), "unrecognized") {
					name += "=" + value
				}
				return nil, bad(err.Error(), name)
			}
			switch {
			case f.arg == argNone && given:
				return nil, bad("option '--%s' doesn't allow an argument", f.name)
			case f.arg == argAttached && value == "":
				return nil, bad("option '--%s=' requires an argument", f.name)
			case f.arg == argRequired && !given:
				if len(args) == 0 {
					return nil, bad("option '--%s' requires an argument", f.name)
				}
				value, args = args[0], args[1:]
			}
			if err := p.set(int(f.short), value, true); err != nil {
				return nil, err
			}
			continue
		}
		for s := a[1:]; s != ""; {
			c := s[0]
			s = s[1:]
			i := strings.IndexByte(known, c)
			if i < 0 || c == ':' {
				return nil, bad("invalid option '-%s'", string(rune(c)))
			}
			value := ""
			if i+1 < len(known) && known[i+1] == ':' {
				// -p and -T take only a value in the same word.
				if value, s = s, ""; value == "" && c != 'p' && c != 'T' {
					if len(args) == 0 {
						return nil, bad("option '-%s' requires an argument", string(rune(c)))
					}
					value, args = args[0], args[1:]
				}
			}
			if err := p.set(int(c), value, false); err != nil {
				return nil, err
			}
		}
	}
	return names, nil
}

// leading returns the number at the start of s, and false when s starts with
// no digit. A number that is too large stays large.
func leading(s string) (int, bool) {
	n, ok := 0, false
	for ; s != "" && s[0] >= '0' && s[0] <= '9'; s = s[1:] {
		n, ok = min(n*10+int(s[0]-'0'), 1<<24), true
	}
	return n, ok
}

// set does the flag c with the value value. long is true for a long flag.
func (p *prog) set(c int, value string, long bool) error {
	o := &p.o
	switch c {
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		o.level = c - '0'
	case flagBest:
		o.level = 9
	case 'C':
		o.checksum++
		o.noChecksum = false
	case 'F':
		o.checksum = 0
		o.noChecksum = true
	case 'N':
		o.naming = nameBase
	case 'P':
		o.naming = namePath
	case 'n':
		o.naming = nameDerived
	case 'U':
		o.remove = true
	case 'k':
		o.keep = true
	case 'c':
		o.stdout = true
	case 'd':
		o.decompress = true
	case 'x':
		o.decompress, o.naming = true, namePath
		if !o.hasOutput {
			o.hasPath = true
		}
	case 't':
		o.test = true
	case 'l':
		o.list = true
	case flagLs:
		if strings.Trim(value, "FGQ") != "" {
			return p.badUsage("invalid '--ls' flags: '%s'", value)
		}
		o.ls, o.lsFlags = true, value
	case flagInfo:
		o.info = true
	case 'f':
		o.force++
	case 'q':
		o.quiet, o.verbose = true, 0
	case 'v':
		o.quiet = false
		o.verbose++
	case flagCRC32:
		o.crc32 = true
	case flagIgnoreWarn:
		o.ignoreWarn = true
	case flagNoWarn:
		o.noWarn = true
	case flagNoMode:
		o.noMode = true
	case flagNoTime:
		o.noTime = true
	case flagNoStdin:
		o.noStdin = true
	case flagNoColor:
		// The applet writes no colors.
	case 'T':
		n, ok := leading(value)
		switch {
		case !ok:
			return p.badUsage("invalid '--threads=' args: '%s'", value)
		case n < 1 || n > maxThreads:
			return p.badUsage("invalid number of threads: %d", n)
		}
	case flagFilter:
		n, ok := leading(value)
		switch {
		case !ok:
			return p.badUsage("invalid '--filter=' args: '%s'", value)
		case n > 16:
			return p.badUsage("invalid filter: %d", n)
		}
		o.filter = n
	case 'o':
		switch {
		case o.hasOutput:
			return p.badUsage("option '-o' more than once given")
		case value == "":
			return p.badUsage("missing output name")
		}
		o.output, o.hasOutput = value, true
	case 'p':
		switch {
		case o.sawPath:
			return p.badUsage("option '-p' more than once given")
		case value == "" && long:
			return p.badUsage("missing path")
		}
		o.path, o.hasPath, o.sawPath = value, true, true
	case 'S':
		if o.hasSuffix {
			return p.badUsage("option '-S' more than once given")
		}
		s := strings.TrimLeft(value, ".")
		switch {
		case len(s) > maxSuffix:
			return p.badUsage("suffix '%s' is too long", s)
		case s == "" || strings.ContainsAny(s, ".+*?=/\\ \t"):
			return p.badUsage("invalid suffix '%s'", value)
		}
		o.suffix, o.hasSuffix = "."+s, true
	case 'V':
		p.inv.WriteVersion()
		return &stop{0}
	case 'L':
		p.inv.WriteVersion()
		return &stop{0}
	case 'h':
		p.help(p.inv.Stdout)
		return &stop{0}
	case 'I':
		p.message("the system information (-I) is not supported")
		return &stop{statusError}
	}
	return nil
}
