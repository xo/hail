package brotli

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
)

// This file reads the command line by the rules of ParseParams of brotli. A
// flag that is given twice is an error there, and -h and -V end the reading.

// The limits of the parameters.
const (
	maxQuality = 11
	minWindow  = 10
	maxWindow  = 24
	// maxLargeWindow is the limit of --large_window.
	maxLargeWindow = 30
	maxComment     = 80
	// maxOptions is the number of words with flags that brotli takes.
	maxOptions = 22
)

// command is what the command line asks for.
type command int

// The commands.
const (
	commandCompress command = iota
	commandDecompress
	commandTest
	commandHelp
	commandInvalid
	commandVersion
)

// params holds the parameters. window is 0 when the applet chooses it.
type params struct {
	quality, window                                        int
	verbose, force, junk, squash, stdout, test, decompress bool
	concatenated, noStat                                   bool
	output, dictionary, suffix                             string
	comment                                                []byte
	names                                                  []string
}

// The names of the parameters that must be given once.
const (
	onceCommand = iota
	onceComment
	onceConcatenated
	onceDictionary
	onceKeep
	onceOutput
	onceQuality
	onceSquash
	onceSuffix
	onceWindow
)

// parser reads the words of a command line.
type parser struct {
	inv *applet.Invocation
	p   *params
	cmd command
	// set holds what was given.
	set [onceWindow + 1]bool
}

