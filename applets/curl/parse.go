package curl

import (
	"errors"
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
)

// parser reads the arguments and the files of -K into a config.
type parser struct {
	inv *applet.Invocation
	c   *config
	// opts holds the options, which the parser takes from options so
	// that the table and the parser do not refer to each other at init.
	opts []option
	// noMore is true after --, when every argument is a URL.
	noMore bool
	// stdinUsed is true after a read of the standard input for @-.
	stdinUsed bool
	// source names the file of -K that the parser reads, for a message.
	source string
}

// optionError is a fault of the option opt, as the user wrote it.
type optionError struct {
	opt string
	err *argError
}

func (e *optionError) Error() string { return e.opt + ": " + e.err.text }

// parseArgs reads the arguments args.
func (p *parser) parseArgs(args []string) error {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if p.noMore || len(a) < 2 || a[0] != '-' {
			p.c.urls = append(p.c.urls, a)
			continue
		}
		if a == "--" {
			p.noMore = true
			continue
		}
		next := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		if strings.HasPrefix(a, "--") {
			if err := p.long(a, next); err != nil {
				return err
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			opt := p.findShort(a[j])
			if opt == nil {
				return &optionError{opt: a, err: &argError{status: 2, text: "is unknown"}}
			}
			var v string
			if opt.takesArg() {
				if j+1 < len(a) {
					v = a[j+1:]
				} else {
					var ok bool
					if v, ok = next(); !ok {
						return &optionError{opt: a, err: &argError{status: 2, text: "requires parameter"}}
					}
				}
				j = len(a)
			}
			if err := p.apply(opt, a, v, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// long reads the long option a, which can hold its value after =.
func (p *parser) long(a string, next func() (string, bool)) error {
	name, value, inline := strings.Cut(a[2:], "=")
	on := true
	opt := p.findLong(name)
	if opt == nil {
		if rest, ok := strings.CutPrefix(name, "no-"); ok {
			if opt = p.findLong(rest); opt != nil {
				if opt.kind != kindBool {
					return &optionError{opt: a, err: &argError{status: 2, text: "the given option cannot be reversed with a --no- prefix"}}
				}
				on = false
			}
		}
	}
	if opt == nil {
		return &optionError{opt: a, err: &argError{status: 2, text: "is unknown"}}
	}
	if opt.takesArg() && !inline {
		var ok bool
		if value, ok = next(); !ok {
			return &optionError{opt: a, err: &argError{status: 2, text: "requires parameter"}}
		}
	}
	return p.apply(opt, a, value, on)
}

// apply acts on the option opt, written as a, with the value v.
func (p *parser) apply(opt *option, a, v string, on bool) error {
	if opt.kind == kindUnsupported {
		return &optionError{opt: a, err: &argError{status: 2, text: "is not supported by the applet curl of hail"}}
	}
	if on && p.inv.Host.Fetch != nil {
		if ae := browserFault(opt, v); ae != nil {
			return &optionError{opt: a, err: ae}
		}
	}
	if err := opt.set(p, v, on); err != nil {
		var ae *argError
		if errors.As(err, &ae) {
			return &optionError{opt: a, err: ae}
		}
		return err
	}
	return nil
}

// readConfig reads the file of -K, or the standard input for -.
func (p *parser) readConfig(name string) error {
	if p.c.configDepth > 10 {
		return &argError{status: 2, text: "too many nested config files"}
	}
	b, err := p.readFile(name)
	if err != nil {
		return &argError{status: 26, text: "error encountered when reading a file", before: p.loud(fmt.Sprintf("cannot read config from '%s'", name))}
	}
	return p.parseConfig(name, string(b))
}

// parseConfig reads the text of a file of options, as curl reads it: one
// option on a line, with or without its dashes, and its value after a
// space, = or :. A value can be in double quotes, with the escapes \\, \",
// \t, \n, \r and \v.
func (p *parser) parseConfig(name, text string) error {
	p.c.configDepth++
	defer func() { p.c.configDepth-- }()
	saved := p.source
	p.source = name
	defer func() { p.source = saved }()
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			continue
		}
		// a line that starts with a dash is an argument of the command
		// line, and its value follows a space or comes after =
		seps := " \t=:"
		if strings.HasPrefix(line, "-") {
			seps = " \t"
		}
		end := strings.IndexAny(line, seps)
		word, rest := line, ""
		if end >= 0 {
			word, rest = line[:end], line[end:]
		}
		rest = strings.TrimLeft(rest, " \t")
		if rest != "" && (rest[0] == '=' || rest[0] == ':') {
			rest = strings.TrimLeft(rest[1:], " \t")
		}
		value := configValue(rest)
		var args []string
		switch {
		case strings.HasPrefix(word, "-"):
			args = []string{word}
		default:
			args = []string{"--" + word}
		}
		opt := (*option)(nil)
		attached := false
		if strings.HasPrefix(word, "--") || !strings.HasPrefix(word, "-") {
			n, _, inline := strings.Cut(strings.TrimPrefix(args[0], "--"), "=")
			attached = inline
			opt = p.findLong(n)
			if opt == nil {
				if r, ok := strings.CutPrefix(n, "no-"); ok {
					opt = p.findLong(r)
				}
			}
		} else if len(word) >= 2 {
			// the last letter of a group takes the value
			opt = p.findShort(word[len(word)-1])
		}
		if opt == nil {
			return &argError{status: 2, text: "found an unknown config option"}
		}
		if opt.takesArg() && !attached {
			args = append(args, value)
		}
		sub := &parser{inv: p.inv, c: p.c, opts: p.opts, stdinUsed: p.stdinUsed, source: p.source}
		err := sub.parseArgs(args)
		p.stdinUsed = sub.stdinUsed
		if err != nil {
			return err
		}
	}
	return nil
}

// configValue returns the value of a line of a config file: the text in
// double quotes with its escapes, or the text up to a space.
func configValue(s string) string {
	if !strings.HasPrefix(s, `"`) {
		if i := strings.IndexAny(s, " \t"); i >= 0 {
			return s[:i]
		}
		return s
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return b.String()
		case c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 'v':
				b.WriteByte('\v')
			default:
				b.WriteByte(s[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// curlrc returns the text and the name of the default config file of
// curl: .curlrc in $CURL_HOME, $XDG_CONFIG_HOME or $HOME, the first that
// has one. ok is false when there is none.
func curlrc(inv *applet.Invocation) (name, text string, ok bool) {
	for _, v := range []string{"CURL_HOME", "XDG_CONFIG_HOME", "HOME"} {
		dir := inv.Env.Get(v)
		if dir == "" {
			continue
		}
		p := strings.TrimSuffix(dir, "/") + "/.curlrc"
		f, err := inv.Open(p)
		if err != nil {
			continue
		}
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			b.Write(buf[:n])
			if err != nil || b.Len() > 1<<20 {
				break
			}
		}
		f.Close()
		return p, b.String(), true
	}
	return "", "", false
}
