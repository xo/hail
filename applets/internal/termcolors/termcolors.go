// Package termcolors decides whether an applet of util-linux colors its
// output, as the library of util-linux does, and reads the schemes of
// colors. It reads the files of terminal-colors.d(5) and the terminfo entry
// of TERM through the file system of the invocation.
package termcolors

import (
	"bufio"
	"bytes"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/terminfo"
)

// The modes of the option --color.
const (
	// Default is the mode without --color: auto, where NO_COLOR and the
	// files of terminal-colors.d can turn the colors off or on.
	Default = ""
	// Auto colors a terminal that has colors, and reads neither NO_COLOR
	// nor the files.
	Auto = "auto"
	// Always colors.
	Always = "always"
	// Never does not color.
	Never = "never"
)

// Enabled reports whether the applet util colors its output in the mode
// mode. In the modes Default and Auto, it colors only when the standard
// output is a terminal and the terminfo entry of TERM has colors. In the
// mode Default, a set NO_COLOR turns the colors off, even when it is empty,
// and then the most specific file enable or disable of terminal-colors.d
// decides.
func Enabled(inv *applet.Invocation, util, mode string) bool {
	switch mode {
	case Always:
		return true
	case Never:
		return false
	}
	if mode == Default {
		if _, ok := inv.Env.Lookup("NO_COLOR"); ok {
			return false
		}
	}
	if !inv.IsTerminal(1) || !hasColors(inv) {
		return false
	}
	if mode == Auto {
		return true
	}
	if f, ok := best(inv, util, func(kind string) bool { return kind == "enable" || kind == "disable" }); ok {
		return f.kind == "enable"
	}
	return true
}

// hasColors reports whether the terminfo entry of TERM has colors.
func hasColors(inv *applet.Invocation) bool {
	ti, err := tinfo.Load(inv, inv.Env.Get("TERM"))
	return err == nil && ti.Nums[terminfo.MaxColors] > 0
}

// Colors holds the escape sequences of a scheme of terminal-colors.d, by
// the name of each color, such as "today" of cal.
type Colors struct {
	// list holds the colors of the file, sorted by name. Two lines of
	// one name stay in the order of the file.
	list []color
	// stale is true after a file that stopped at a bad name, until the
	// first lookup. util-linux gives the default to that lookup.
	stale bool
}

// Has reports whether the scheme names the color name. It is not a
// lookup.
func (c *Colors) Has(name string) bool {
	_, ok := c.find(name)
	return ok
}

// Get returns the escape sequence of the color name, or def when the
// scheme does not name it. After a file that stopped at a bad name, the
// first lookup returns def, whatever its name, as util-linux does.
func (c *Colors) Get(name, def string) string {
	if c.stale {
		c.stale = false
		return def
	}
	if seq, ok := c.find(name); ok {
		return seq
	}
	return def
}

// color is one line of a scheme.
type color struct {
	name, seq string
}

// find returns the sequence of the color name. When two lines name it, it
// returns the one that the binary search of glibc finds in the sorted
// list, as util-linux does: the first or the last, by where they fall.
func (c *Colors) find(name string) (string, bool) {
	lo, hi := 0, len(c.list)
	for lo < hi {
		i := (lo + hi) / 2
		switch cmp := strings.Compare(name, c.list[i].name); {
		case cmp < 0:
			hi = i
		case cmp > 0:
			lo = i + 1
		default:
			return c.list[i].seq, true
		}
	}
	return "", false
}

// Load reads the most specific file scheme of terminal-colors.d for the
// applet util. It returns no colors when no file is found.
//
// Each line of the file holds a name, a space and a value. A line that
// starts with # is a comment, and a line without a value counts for
// nothing. A value that starts with a letter is the name of a color, such
// as red. util-linux stops at the first name that it does not know, and
// keeps the lines before it, but gives the default to the first lookup.
// Any other value goes between ESC [ and m, with
// the escapes of a backslash read.
func Load(inv *applet.Invocation, util string) *Colors {
	c := &Colors{}
	f, ok := best(inv, util, func(kind string) bool { return kind == "scheme" })
	if !ok {
		return c
	}
	file, err := inv.Open(f.path)
	if err != nil {
		return c
	}
	defer file.Close()
	return readScheme(file)
}

