package server

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

const (
	copyTestWidth  = 40
	copyTestHeight = 10
)

// copyText is the output of a program with what the copy mode looks for: wide
// and combined characters, tabs, wrapped lines, brackets, prompts, colors.
var copyText = strings.Join([]string{
	"first line of the text",
	"",
	"  indented (with [some {brackets} here] and) more",
	"\ta tab\tand\tanother, tab",
	"\x1b]133;A\x1b\\$ \x1b]133;B\x1b\\make all\x1b]133;C\x1b\\",
	"foo bar foo.bar foo-bar foobar FOO Bar",
	"foofoofoo aaaaaaa foo",
	"\x1b]133;D;0\x1b\\\x1b]133;A\x1b\\$ \x1b]133;B\x1b\\ls\x1b]133;C\x1b\\",
	"\x1b[31mred\x1b[0m \x1b[1;44mbold on blue\x1b[0m plain \x1b[7mreverse\x1b[0m",
	"\u65e5\u672c\u8a9e text \u65e5\u672c, wide\u3000space e\u0301 \U0001f600 end",
	"a line that is longer than the width of the pane and so it wraps (over) to the next row, foo and once more foo bar",
	"    ",
	"0123456789012345678901234567890123456789",
	"01234567890123456789012345678901234567890123456789012345678901234567890123456789",
	"",
	"",
	"paragraph one foo",
	"paragraph one, line two",
	"",
	"paragraph two \x1b]8;;http://example.com/a\x1b\\link text\x1b]8;;\x1b\\ after",
	"while (x[i] != ')') { call(a, b[3]); }",
	"\x1b]133;D;1\x1b\\\x1b]133;A\x1b\\$ \x1b]133;B\x1b\\true\x1b]133;C\x1b\\",
	"\x1b]133;D;0\x1b\\trailing spaces   \x1b[42m   \x1b[0m",
	"123456789012345678901234567890123456789\u65e5\u672c wraps at a wide one",
	"\t\t\t\t\t\ttabs that wrap\tfoo\tbar",
	"end foo",
	"last (line",
	"$ foo",
}, "\n")

// copyState is what the tests compare after each command.
var copyState = "#{pane_mode}|#{copy_cursor_x},#{copy_cursor_y}|#{scroll_position}|" +
	"#{selection_active}#{selection_present}|#{selection_start_x},#{selection_start_y}|" +
	"#{selection_end_x},#{selection_end_y}|#{selection_mode}|#{rectangle_toggle}|" +
	"#{search_present}#{search_count_present}#{search_count_partial}|#{search_count}/#{search_count_current}|" +
	"#{search_match}|#{copy_cursor_word}|#{copy_cursor_line}|#{copy_cursor_hyperlink}|" +
	"#{copy_position}/#{copy_position_limit}|#{copy_line_numbers}|#{buffer_full}|"

// copyStep is a command of a script. Some names stand for something else than a
// command of the mode: set-option, copy-mode with flags, and
//
//	@resize WIDTH HEIGHT
//	@output TEXT, which the program in the pane writes
//	@view TEXT, which a command prints
type copyStep struct {
	count int
	name  string
	args  []string
}

func (st copyStep) String() string {
	return strings.TrimSuffix(fmt.Sprintf("%d %s %q", st.count, st.name, st.args), " []")
}

// lines returns the commands of tmux for the step.
func (st copyStep) lines() string {
	quoted := ""
	for _, a := range st.args {
		quoted += " '" + a + "'"
	}
	switch st.name {
	case "set-option":
		return "set-option -gw" + quoted + "\n"
	case "copy-mode":
		return "copy-mode" + quoted + "\n"
	case "@resize":
		return "resize-window -x " + st.args[0] + " -y " + st.args[1] + "\n"
	case "@output":
		return "run-shell \"printf '" + shellBytes(st.args[0]) + "' > #{pane_tty}; sleep 0.05\"\n"
	case "@view":
		return "run-shell -t : \"printf '" + shellBytes(st.args[0]) + "'\"\n"
	}
	count := ""
	if st.count > 1 {
		count = " -N " + strconv.Itoa(st.count)
	}
	return "if-shell -F '#{pane_in_mode}' '' 'copy-mode'\nsend-keys" + count + " -X " + st.name + quoted + "\n"
}