// fileName returns the last part of the path, after a slash or a backslash.
func fileName(p string) string {
	return p[strings.LastIndexAny(p, `/\`)+1:]
}

// isAlias reports whether the program ran under the name alias.
func isAlias(name, alias string) bool {
	name = fileName(name)
	return name == alias || strings.HasPrefix(name, alias+".")
}

// errorf writes a message. The messages of brotli do not name it.
func (r *parser) errorf(format string, args ...any) command {
	_, _ = fmt.Fprintf(r.inv.Stderr, format+"\n", args...)
	return commandInvalid
}

// once marks the parameter id. It returns false when it was marked.
func (r *parser) once(id int) bool {
	was := r.set[id]
	r.set[id] = true
	return !was
}

// number reads a number from lo to hi of at most five digits.
func number(s string, lo, hi int) (int, bool) {
	if s == "" || len(s) > 5 || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n := 0
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = 10*n + int(s[i]-'0')
	}
	return n, n >= lo && n <= hi
}

// base64 decodes s, in either alphabet, with spaces and without the need for
// padding. The result has at most maxComment bytes.
func base64(s string) ([]byte, bool) {
	out := []byte{}
	acc, bits, padding := uint32(0), 0, 0
	for i := range len(s) {
		c := s[i]
		var v byte
		switch {
		case c == '\t' || c == '\n' || c == '\r' || c == ' ':
			continue
		case c == '=':
			padding++
			continue
		case padding > 0:
			return nil, false
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		default:
			return nil, false
		}
		acc = acc<<6 | uint32(v)
		if bits += 6; bits >= 8 {
			if len(out) == maxComment {
				return nil, false
			}
			bits -= 8
			out = append(out, byte(acc>>bits))
		}
	}
	return out, padding <= 2
}

// parse reads the command line args.
func parse(inv *applet.Invocation, p *params) command {
	r := &parser{inv: inv, p: p}
	switch {
	case isAlias(inv.Name(), "brcat"):
		r.set[onceCommand], r.cmd = true, commandDecompress
		r.set[onceConcatenated], p.concatenated = true, true
		r.set[onceOutput], p.stdout = true, true
	case isAlias(inv.Name(), "unbrotli"):
		r.set[onceCommand], r.cmd = true, commandDecompress
	}
	args, words, flags := inv.Args, 0, true
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "" {
			words++
			continue
		}
		if words > maxOptions {
			return r.errorf("too many options passed")
		}
		if !flags || a[0] != '-' || a == "-" {
			p.names = append(p.names, a)
			continue
		}
		words++
		if a == "--" {
			flags = false
			continue
		}
		if strings.HasPrefix(a, "--") {
			if cmd, stop := r.long(a[2:]); stop {
				return cmd
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			if !strings.ContainsRune("oqwCDS", rune(c)) {
				if cmd, stop := r.letter(c); stop {
					return cmd
				}
				continue
			}
			if i++; j+1 != len(a) || i == len(args) || args[i] == "" {
				return r.errorf("expected parameter for argument -%c", c)
			}
			words++
			if cmd, stop := r.value(c, args[i], "-o"); stop {
				return cmd
			}
		}
	}
	p.decompress, p.test = r.cmd == commandDecompress, r.cmd == commandTest
	switch {
	case len(p.names) > 1 && p.stdout,
		p.test && (p.stdout || p.output != ""),
		p.squash && p.stdout,
		p.concatenated && !p.decompress,
		p.concatenated && len(p.comment) > 0,
		strings.ContainsAny(p.suffix, `/\`):
		return commandInvalid
	}
	return r.cmd
}

// letter reads the flag c, which has no value. It returns true when the
// reading must end with the command.
func (r *parser) letter(c byte) (command, bool) {
	p := r.p
	name := map[byte]string{
		'c': "stdout", 'd': "decompress", 'f': "force", 'h': "help", 'j': "rm", 'k': "keep", 'n': "no-copy-stat",
		's': "squash", 't': "test", 'v': "verbose", 'K': "concatenated", 'V': "version", 'Z': "best",
	}[c]
	switch {
	case c >= '0' && c <= '9':
		if !r.once(onceQuality) {
			return r.errorf("quality already set"), true
		}
		p.quality = int(c - '0')
		return 0, false
	case name == "":
		return r.errorf("invalid argument -%c", c), true
	}
	return r.plain(name, "-"+string(rune(c)))
}

// plain reads the flag name without a value. text is the flag as it was
// given.
func (r *parser) plain(name, text string) (command, bool) {
	p := r.p
	ok, message := true, ""
	switch name {
	case "best":
		ok, message = r.once(onceQuality), "quality already set"
		p.quality = maxQuality
	case "concatenated":
		ok, message = r.once(onceConcatenated), "argument -K / --concatenated already set"
		p.concatenated = true
	case "decompress", "test":
		ok, message = r.once(onceCommand), "command already set when parsing "+text
		if r.cmd = commandDecompress; name == "test" {
			r.cmd = commandTest
		}
	case "force":
		ok, message = !p.force, "force output overwrite already set"
		p.force = true
	case "help":
		return commandHelp, true
	case "keep", "rm":
		ok, message = r.once(onceKeep), "argument --rm / -j or --keep / -k already set"
		p.junk = name == "rm"
	case "no-copy-stat":
		ok, message = !p.noStat, "argument --no-copy-stat / -n already set"
		p.noStat = true
	case "squash":
		ok, message = r.once(onceSquash), "argument --squash / -s already set"
		p.squash = true
	case "stdout":
		ok, message = r.once(onceOutput), "write to standard output already set"
		p.stdout = true
	case "verbose":
		ok, message = !p.verbose, "argument --verbose / -v already set"
		p.verbose = true
	case "version":
		return commandVersion, true
	}
	if !ok {
		return r.errorf("%s", message), true
	}
	return 0, false
}

// plainFlags holds the long flags without a value.
const plainFlags = " best concatenated decompress force help keep no-copy-stat rm squash stdout test verbose version "

// valueFlags holds the long flags with a value, in the order in which brotli
// looks for one that starts with the given name, and the letter of each.
// L is no letter of brotli.
var valueFlags = []struct {
	name   string
	letter byte
}{
	{"comment", 'C'},
	{"dictionary", 'D'},
	{"lgwin", 'w'},
	{"large_window", 'L'},
	{"output", 'o'},
	{"quality", 'q'},
	{"suffix", 'S'},
}

// long reads the flag s, without its dashes.
func (r *parser) long(s string) (command, bool) {
	if !strings.ContainsAny(s, " ") && strings.Contains(plainFlags, " "+s+" ") {
		return r.plain(s, "--"+s)
	}
	key, value, _ := strings.Cut(s, "=")
	if value == "" {
		return r.errorf("must pass the parameter as --%s=value", s), true
	}
	for _, f := range valueFlags {
		if strings.HasPrefix(f.name, key) {
			return r.value(f.letter, value, "--output")
		}
	}
	return r.errorf("invalid parameter: [%s]", s), true
}

// value reads the value v of the flag c. output is the name of the flag for
// the output file.
func (r *parser) value(c byte, v, output string) (command, bool) {
	p := r.p
	fail := func(format string, args ...any) (command, bool) {
		return r.errorf(format, args...), true
	}
	ok := false
	switch c {
	case 'o':
		// brotli looks for -c alone, so the last -o counts.
		if r.set[onceOutput] {
			return fail("write to standard output already set (%s)", output)
		}
		p.output = v
	case 'q':
		if !r.once(onceQuality) {
			return fail("quality already set")
		}
		if p.quality, ok = number(v, 0, maxQuality); !ok {
			return fail("error parsing quality value [%s]", v)
		}
	case 'w', 'L':
		if !r.once(onceWindow) {
			return fail("lgwin parameter already set")
		}
		hi := maxWindow
		if c == 'L' {
			hi = maxLargeWindow
		}
		if p.window, ok = number(v, 0, hi); !ok {
			return fail("error parsing lgwin value [%s]", v)
		}
		if p.window != 0 && p.window < minWindow {
			return fail("lgwin parameter (%d) smaller than the minimum (%d)", p.window, minWindow)
		}
	case 'C':
		if !r.once(onceComment) {
			return fail("comment already set")
		}
		if p.comment, ok = base64(v); !ok {
			return fail("invalid base64-encoded comment")
		}
	case 'D':
		if !r.once(onceDictionary) {
			return fail("dictionary path already set")
		}
		p.dictionary = v
	case 'S':
		if !r.once(onceSuffix) {
			return fail("suffix already set")
		}
		p.suffix = v
	}
	return 0, false
}
