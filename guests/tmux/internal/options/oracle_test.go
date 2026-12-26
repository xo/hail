package options

import (
	"context"
	"fmt"
	"iter"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// The tests in this file ask the object files of the reference the same
// questions as this package, through test/oracle/options.c, and compare the
// first values with those of a server of the reference.

// charTable is the table of characters of a server, for the names of keys.
type charTable struct{ t *char.Table }

func (c charTable) Pack(s string) (uint32, bool) {
	r, n := utf8.DecodeRuneInString(s)
	if n != len(s) || r == utf8.RuneError && n <= 1 {
		return 0, false
	}
	d, _ := c.t.FromRune(r)
	p, ok := c.t.Pack(&d)
	return uint32(p), ok
}

func (c charTable) Unpack(n uint32) string {
	d := c.t.Unpack(char.Char(n))
	return d.String()
}

// shared returns the options that the reference has too. It is built without
// utempter.
func shared() iter.Seq[*Definition] {
	return func(yield func(*Definition) bool) {
		for def := range Definitions() {
			if def.Name != "utmp" && !yield(def) {
				return
			}
		}
	}
}

// trees are the sets of test/oracle/options.c.
type trees struct {
	globals *Globals
	list    [6]*Set
}

func newTrees() *trees {
	t := new(trees)
	parser := &cmdlang.Parser{Aliases: func() []string {
		if t.globals == nil {
			return nil
		}
		return t.globals.Server.Texts("command-alias")
	}}
	g := NewGlobals(&Host{
		Parser:     parser,
		Chars:      charTable{char.NewTable()},
		CheckShell: func(path string) bool { return path == "/bin/sh" },
	})
	if o := g.Server.Local("utmp"); o != nil { // Windows has none
		g.Server.remove(o)
	}
	t.globals = g
	window := g.Window.NewChild()
	t.list = [6]*Set{g.Server, g.Session, g.Window, g.Session.NewChild(), window, window.NewChild()}
	return t
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// answer collects the fields of an answer.
type answer struct{ strings.Builder }

func (a *answer) text(list ...string) {
	for _, s := range list {
		a.WriteString(oracletest.Hex(s) + " ")
	}
}

func (a *answer) none() { a.WriteString("~ ") }

func (a *answer) err(err error) {
	fmt.Fprintf(&a.Builder, "%d ", bit(err == nil)-1)
	if err == nil {
		a.none()
	} else {
		a.text(err.Error())
	}
}

func (a *answer) entry(t *trees, o *Entry) {
	if o == nil {
		a.WriteString("none ")
		return
	}
	fmt.Fprintf(&a.Builder, "%d ", slices.Index(t.list[:], o.Owner()))
	a.text(o.Name())
	fmt.Fprintf(&a.Builder, "%d%d ", bit(o.IsArray()), bit(o.IsText()))
	a.text(o.Format("", false), o.Format("", true))
	for key := range o.Items() {
		a.text(key, o.Format(key, false))
	}
}

// session asks questions of both sides.
type session struct {
	*trees
	lines, got []string
}

func (s *session) add(a *answer, format string, args ...any) {
	s.lines = append(s.lines, fmt.Sprintf(format, args...))
	s.got = append(s.got, a.String())
}

func (s *session) reset() {
	s.trees = newTrees()
	s.add(new(answer), "reset")
}

func (s *session) match(text string) {
	a := new(answer)
	name, key, err := Match(text)
	ambiguous := err != nil && strings.HasPrefix(err.Error(), "ambiguous option: ")
	fmt.Fprintf(&a.Builder, "%d ", bit(ambiguous))
	switch {
	case err != nil:
		a.none()
		a.none()
	case key == "":
		a.text(name)
		a.none()
	default:
		a.text(name, key)
	}
	s.add(a, "match %s", oracletest.Hex(text))
}

func (s *session) from(tree int, name, value string, hasValue, add bool) {
	a := new(answer)
	a.err(s.list[tree].Parse(Lookup(name), name, value, hasValue, add))
	a.entry(s.trees, s.list[tree].Local(name))
	hex := "~"
	if hasValue {
		hex = oracletest.Hex(value)
	}
	s.add(a, "from %d %s %s %d", tree, oracletest.Hex(name), hex, bit(add))
}

func (s *session) user(tree int, name, value string, add bool) {
	a := new(answer)
	a.entry(s.trees, s.list[tree].SetText(name, value, add))
	s.add(a, "user %d %s %s %d", tree, oracletest.Hex(name), oracletest.Hex(value), bit(add))
}

func (s *session) local(tree int, name string) *Entry {
	if o := s.list[tree].Local(name); o != nil {
		return o
	}
	return s.list[tree].AddEmpty(Lookup(name))
}

func (s *session) set(tree int, name, key, value string, remove, add bool) {
	a := new(answer)
	o := s.local(tree, name)
	hex := oracletest.Hex(value)
	if remove {
		hex = "~"
		a.err(o.RemoveItem(key))
	} else {
		a.err(o.SetItem(key, value, add))
	}
	a.entry(s.trees, o)
	s.add(a, "set %d %s %s %s %d", tree, oracletest.Hex(name), oracletest.Hex(key), hex, bit(add))
}

func (s *session) assign(tree int, name, value string, add bool) {
	a := new(answer)
	o := s.local(tree, name)
	if !add {
		o.Clear()
	}
	a.err(o.Assign(value))
	a.entry(s.trees, o)
	s.add(a, "assign %d %s %s %d", tree, oracletest.Hex(name), oracletest.Hex(value), bit(add))
}

func (s *session) remove(tree int, name, key string) {
	a := new(answer)
	if o := s.list[tree].Local(name); o != nil {
		a.err(o.Remove(key))
	}
	a.entry(s.trees, s.list[tree].Local(name))
	hex := "~"
	if key != "" {
		hex = oracletest.Hex(key)
	}
	s.add(a, "remove %d %s %s", tree, oracletest.Hex(name), hex)
}

func (s *session) get(tree int, text string, local bool) {
	a := new(answer)
	o, key := s.list[tree].Find(text, local)
	a.entry(s.trees, o)
	if o != nil {
		if key == "" {
			a.none()
		} else {
			a.text(key)
		}
		a.text(o.Format(key, false), o.Format(key, true))
		if def := o.Definition(); def != nil && def.DefaultArray == nil {
			a.text(def.DefaultString())
		}
	}
	s.add(a, "get %d %s %d", tree, oracletest.Hex(text), bit(local))
}

func (s *session) dump() {
	for i, set := range s.list {
		a := new(answer)
		for o := range set.Entries() {
			a.entry(s.trees, o)
		}
		s.add(a, "dump %d", i)
	}
}

func (s *session) style(tree int, name string) {
	a := new(answer)
	for range 2 {
		if sy := s.list[tree].Style(name, nil); sy != nil {
			a.text(sy.String())
		} else {
			a.none()
		}
	}
	s.add(a, "style %d %s", tree, oracletest.Hex(name))
}

func (s *session) compare(t *testing.T) {
	t.Helper()
	bin := tmuxtest.Build(t, "options")
	bad := 0
	for i, want := range oracletest.Ask(t, bin, nil, s.lines) {
		if s.got[i] != want {
			if bad++; bad <= 10 {
				t.Errorf("%.300s:\nexpected %.900s\ngot:     %.900s", s.lines[i], want, s.got[i])
			}
		}
	}
	t.Logf("%d of %d answers differ from C tmux", bad, len(s.lines))
}

func TestTableAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "options")
	answers := oracletest.Ask(t, bin, nil, []string{"table", "names"})
	want := strings.Split(strings.TrimSuffix(answers[0], "; "), "; ")
	definitions := slices.Collect(shared())
	if len(want) != len(definitions) {
		t.Fatalf("expected %d options, got: %d", len(want), len(definitions))
	}
	optional := func(a *answer, s string, has bool) {
		if has {
			a.text(s)
		} else {
			a.none()
		}
	}
	for i, line := range want {
		d, f := definitions[i], strings.Split(line, " ")
		a := new(answer)
		a.text(d.Name)
		fmt.Fprintf(&a.Builder, "%d %d %d %d %d %d ", d.Type, d.Scope, d.Flags, d.Minimum, d.Maximum, d.DefaultNumber)
		// C tells an empty text from none, which means nothing for a default
		// or a text, and which a separator of an array makes clear itself.
		optional(a, d.Default, d.Default != "" || f[7] == "-")
		if f[8] == "~" && d.Flags&IsArray != 0 {
			if d.Separator != " ," {
				t.Errorf("%s: expected the usual separators, got: %q", d.Name, d.Separator)
			}
			a.none()
		} else {
			optional(a, d.Separator, d.Separator != "" || f[8] == "-")
		}
		optional(a, d.Pattern, d.Pattern != "")
		a.text(d.Text)
		optional(a, d.Unit, d.Unit != "")
		a.text(d.Choices...)
		a.WriteString("/ ")
		a.text(d.DefaultArray...)
		if a.String() != line {
			t.Errorf("%s:\nexpected %s\ngot:     %s", d.Name, line, a.String())
		}
	}
	a := new(answer)
	for _, n := range otherNames {
		a.text(n.from, n.to)
	}
	if a.String() != answers[1] {
		t.Errorf("expected the old names %s, got: %s", answers[1], a.String())
	}
}