// shellBytes returns a text for printf in double quotes of tmux.
func shellBytes(text string) string {
	var out strings.Builder
	for _, b := range []byte(text) {
		fmt.Fprintf(&out, "\\\\%03o", b)
	}
	return out.String()
}

// copyPane is a pane of the port without a client.
type copyPane struct {
	t   testing.TB
	srv *server
	*pane
	session *session
	link    *link
}

func newCopyPane(t testing.TB, width, height int, text string) *copyPane {
	t.Helper()
	dir := t.TempDir()
	s, err := newServer(Config{
		SocketPath: filepath.Join(dir, "s"), LogDir: dir, Dir: dir, Home: dir, Shell: "/bin/sh", Name: "tmux",
		Env: []string{"PATH=/bin:/usr/bin", "TERM=screen", "HOME=" + dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.sessionOptions.SetText("default-size", fmt.Sprintf("%dx%d", width, height), false)
	// tmux stops a count and a format after a time, which a busy machine reaches.
	s.countLimit = time.Minute
	started := time.Now()
	s.formats.Now = func() time.Time { return started }
	s.sessionOptions.SetNumber("status", 0)
	s.windowOptions.SetText("copy-mode-position-format", "", false)
	ses := s.newSession(sessionConfig{cwd: dir, environ: s.environ, options: s.sessionOptions.NewChild()})
	l, err := (&spawn{session: ses, index: -1, flags: spawnEmpty, cwd: dir}).window()
	if err != nil {
		t.Fatal(err)
	}
	p := l.window.active
	if p.base.SX() != width || p.base.SY() != height {
		t.Fatalf("pane is %dx%d", p.base.SX(), p.base.SY())
	}
	p.received([]byte(text))
	s.addBuffer("", []byte("none"))
	return &copyPane{t: t, srv: s, pane: p, session: ses, link: l}
}

func (p *copyPane) enter(flags ...string) {
	p.t.Helper()
	list := append([]string{"copy-mode"}, flags...)
	args, err := cmdlang.ParseArgs(&cmdlang.ArgSpec{Flags: "deHMqSs:t:u"}, cmdlang.StringValues(list))
	if err != nil {
		p.t.Fatal(err)
	}
	it := &item{srv: p.srv, state: newState(noTarget(0), noEvent(), 0)}
	it.target = target{session: p.session, link: p.link, window: p.window, pane: p.pane}
	it.source = it.target
	it.cmdCopyMode(args)
}

func (p *copyPane) run(st copyStep) {
	p.t.Helper()
	if st.name == "set-option" {
		if n, err := strconv.Atoi(st.args[1]); err == nil {
			p.srv.windowOptions.SetNumber(st.args[0], int64(n))
		} else {
			p.setChoice(st.args[0], st.args[1])
		}
		return
	}
	switch st.name {
	case "copy-mode":
		p.enter(st.args...)
		return
	case "@resize":
		width, _ := strconv.Atoi(st.args[0])
		height, _ := strconv.Atoi(st.args[1])
		p.window.resizeAll(windowSize{width, height, -1, -1})
		return
	case "@output":
		p.received([]byte(st.args[0]))
		return
	case "@view":
		for line := range strings.Lines(st.args[0]) {
			p.openView().add(strings.TrimSuffix(line, "\n"), true)
		}
		return
	}
	if len(p.modes) == 0 {
		p.enter()
	}
	list := []cmdlang.Value{cmdlang.StringValue("send-keys"), cmdlang.StringValue(st.name)}
	for _, a := range st.args {
		list = append(list, cmdlang.StringValue(a))
	}
	args, err := cmdlang.ParseArgs(&cmdlang.ArgSpec{Flags: "X", Max: -1}, list)
	if err != nil {
		p.t.Fatal(err)
	}
	m := p.copyMode()
	m.prefix = st.count
	m.command(nil, p.session, p.link, args, nil)
}

func (p *copyPane) setChoice(name, value string) {
	choices := map[string][]string{
		"mode-keys":              {"emacs", "vi"},
		"wrap-search":            {"off", "on"},
		"copy-mode-line-numbers": {"off", "default", "absolute", "relative", "hybrid"},
	}
	for i, c := range choices[name] {
		if c == value {
			p.srv.windowOptions.SetNumber(name, int64(i))
			return
		}
	}
	p.srv.windowOptions.SetText(name, value, false)
}

func (p *copyPane) expand(text string) string {
	return p.srv.expandFor(text, nil, p.session, p.link, p.pane)
}

// capture is capture-pane -peM.
func (p *copyPane) capture() string {
	s := p.base
	if len(p.modes) > 0 {
		if m, ok := p.modes[0].(screener); ok {
			s = m.otherScreen()
		}
	}
	var out strings.Builder
	last := grid.DefaultCell()
	for y := range s.SY() {
		out.WriteString(s.Grid.StringCells(0, s.Grid.HSize+y, p.base.SX(), &last,
			grid.StringWithSequences|grid.StringEmptyCells|grid.StringTrimSpaces, s.Links))
		out.WriteByte('\n')
	}
	return out.String()
}

const copyMarker = "=== step"

// script runs steps in the port and returns what each showed.
func (p *copyPane) script(steps []copyStep) []string {
	out := make([]string, 0, len(steps))
	for _, st := range steps {
		p.run(st)
		out = append(out, p.expand(copyState)+"\n"+p.capture())
	}
	return out
}

// referenceTmux is a server of C tmux.
type referenceTmux struct {
	bin, dir string
}

// newReferenceTmux starts C tmux with a program that writes text.
func newReferenceTmux(t *testing.T, width, height int, text string) *referenceTmux {
	t.Helper()
	bin := oracletest.Program(t)
	l := &referenceTmux{bin: bin, dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(l.dir, "text"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.run("kill-server") }) //nolint:errcheck // a fault can have ended it
	if _, err := l.run("new-session", "-d", "-x", strconv.Itoa(width), "-y", strconv.Itoa(height), "cat text; echo x > done; exec sleep 1000",
		";", "set-option", "-g", "status", "off", ";", "set-option", "-gw", "copy-mode-position-format", "",
		";", "set-option", "-gw", "automatic-rename", "off", ";", "set-buffer", "none"); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if _, err := os.Stat(filepath.Join(l.dir, "done")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // the server reads the rest
	return l
}

func (l *referenceTmux) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	// A fault of C tmux leaves no core file.
	list := append([]string{"-c", `ulimit -c 0; exec "$0" "$@"`, l.bin, "-u", "-S", filepath.Join(l.dir, "s"), "-f", "/dev/null"}, args...)
	c := exec.CommandContext(ctx, "/bin/sh", list...)
	c.Env = []string{"PATH=/bin:/usr/bin", "TERM=screen", "LC_ALL=C.UTF-8", "HOME=" + l.dir, "SHELL=/bin/sh"}
	c.Dir = l.dir
	var out, errs bytes.Buffer
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("tmux %q: %w: %s", args, err, errs.String())
	}
	return out.String(), nil
}

// referenceCopy runs the steps in C tmux.
func referenceCopy(t *testing.T, width, height int, text string, steps []copyStep) []string {
	t.Helper()
	l := newReferenceTmux(t, width, height, text)
	var parts []string
	for part := range slices.Chunk(steps, 50) {
		var script strings.Builder
		for _, st := range part {
			script.WriteString(st.lines())
			script.WriteString("display-message -p '" + copyMarker + "'\ndisplay-message -p '" + copyState + "'\ncapture-pane -peM\n")
		}
		if err := os.WriteFile(filepath.Join(l.dir, "script"), []byte(script.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := l.run("source-file", filepath.Join(l.dir, "script"))
		if err != nil {
			// Some commands end C tmux with a fault. The steps before count.
			t.Logf("C tmux ran %d steps of %d, and then %v: %v", len(parts), len(steps), part, err)
			break
		}
		parts = append(parts, strings.Split(out, copyMarker+"\n")[1:]...)
	}
	return parts
}

// compareCopy runs the same steps in both programs.
func compareCopy(t *testing.T, width, height int, text string, steps []copyStep) {
	t.Helper()
	want := referenceCopy(t, width, height, text, steps)
	got := newCopyPane(t, width, height, text).script(steps)
	for i := range want {
		if got[i] == want[i] {
			continue
		}
		first := max(0, i-12)
		before := ""
		if i > 0 {
			before = got[i-1]
		}
		t.Fatalf("step %d\nsteps %v\nbefore\n%q\n%s\ngot\n%q\n%s\nwant\n%q\n%s", i, steps[first:i+1], before, before, got[i], got[i], want[i], want[i])
	}
}

// copyArgs holds arguments that make sense for the commands that take one.
var copyArgs = map[string][]string{
	"jump-forward":   {"o", " ", "(", "\u672c", "zz"},
	"goto-line":      {"0", "3", "12", "999", "x", "-1"},
	"selection-mode": {"char", "word", "line", "w", "x"},
	"search": {
		"foo", "o", "FOO", "foofoo", "aa", "a", "[a-z]+", "^foo", "^[a-z]", "foo$", "\u65e5\u672c", "\u672c", "(foo|bar)", ".", "x*",
		"wraps", "tab", "tab.and", "[(]", "[", "0123", "789", "890123456", "line [a-z]*", " ", "none of it", "^", "$", "wide.space",
	},
}

// copyOptions holds options and some of their values.
var copyOptions = [][]string{
	{"mode-keys", "emacs", "vi"},
	{"wrap-search", "off", "on"},
	{"copy-mode-line-numbers", "off", "default", "absolute", "relative", "hybrid"},
	{"copy-mode-position-format", "", "[#{copy_position}/#{copy_position_limit}]", "#[align=right]#{selection_mode} #{search_count}"},
	{"copy-mode-current-line-style", "default", "bg=red", "fg=blue,bold"},
	{"copy-mode-selection-style", "default", "bg=yellow,fg=black", "reverse"},
	{"copy-mode-mark-style", "bg=red,fg=black", "underscore"},
}

func randomStep(r *rand.Rand) copyStep {
	pick := func(list []string) []string { return []string{list[r.IntN(len(list))]} }
	if r.IntN(50) == 0 {
		o := copyOptions[r.IntN(len(copyOptions))]
		return copyStep{1, "set-option", []string{o[0], pick(o[1:])[0]}}
	}
	for {
		st := copyStep{count: 1, name: copyCommands[r.IntN(len(copyCommands))].name}
		if r.IntN(5) == 0 {
			st.count = 2 + r.IntN(4)
		}
		switch {
		case strings.HasPrefix(st.name, "open-"), strings.HasPrefix(st.name, "refresh-"), st.name == "scroll-to-mouse":
			continue
		case strings.HasSuffix(st.name, "cancel") && r.IntN(4) != 0:
			continue
		case strings.HasPrefix(st.name, "jump-") && copyTakes(st.name):
			st.args = pick(copyArgs["jump-forward"])
		case strings.Contains(st.name, "incremental"):
			st.args = []string{pick([]string{"=", "=", "+", "-", ""})[0] + pick(copyArgs["search"])[0]}
		case strings.HasPrefix(st.name, "search-") && copyTakes(st.name):
			st.args = pick(copyArgs["search"])
		case copyArgs[st.name] != nil:
			st.args = pick(copyArgs[st.name])
		case strings.HasSuffix(st.name, "-prompt") && r.IntN(2) == 0:
			st.args = []string{"-o"}
		case strings.HasSuffix(st.name, "-output") && r.IntN(3) == 0:
			st.args = []string{"-a"}
		}
		return st
	}
}

func copyTakes(name string) bool { return findCopyCommand(name).spec.Max > 0 }

// TestCopyModeAgreesWithC runs random commands in both programs.
func TestCopyModeAgreesWithC(t *testing.T) {
	t.Parallel()
	first, seeds, n := copyTestSeeds(1, 6, 600)
	// C tmux ends with a fault when a command scrolls by more lines than the
	// pane has, or by one line in a pane of one line.
	sizes := [][2]int{{copyTestWidth, copyTestHeight}, {80, 24}, {20, 6}, {9, 7}, {130, 8}, {33, 12}}
	for i := range seeds {
		seed := first + uint64(i)
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 0))
			steps := make([]copyStep, n)
			for i := range steps {
				steps[i] = randomStep(r)
			}
			size := sizes[seed%uint64(len(sizes))]
			compareCopy(t, size[0], size[1], copyText, steps)
		})
	}
}