// readScheme reads a file scheme of terminal-colors.d from r, as Load
// says.
func readScheme(r io.Reader) *Colors {
	c := &Colors{}
	// The list is sorted on each return.
	defer func() {
		ptrsort.StableFunc(c.list, func(a, b *color) int { return strings.Compare(a.name, b.name) })
	}()
	sc := bufio.NewScanner(io.LimitReader(r, 1<<20))
	sc.Split(splitLines)
	for sc.Scan() {
		line := strings.TrimLeft(sc.Text(), " \t\v\f\r")
		if line == "" || line[0] == '#' {
			continue
		}
		name, rest, found := strings.Cut(line, " ")
		if !found {
			continue
		}
		rest = strings.TrimLeft(rest, " \t\v\f\r")
		value, _, _ := strings.Cut(rest, " ")
		switch {
		case value == "":
			continue
		case isLetter(value[0]):
			seq, ok := named(value)
			if !ok {
				c.stale = true
				return c
			}
			c.list = append(c.list, color{name, seq})
		default:
			c.list = append(c.list, color{name, "\x1b[" + unescape(value) + "m"})
		}
	}
	return c
}

// Scheme returns the escape sequence of the color name of the applet
// util from the most specific file scheme of terminal-colors.d, or def
// when no file names it.
func Scheme(inv *applet.Invocation, util, name, def string) string {
	return Load(inv, util).Get(name, def)
}

// splitLines splits at each newline, and keeps a carriage return before
// it, which util-linux reads as a part of the value.
func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// isLetter reports whether c is an ASCII letter.
func isLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// unescape reads the escapes of a backslash in the value v of a scheme:
// \\, \a, \b, \e, \f, \n, \r, \t, \v, \? and \_ for a space. A backslash
// before any other byte stays as it is.
func unescape(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] != '\\' || i+1 == len(v) {
			b.WriteByte(v[i])
			continue
		}
		i++
		if j := strings.IndexByte(`\abefnrtv?_`, v[i]); j >= 0 {
			b.WriteByte("\\\a\b\x1b\f\n\r\t\v? "[j])
			continue
		}
		b.WriteByte('\\')
		b.WriteByte(v[i])
	}
	return b.String()
}

// colorNames holds the names of colors that a scheme can give, each
// followed by the numbers of its sequence.
const colorNames = "black 30 blink 5 blue 34 bold 1 brown 33 cyan 36 darkgray 1;30 " +
	"gray 37 green 32 halfbright 2 lightblue 1;34 lightcyan 1;36 lightgray 37 " +
	"lightgreen 1;32 lightmagenta 1;35 lightred 1;31 magenta 35 red 31 reset 0 " +
	"reverse 7 yellow 1;33 white 1;37"

// named returns the escape sequence of the name v of a color.
func named(v string) (string, bool) {
	f := strings.Fields(colorNames)
	for i := 0; i+1 < len(f); i += 2 {
		if f[i] == v {
			return "\x1b[" + f[i+1] + "m", true
		}
	}
	return "", false
}

// file is a file of terminal-colors.d.
type file struct {
	path  string
	kind  string
	score int
}

// dirs returns the folders of terminal-colors.d: the one of the user, from
// XDG_CONFIG_HOME or else HOME, and then the one of the system.
func dirs(inv *applet.Invocation) []string {
	var list []string
	if x := inv.Env.Get("XDG_CONFIG_HOME"); x != "" {
		list = append(list, path.Join(x, "terminal-colors.d"))
	} else if h := inv.Env.Get("HOME"); h != "" {
		list = append(list, path.Join(h, ".config", "terminal-colors.d"))
	}
	return append(list, "/etc/terminal-colors.d")
}

// best returns the most specific file of a kind that want takes for the
// applet util and the terminal TERM. A file named NAME@TERM.KIND is the
// most specific, then NAME.KIND, then @TERM.KIND, then KIND. A file of the
// user wins over a file of the system of the same rank.
func best(inv *applet.Invocation, util string, want func(string) bool) (file, bool) {
	term := inv.Env.Get("TERM")
	var top file
	for _, dir := range dirs(inv) {
		fsys, name, err := inv.Resolve(dir)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, name)
		if err != nil {
			continue
		}
		for _, e := range entries {
			f, ok := parse(e.Name(), util, term)
			if !ok || !want(f.kind) || f.score <= top.score {
				continue
			}
			f.path = path.Join(dir, e.Name())
			top = f
		}
	}
	return top, top.score > 0
}

// parse reads the name of a file of terminal-colors.d, [[NAME][@TERM].]KIND,
// and returns its kind and its rank for the applet util on the terminal
// term. It returns false for a file of another applet or terminal.
func parse(base, util, term string) (file, bool) {
	who, kind := "", base
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		who, kind = base[:i], base[i+1:]
	}
	if kind != "enable" && kind != "disable" && kind != "scheme" {
		return file{}, false
	}
	name, at, hasTerm := strings.Cut(who, "@")
	if name != "" && name != util || hasTerm && at != term {
		return file{}, false
	}
	score := 1
	if name != "" {
		score += 2
	}
	if hasTerm && at != "" {
		score++
	}
	return file{kind: kind, score: score}, true
}