func TestNamesAgreeWithC(t *testing.T) {
	t.Parallel()
	s := new(session)
	s.reset()
	keys := []string{"", "[0]", "[007]", "[4294967295]", "[4294967296]", "[a b]", "[]", "[", "[1", "[1]x", "[1][2]", "]", "[-1]", "[x[y]"}
	names := []string{"", "@", "@user", "@a[b]c", "x", "status-form", "cursor-col", "display-panes-color", "pane-colors", "STATUS"}
	for def := range shared() {
		for n := 1; n <= len(def.Name); n++ {
			s.match(def.Name[:n])
		}
		s.get(2, def.Name, false)
		s.get(5, def.Name+"[1]", false)
	}
	for _, name := range append(names, "status", "status-format") {
		for _, key := range keys {
			s.match(name + key)
			s.get(3, name+key, false)
			s.get(1, name+key, true)
		}
	}
	s.compare(t)
}

// values returns texts to try for an option.
func values(def *Definition) []string {
	list := []string{"", "0", "1", "-1", "red", "nothing", "on", "OFF", "Yes", "no", "a b", "#{x}", "#{", "\u00e9"}
	switch def.Type {
	case TypeNumber:
		for _, n := range []int64{def.Minimum - 1, def.Minimum, def.Maximum, def.Maximum + 1} {
			list = append(list, strconv.FormatInt(n, 10), " +"+strconv.FormatInt(n, 10))
		}
		list = append(list, "99999999999999999999", "5x", "0x10")
	case TypeKey:
		list = append(list, "C-a", "M-\u00e9", "\u4e16", "None", "Any", "F1", "C-", "0x1f600", "User3", "MouseDown1Pane", "\u00e9\u00e9")
	case TypeColour:
		list = append(list, "default", "colour200", "#aabbcc", "brightred", "none", "themered", "RED", "terminal")
	case TypeFlag:
		list = append(list, "yE\u017f", "true", "o\u212a", "2", "On")
	case TypeChoice:
		list = append(list, def.Choices...)
		list = append(list, strings.ToUpper(def.Choices[0]))
	case TypeCommand:
		list = append(list, "new-window", "neww -d ; splitp", "if -x {", "bind x { display a; display b }", "info", "'", "display \"a\nb\"")
	case TypeString:
		list = append(list, "fg=red,bg=blue", "bg=xyz", "fg=red #{x", "80x24", "80x", "x", "8 0x24", "/bin/sh", "/no/shell",
			"a,b c,,d", ",", " ", "default", "none", "colour300", "bold,", "a\tb\\")
	}
	return list
}