// randomHostStep returns a step that the user of the mode did not ask for.
func randomHostStep(r *rand.Rand) copyStep {
	lines := strings.Split(copyText, "\n")
	some := func(n int) string {
		var out strings.Builder
		for range 1 + r.IntN(n) {
			out.WriteString(lines[r.IntN(len(lines))] + "\n")
		}
		return out.String()
	}
	switch r.IntN(8) {
	case 0, 1:
		return copyStep{1, "@resize", []string{strconv.Itoa(8 + r.IntN(60)), strconv.Itoa(6 + r.IntN(20))}}
	case 2:
		return copyStep{1, "@output", []string{some(12)}}
	case 3:
		return copyStep{1, "@view", []string{some(12)}}
	case 4, 5:
		return copyStep{1, "refresh-now", nil}
	}
	flags := []string{"-q", "-u", "-d", "-e", "-de", "-ue", "-H", "-Hu"}
	return copyStep{1, "copy-mode", flags[r.IntN(len(flags)):][:1]}
}

// TestCopyModeChangesAgreeWithC changes the size and the text of the pane while
// it is in the mode.
func TestCopyModeChangesAgreeWithC(t *testing.T) {
	t.Parallel()
	first, seeds, n := copyTestSeeds(1, 4, 300)
	for i := range seeds {
		seed := first + uint64(i)
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 1))
			steps := make([]copyStep, n)
			for i := range steps {
				if steps[i] = randomStep(r); r.IntN(8) == 0 {
					steps[i] = randomHostStep(r)
				}
			}
			compareCopy(t, copyTestWidth, copyTestHeight, copyText, steps)
		})
	}
}

