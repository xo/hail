package format

import (
	"bytes"
	"context"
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
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/fnmatch"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// The model of a server for the loops. A test fills it from a C tmux.
type (
	modelSession struct {
		id, name string
		windows  []*modelWindow
		options  *options.Set
	}
	modelWindow struct {
		index, id, name string
		current         bool
		panes           []*modelPane
		options         *options.Set
	}
	modelPane struct {
		id, index string
		active    bool
		options   *options.Set
	}
	model struct {
		*world
		sessions []*modelSession
	}
)

// view is a source for one place in the model.
type view struct {
	*model
	session *modelSession
	window  *modelWindow
	pane    *modelPane
	print   func(string)
}

func (v view) Variable(name string) (Value, bool) {
	switch name {
	case "session_name":
		return Text(v.session.name), true
	case "session_id":
		return Text(v.session.id), true
	case "window_index":
		return Text(v.window.index), true
	case "window_id":
		return Text(v.window.id), true
	case "window_name":
		return Text(v.window.name), true
	case "window_active":
		return Flag(v.window.current), true
	case "pane_index":
		return Text(v.pane.index), true
	case "pane_id":
		return Text(v.pane.id), true
	case "pane_active":
		return Flag(v.pane.active), true
	case "host", "host_short":
		host, _ := os.Hostname()
		if name == "host_short" {
			host, _, _ = strings.Cut(host, ".")
		}
		return Text(host), true
	}
	return Value{}, false
}

func (v view) Options(which OptionSet) *options.Set {
	switch which {
	case SessionOptions:
		return v.session.options
	case WindowOptions:
		return v.window.options
	case PaneOptions:
		return v.pane.options
	}
	return v.world.Options(which)
}

func (v view) Environ(EnvironSet) *environ.Env { return nil }

func (v view) HasSession(name string) bool {
	return slices.ContainsFunc(v.sessions, func(s *modelSession) bool { return s.name == name })
}

func (v view) HasWindow(name string) (found, ok bool) {
	return slices.ContainsFunc(v.session.windows, func(w *modelWindow) bool { return w.name == name }), true
}

func (v view) Pane() Pane { return v.pane }

func (p *modelPane) ID() uint32 {
	n, _ := number(p.id[1:], 0, 1000)
	return uint32(n)
}

// Search looks in a pane whose program printed nothing.
func (p *modelPane) Search(text string, regex, ignoreCase bool) uint {
	found := false
	if regex {
		re := compile(text, ignoreCase)
		found = re != nil && re.Match("")
	} else {
		found = fnmatch.Match("*"+text+"*", "", ignoreCase)
	}
	if found {
		return 1
	}
	return 0
}

func (v view) tree(setup func(*Tree)) *Tree {
	t := v.engine.New(v, 0)
	t.Print = v.print
	setup(t)
	return t
}

// display returns what display-message -p -v prints.
func (v view) display(text string) string {
	var lines []string
	v.print = func(line string) { lines = append(lines, line) }
	tree := v.tree(func(*Tree) {})
	tree.Flags = Verbose
	lines = append(lines, tree.ExpandTime(text))
	return strings.Join(append(lines, ""), "\n")
}

func (v view) Same(setup func(*Tree)) *Tree { return v.tree(setup) }

func currentWindow(s *modelSession) *modelWindow {
	return s.windows[slices.IndexFunc(s.windows, func(w *modelWindow) bool { return w.current })]
}

func activePane(w *modelWindow) *modelPane {
	return w.panes[slices.IndexFunc(w.panes, func(p *modelPane) bool { return p.active })]
}

func (v view) Children(kind Kind, sort Sort) ([]Child, bool) {
	var out []Child
	add := func(name string, current bool, to view) {
		out = append(out, Child{Name: name, Current: current, Tree: to.tree})
	}
	to := v
	switch kind {
	case Sessions:
		for _, s := range v.sessions {
			to.session, to.window = s, currentWindow(s)
			to.pane = activePane(to.window)
			add(s.id, false, to)
		}
	case Windows:
		windows := slices.Clone(v.session.windows)
		if sort.Order == ByName {
			slices.SortFunc(windows, func(a, b *modelWindow) int { return strings.Compare(a.name, b.name) })
		}
		for _, w := range windows {
			to.window, to.pane = w, activePane(w)
			add(w.index+" "+w.id, w.current, to)
			out[len(out)-1].Neighbour = func(add func(name, value string)) {
				add("window_index", w.index)
				add("window_active", flag(w.current))
				for o := range w.options.Entries() {
					if strings.HasPrefix(o.Name(), "@") {
						add(o.Name(), o.Format("", true))
					}
				}
			}
		}
	case Panes:
		panes := slices.Clone(v.window.panes)
		if sort.Order == ByCreation {
			slices.SortFunc(panes, func(a, b *modelPane) int { return strings.Compare(a.id, b.id) })
		}
		for _, p := range panes {
			to.pane = p
			add(p.id, p.active, to)
		}
	}
	if sort.Reversed {
		slices.Reverse(out)
	}
	return out, true
}

// liveTmux is a C tmux with a server of its own.
type liveTmux struct {
	t    *testing.T
	args []string
	env  []string
}

func newLiveTmux(t *testing.T) *liveTmux {
	t.Helper()
	bin, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("no reference, test/oracle/build.sh makes it: %v", err)
	}
	dir := t.TempDir()
	l := &liveTmux{
		t:    t,
		args: []string{bin, "-u", "-S", filepath.Join(dir, "s"), "-f", "/dev/null"},
		env:  []string{"PATH=/bin:/usr/bin", "TERM=screen", "LC_ALL=C.UTF-8", "TZ=UTC", "HOME=" + dir, "SHELL=/bin/sh"},
	}
	t.Cleanup(func() { l.run("kill-server") })
	return l
}