// inTree reports whether the set of a tree can have an option.
func inTree(tree int, def *Definition) bool {
	scopes := [...]Scope{ScopeServer, ScopeSession, ScopeWindow, ScopeSession, ScopeWindow, ScopeWindow}
	return def.Scope&scopes[tree] != 0
}

func TestEachOptionAgreesWithC(t *testing.T) {
	t.Parallel()
	s := new(session)
	s.reset()
	s.dump()
	for def := range shared() {
		for tree := range s.list {
			if !inTree(tree, def) {
				continue
			}
			for i, value := range values(def) {
				if def.Flags&IsArray != 0 {
					s.assign(tree, def.Name, value, i%3 == 0)
					s.set(tree, def.Name, "7", value, false, i%2 == 0)
					s.set(tree, def.Name, "key", value, i%4 == 3, true)
					continue
				}
				s.from(tree, def.Name, value, true, i%3 == 2)
				if def.Type == TypeString {
					s.style(tree, def.Name)
				}
			}
			if def.Flags&IsArray == 0 {
				for range 3 {
					s.from(tree, def.Name, "", false, false)
				}
				s.set(tree, def.Name, "0", "x", false, false)
			}
		}
	}
	s.from(1, "nothing", "x", true, false)
	s.dump()
	for def := range shared() {
		for tree := range s.list {
			if inTree(tree, def) {
				s.remove(tree, def.Name, "7")
				s.remove(tree, def.Name, "")
			}
		}
	}
	s.dump()
	s.compare(t)
}