// TestSearchOverTabAgreesWithC looks for characters that replaced a tab, the
// rest of a wide character, or a tab that replaced one of those.
func TestSearchOverTabAgreesWithC(t *testing.T) {
	t.Parallel()
	const text = "a\tb\r\x1b[Cxyz\r\n\u65e5\u672c\rxyz\r\n\u65e5\u672c\u8a9e and\r\tb\r\n"
	var steps []copyStep
	for _, expr := range []string{"x", "y", "yz", "a.b", "a[^x]", "[[:space:]]b", "\u8a9e?b", "axyz"} {
		steps = append(steps, copyStep{1, "history-top", nil}, copyStep{1, "search-forward", []string{expr}},
			copyStep{1, "history-bottom", nil}, copyStep{1, "search-backward", []string{expr}})
	}
	compareCopy(t, 30, 8, text, steps)
}

// TestSearchLimit checks that a search that takes too many steps shows that it
// did not end, and does not say that nothing matches (D120).
func TestSearchLimit(t *testing.T) {
	const slow = `^(.*)(.*)(.*)(.*)(.*)(.*)\6\5\4\3\2\1$`
	text := strings.Repeat("a", 120) + "b\r\n"
	for _, name := range []string{"search-backward", "search-forward"} {
		p := newCopyPane(t, 130, 8, text)
		p.run(copyStep{1, "history-top", nil})
		p.run(copyStep{1, name, []string{slow}})
		if got := p.expand("#{search_timed_out}"); got != "1" {
			t.Errorf("%s: search_timed_out = %q, want 1", name, got)
		}
		p.run(copyStep{1, name, []string{"b"}})
		if got := p.expand("#{search_timed_out} #{search_count}"); got != "0 1" {
			t.Errorf("%s after it = %q, want %q", name, got, "0 1")
		}
	}
}