func (l *liveTmux) run(args ...string) string {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, l.args[0], append(l.args[1:len(l.args):len(l.args)], args...)...)
	c.Env = l.env
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		l.t.Fatalf("tmux %q: %v\n%s", args, err, out.String())
	}
	return out.String()
}

// TestLoopsAgreeWithC compares the loops, and the steps that a user sees with
// display-message -v, with a server of C tmux.
func TestLoopsAgreeWithC(t *testing.T) {
	t.Parallel()
	l := newLiveTmux(t)
	l.run("new-session", "-d", "-s", "main", "-n", "beta", "-x", "80", "-y", "24", "cat")
	l.run("split-window", "-d", "-t", "main:0", "cat")
	l.run("split-window", "-d", "-t", "main:0", "cat")
	l.run("new-window", "-d", "-t", "main:3", "-n", "alpha", "cat")
	l.run("new-window", "-d", "-t", "main:5", "-n", "gamma ray", "cat")
	l.run("select-window", "-t", "main:3")
	l.run("new-session", "-d", "-s", "other", "-n", "alone", "cat")

	m := &model{world: newWorld(t)}
	m.engine = &Engine{Chars: char.NewTable(), Now: func() time.Time { return time.Now().UTC() }}
	for _, o := range userOptions {
		// The time goes on here, and a terminal gets no byte that is not text.
		if value := o[1]; utf8.ValidString(value) && !strings.ContainsAny(value, "\t\n") && !strings.HasPrefix(value, "1") {
			l.run("set", "-g", o[0], value)
			m.globals.Session.SetText(o[0], value, false)
		}
	}
	var where view
	places := map[string]view{}
	fields := []string{
		"session_id", "session_name", "window_index", "window_id", "window_name", "window_active", "pane_id", "pane_index", "pane_active",
	}
	for line := range strings.Lines(l.run("list-panes", "-a", "-F", "#{"+strings.Join(fields, "}|#{")+"}")) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "|")
		if where.session == nil || where.session.id != f[0] {
			where.session = &modelSession{id: f[0], name: f[1], options: m.globals.Session.NewChild()}
			m.sessions = append(m.sessions, where.session)
			where.window = nil
		}
		if where.window == nil || where.window.id != f[3] {
			where.window = &modelWindow{index: f[2], id: f[3], name: f[4], current: f[5] == "1", options: m.globals.Window.NewChild()}
			where.window.options.SetNumber("automatic-rename", 0)
			where.session.windows = append(where.session.windows, where.window)
			for _, name := range []string{"@w", "@color"} {
				l.run("set", "-w", "-t", f[3], name, name+f[2])
				where.window.options.SetText(name, name+f[2], false)
			}
		}
		where.pane = &modelPane{id: f[6], index: f[7], active: f[8] == "1", options: where.window.options.NewChild()}
		where.window.panes = append(where.window.panes, where.pane)
		l.run("set", "-p", "-t", f[6], "@p", "of "+f[6])
		where.pane.options.SetText("@p", "of "+f[6], false)
		places[f[6]] = view{model: m, session: where.session, window: where.window, pane: where.pane}
	}
	l.run("set", "-t", "main", "@session", "the main one")
	m.sessions[0].options.SetText("@session", "the main one", false)
	m.sessions[0].options.SetText("default-size", "80x24", false)

	loops := []string{
		"#{S:#{session_name}#{loop_index}#{loop_last_flag} }", "#{W:#{window_index}#{window_name},<#{window_name}>}",
		"#{W/n:[#{window_after_active}#{window_before_active}#{next_window_index}#{next_window_active}#{next_@w}#{prev_window_index}#{prev_window_active}#{prev_@color}]}",
		"#{W/nr:#{window_name}#{loop_index}#{loop_last_flag} }", "#{W/r:#I,(#I)}", "#{P:#D#P#{@p},*#{pane_id}#{@w}*}", "#{P/r:#{pane_index}}", "#{S:#{W:#{P:#{pane_id},+#{pane_id}},=}}",
		"#{O/w:#{option_name}=#{option_value}#{loop_last_flag},}", "#{O/p:#{option_name}=#{option_value},}", "#{O:#{option_name}#{option_is_user}}", "#{L:x}",
		"#{N:beta}#{N/w:nothing}#{N/s:main}#{N/s:mai}", "#{E:#{l:#{W:#I}}}", "#{W:#{E:@format}}", "#{?window_active,yes,no}#{?@p,#{@p},no}#{==:#S,main}",
		"#[fg=#{?window_active,red,blue},#W]#W",
	}
	var formats []string
	for _, f := range loops {
		formats = append(formats, f, "#{T:"+f+"}", "#{=7:"+f+"}")
	}
	r := maker{rand.New(rand.NewPCG(5, 6))}
	count := 1500
	if testing.Short() {
		count = 100
	}
	for len(formats) < count {
		f := r.format(2)
		if n := r.IntN(6); n < len("SWPOx") {
			f = "#{" + "SWPOx"[n:n+1] + r.pick("", "/r", "/n", "/w", "/p") + ":" + f + r.pick("", ","+r.format(1)) + "}"
		}
		// The commands of the test end a format with a semicolon, V shows the
		// environment of the server, and status-format reads variables that the
		// model does not have.
		if !strings.HasSuffix(f, ";") && !strings.Contains(f, "V") && !strings.Contains(f, "status-format") && utf8.ValidString(f) && !strings.ContainsAny(f, "\t\n") {
			formats = append(formats, f)
		}
	}

	ids := slices.Sorted(func(yield func(string) bool) {
		for id := range places {
			if !yield(id) {
				return
			}
		}
	})
	const batch = 25
	wrong := 0
	for start := 0; start < len(formats); start += batch {
		part := formats[start:min(start+batch, len(formats))]
		var args []string
		for i, f := range part {
			if i > 0 {
				args = append(args, ";")
			}
			args = append(args, "display-message", "-p", "-v", "-t", ids[(start+i)%len(ids)], "--", f, ";", "display-message", "-p", "== next")
		}
		answers := strings.Split(l.run(args...), "== next\n")
		if len(answers) != len(part)+1 {
			t.Fatalf("%d answers for %d formats", len(answers)-1, len(part))
		}
		for i, f := range part {
			id := ids[(start+i)%len(ids)]
			got, want := places[id].display(f), answers[i]
			// The clock can go on between the two answers.
			for try := 0; got != want && try < 3; try++ {
				want = l.run("display-message", "-p", "-v", "-t", id, "--", f)
				got = places[id].display(f)
			}
			if got != want {
				t.Errorf("%q in %s:\n%s", f, id, firstDifference(got, want))
				if wrong++; wrong == 10 {
					t.FailNow()
				}
			}
		}
	}
	t.Logf("compared %s formats", strconv.Itoa(len(formats)))
}