func TestRandomChangesAgreeWithC(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	keys := []string{"0", "1", "2", "3", "010", "11", "9", "4294967295", "4294967296", "a", "Z", "a-b", "1a", "", " 1", "\u00e9"}
	users := []string{"@", "@a", "@b", "@status", "@\u00e9", "@Z"}
	var arrays, others []*Definition
	for def := range shared() {
		if def.Flags&IsArray == 0 {
			others = append(others, def)
		} else if def.Flags&IsHook == 0 || len(arrays) < 20 {
			arrays = append(arrays, def)
		}
	}
	s := new(session)
	for range 40 {
		s.reset()
		// A few options in one round, so that the changes meet.
		few := make([]*Definition, 0, 8)
		for range 4 {
			few = append(few, others[r.IntN(len(others))], arrays[r.IntN(len(arrays))])
		}
		for range 600 {
			def, tree := few[r.IntN(len(few))], r.IntN(len(s.list))
			if r.IntN(5) == 0 {
				name, value := users[r.IntN(len(users))], []string{"", "x", "fg=red", "#{x}", "bold"}[r.IntN(5)]
				switch r.IntN(5) {
				case 0:
					s.remove(tree, name, "")
				case 1:
					s.get(tree, name, r.IntN(2) == 0)
				case 2:
					s.style(tree, name)
				default:
					s.user(tree, name, value, r.IntN(2) == 0)
				}
				continue
			}
			if !inTree(tree, def) {
				continue
			}
			list := values(def)
			value, key := list[r.IntN(len(list))], keys[r.IntN(len(keys))]
			array := def.Flags&IsArray != 0
			switch n := r.IntN(10); {
			case n == 0:
				s.remove(tree, def.Name, "")
			case n == 1 && key != "":
				s.remove(tree, def.Name, key)
			case n == 2:
				s.get(tree, def.Name+"["+key+"]", r.IntN(2) == 0)
			case n == 3:
				s.get(tree, def.Name, r.IntN(2) == 0)
			case array && n < 7:
				s.set(tree, def.Name, key, value, r.IntN(4) == 0, r.IntN(2) == 0)
			case array:
				s.assign(tree, def.Name, value, r.IntN(3) != 0)
			case def.Type == TypeString && n == 4:
				s.style(tree, def.Name)
			default:
				s.from(tree, def.Name, value, r.IntN(6) != 0, r.IntN(2) == 0)
			}
		}
		s.dump()
	}
	s.compare(t)
}