// copyTestSeeds returns the first seed, their number and the number of steps.
// COPY_SEEDS has others for a longer run.
func copyTestSeeds(first uint64, seeds, n int) (uint64, int, int) {
	if v := os.Getenv("COPY_SEEDS"); v != "" {
		fmt.Sscan(v, &first, &seeds, &n) //nolint:errcheck // a value that is no number keeps the default
	}
	return first, seeds, n
}

// TestCopyMouseAgreesWithC drags the mouse in both programs. An outer C tmux is
// the terminal of the inner one. No drag stays at an edge, where a timer
// scrolls.
func TestCopyMouseAgreesWithC(t *testing.T) {
	t.Parallel()
	first, seeds, n := copyTestSeeds(1, 2, 15)
	for i := range seeds {
		seed := first + uint64(i)
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			compareCopyMouse(t, rand.New(rand.NewPCG(seed, 2)), n)
		})
	}
}

func compareCopyMouse(t *testing.T, r *rand.Rand, n int) {
	t.Helper()
	inner := newReferenceTmux(t, copyTestWidth, copyTestHeight, copyText)
	outer := newReferenceTmux(t, copyTestWidth, copyTestHeight, "")
	must := func(l *referenceTmux, args ...string) string {
		t.Helper()
		out, err := l.run(args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	must(inner, "set-option", "-g", "mouse", "on", ";", "set-option", "-g", "window-size", "manual")
	for _, table := range []string{"root", "copy-mode", "copy-mode-vi"} {
		must(inner, "bind-key", "-T", table, "F1", "wait-for", "-S", "ready")
		must(inner, "unbind-key", "-T", table, "DoubleClick1Pane", ";", "unbind-key", "-T", table, "TripleClick1Pane",
			";", "unbind-key", "-q", "-T", table, "MouseDragEnd1Pane")
	}
	must(outer, "respawn-pane", "-k", inner.bin+" -u -S "+filepath.Join(inner.dir, "s")+" attach-session")
	ready := func() {
		must(outer, "send-keys", "F1")
		must(inner, "wait-for", "ready")
	}
	ready()

	p := newCopyPane(t, copyTestWidth, copyTestHeight, copyText)
	c := &client{srv: p.srv, session: p.session, queue: &queue{srv: p.srv}, environ: &environ.Env{}}
	c.tty = newClientTTY(c)
	c.mouse.reset()
	setup := []copyStep{
		{1, "select-word", nil}, {1, "select-line", nil}, {1, "clear-selection", nil}, {1, "rectangle-toggle", nil}, {3, "cursor-up", nil},
		{1, "select-word", nil}, {1, "page-up", nil}, {1, "page-down", nil}, {1, "line-numbers-toggle", nil}, {5, "cursor-right", nil},
		{1, "set-option", []string{"mode-keys", "vi"}}, {1, "set-option", []string{"mode-keys", "emacs"}}, {1, "cancel", nil},
	}
	var done []string
	for range n {
		for range 1 + r.IntN(3) {
			st := setup[r.IntN(len(setup))]
			done = append(done, st.String())
			p.run(st)
			for line := range strings.Lines(st.lines()) {
				if err := os.WriteFile(filepath.Join(inner.dir, "script"), []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
				must(inner, "source-file", filepath.Join(inner.dir, "script"))
			}
		}
		places := [][2]int{}
		for range 2 + r.IntN(3) {
			at := [2]int{r.IntN(copyTestWidth), 1 + r.IntN(copyTestHeight-2)}
			if len(places) == 0 || places[len(places)-1] != at {
				places = append(places, at)
			}
		}
		if len(places) < 2 {
			continue
		}
		done = append(done, fmt.Sprint(places))
		// The command for one event must run before the next event comes.
		send := func(button int, at [2]int, end string) {
			must(outer, "send-keys", "-l", fmt.Sprintf("\x1b[<%d;%d;%d%s", button, at[0]+1, at[1]+1, end))
			ready()
		}
		send(0, places[0], "M")
		for _, at := range places[1:] {
			send(32, at, "M")
		}
		send(0, places[len(places)-1], "m")
		p.drag(c, places)

		copied := copyStep{1, "copy-selection-no-clear", nil}
		p.run(copied)
		if err := os.WriteFile(filepath.Join(inner.dir, "script"),
			[]byte(copied.lines()+"display-message -p '"+copyState+"'\ncapture-pane -peM\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		want := must(inner, "source-file", filepath.Join(inner.dir, "script"))
		if got := p.expand(copyState) + "\n" + p.capture(); got != want {
			t.Fatalf("step 0\nsteps %s\ngot\n%q\nwant\n%q", done[max(0, len(done)-12):], got, want)
		}
	}
}

// drag does what the server does for a press, moves and a release of a button.
func (p *copyPane) drag(c *client, places [][2]int) {
	p.t.Helper()
	ev := key.MouseEvent{
		Valid: true, StatusAt: -1, SideAt: -1, Session: int(p.session.id), Window: int(p.window.id), Pane: int(p.id),
		X: uint32(places[0][0]), Y: uint32(places[0][1]),
	}
	move := func(at [2]int) {
		ev.LastX, ev.LastY = ev.X, ev.Y
		ev.X, ev.Y = uint32(at[0]), uint32(at[1])
	}
	move(places[1])
	if len(p.modes) == 0 {
		it := &item{srv: p.srv, client: c, state: newState(noTarget(0), keyEvent{key: key.MouseKey(key.TypeMouseDrag, 1, key.LocationPane), mouse: ev}, 0)}
		it.target = target{session: p.session, link: p.link, window: p.window, pane: p.pane}
		args, err := cmdlang.ParseArgs(&cmdlang.ArgSpec{Flags: "M"}, []cmdlang.Value{cmdlang.StringValue("copy-mode"), cmdlang.StringValue("-M")})
		if err != nil {
			p.t.Fatal(err)
		}
		it.cmdCopyMode(args)
	} else {
		args, err := cmdlang.ParseArgs(&cmdlang.ArgSpec{Flags: "X", Max: -1},
			[]cmdlang.Value{cmdlang.StringValue("send-keys"), cmdlang.StringValue("begin-selection")})
		if err != nil {
			p.t.Fatal(err)
		}
		p.copyMode().command(c, p.session, p.link, args, &ev)
	}
	c.mouse.drag = 1
	for _, at := range places[2:] {
		move(at)
		if c.mouse.dragUpdate != nil {
			c.mouse.dragUpdate(c, &ev)
		}
	}
	move([2]int{int(ev.X), int(ev.Y)})
	ev.Valid = false // as checkMouse passes it, so the end has no effect
	if c.mouse.dragRelease != nil {
		c.mouse.dragRelease(c, &ev)
	}
	c.mouse.stopDrag()
}

// FuzzCopyMode runs any commands on any output in a pane of any size. None of
// them can end the server, and the view must stay in the text.
func FuzzCopyMode(f *testing.F) {
	for seed := range uint64(12) {
		f.Add(seed, uint8(seed*7), uint8(seed), []byte(copyText))
	}
	f.Fuzz(func(t *testing.T, seed uint64, width, height uint8, text []byte) {
		if len(text) > 1<<14 {
			return
		}
		r := rand.New(rand.NewPCG(seed, 3))
		p := newCopyPane(t, 1+int(width)%90, 1+int(height)%30, string(text))
		for range 60 {
			st := randomStep(r)
			if r.IntN(8) == 0 {
				if st = randomHostStep(r); st.name == "@resize" {
					st.args = []string{strconv.Itoa(1 + r.IntN(60)), strconv.Itoa(1 + r.IntN(20))}
				}
			}
			p.run(st)
			m := p.copyMode()
			if m == nil {
				continue
			}
			p.expand(copyState)
			if m.oy < 0 || m.oy > m.history() || m.cx < 0 {
				t.Fatalf("after %v: cursor %d,%d scrolled %d of %d", st, m.cx, m.cy, m.oy, m.history())
			}
		}
	})
}