func TestScopesAgreeWithC(t *testing.T) {
	t.Parallel()
	s := new(session)
	s.reset()
	ask := func(name string, hasName bool, flags, have int, command, target bool) {
		letters := "-"
		for i, c := range "gswp" {
			if flags&(1<<i) != 0 {
				letters += string(c)
			}
		}
		to := &Target{Global: flags&1 != 0, Server: flags&2 != 0, Window: flags&4 != 0, Pane: flags&8 != 0, WindowCommand: command}
		hexTarget, hexName := "~", "~"
		if target {
			to.Name, to.HasName, hexTarget = "some", true, oracletest.Hex("some")
		}
		for i, set := range []**Set{&to.SessionSet, &to.WindowSet, &to.PaneSet} {
			if have&(1<<i) != 0 {
				*set = s.list[3+i]
			}
		}
		var scope Scope
		var set *Set
		var err error
		if hasName {
			scope, set, err = s.globals.ScopeByName(name, to)
			hexName = oracletest.Hex(name)
		} else {
			scope, set, err = s.globals.ScopeByFlags(to)
		}
		a := new(answer)
		fmt.Fprintf(&a.Builder, "%d %d ", scope, slices.Index(s.list[:], set))
		if err != nil {
			a.text(err.Error())
		} else {
			a.none()
		}
		s.add(a, "scope %s %s %d %s %d", hexName, letters, bit(command), hexTarget, have)
	}
	for n := range 16 * 8 * 2 * 2 {
		flags, have, command, target := n&15, n>>4&7, n>>7&1 != 0, n>>8 != 0
		ask("", false, flags, have, command, target)
		for _, name := range []string{"@x", "unknown", "", "escape-time", "status", "mode-keys", "cursor-colour", "cursor-color"} {
			ask(name, true, flags, have, command, target)
		}
	}
	for def := range shared() {
		ask(def.Name, true, 8, 7, false, false)
	}
	s.compare(t)
}

// show returns the lines that show-options prints for a global set.
func show(s *Set, scope Scope, hooks bool) []string {
	var lines []string
	line := func(o *Entry, key string) {
		text, name := o.Format(key, false), o.Name()
		if o.IsText() {
			text = cmdlang.Escape(text)
		}
		if key != "" {
			name += "[" + key + "]"
		}
		lines = append(lines, name+" "+text)
	}
	for def := range shared() {
		if def.Scope&scope == 0 || def.Flags&IsHook != 0 && !hooks {
			continue
		}
		o := s.Local(def.Name)
		switch {
		case !o.IsArray():
			line(o, "")
		case o.Len() == 0:
			lines = append(lines, o.Name())
		}
		for key := range o.Items() {
			line(o, key)
		}
	}
	return lines
}

func TestDefaultsAgreeWithAServer(t *testing.T) {
	t.Parallel()
	tmux, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatalf("finding the reference: %v", err)
	}
	if _, err := os.Stat(tmux); err != nil {
		t.Skipf("no reference, test/oracle/build.sh makes it: %v", err)
	}
	socket := filepath.Join(t.TempDir(), "s")
	run := func(args ...string) string {
		t.Helper()
		// The context of a test ends before its cleanup.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, tmux, append([]string{"-S", socket, "-f", "/dev/null"}, args...)...)
		c.Env = []string{"PATH=/bin:/usr/bin", "TERM=screen", "SHELL=/bin/sh", "LC_ALL=C.UTF-8", "HOME=/"}
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("running tmux %q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("new-session", "-d", "-x", "80", "-y", "24", "exec cat")
	t.Cleanup(func() { run("kill-server") })

	g := newTrees().globals
	// The server sets this one itself.
	g.Session.SetText("default-shell", "/bin/sh", false)
	count := 0
	for _, test := range []struct {
		flag  string
		set   *Set
		scope Scope
	}{{"-s", g.Server, ScopeServer}, {"-g", g.Session, ScopeSession}, {"-gw", g.Window, ScopeWindow}} {
		for _, hooks := range []bool{false, true} {
			args := []string{"show-options", test.flag}
			if hooks {
				args = append(args, "-H")
			}
			want := strings.Split(strings.TrimSuffix(run(args...), "\n"), "\n")
			got := show(test.set, test.scope, hooks)
			count += len(want)
			if slices.Equal(got, want) {
				continue
			}
			for i := range max(len(want), len(got)) {
				if i >= len(want) || i >= len(got) || got[i] != want[i] {
					t.Errorf("%v, line %d of %d and %d:\nexpected %q\ngot:     %q", args, i, len(want), len(got),
						want[min(i, len(want)-1)], got[min(i, len(got)-1)])
					break
				}
			}
		}
	}
	t.Logf("%d lines compared with a server", count)
}
