//go:build linux || darwin || freebsd || openbsd || netbsd

package server

import (
	"context"
	"errors"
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
)

// stateFormat shows what the commands for windows and panes change.
const stateFormat = "#{session_name}:#{window_index} #{pane_id} #{window_id} #{window_name} #{session_stack} #{window_flags} " +
	"#{pane_index} #{pane_active}#{pane_last}#{pane_z} #{pane_floating_flag}#{pane_zoomed_flag}#{pane_marked}#{pane_input_off} " +
	"#{pane_title} #{pane_left},#{pane_top},#{pane_width},#{pane_height} #{window_width}x#{window_height} " +
	"#{window_layout} #{window_visible_layout}"

// loggedHooks are the events that the test compares.
var loggedHooks = []string{
	"pane-moved", "window-created", "window-closed", "window-linked", "window-unlinked", "window-layout-changed",
	"window-pane-changed", "session-window-changed", "window-resized", "window-renamed", "session-renamed",
	"window-zoomed", "window-unzoomed", "marked-pane-changed", "pane-title-changed", "after-split-window",
	"after-new-window", "after-select-window", "after-select-pane",
}

// program is a tmux with a server of its own.
type program struct {
	t         *testing.T
	path, dir string
}

func (p *program) run(args ...string) string {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.t.Context(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, p.path, append([]string{"-L", "test", "-f", "/dev/null"}, args...)...)
	c.Dir = p.dir
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "TMUX") {
			c.Env = append(c.Env, v)
		}
	}
	c.Env = append(c.Env, "TMUX_TMPDIR="+p.dir, "SHELL=/bin/sh")
	out, err := c.CombinedOutput()
	var status *exec.ExitError
	if err != nil && !errors.As(err, &status) || ctx.Err() != nil {
		p.t.Fatalf("%s %q: %v", p.path, args, err)
	}
	return fmt.Sprintf("%s= %d", out, c.ProcessState.ExitCode())
}

func startProgram(t *testing.T, path string) *program {
	t.Helper()
	// The path of the socket must be short.
	dir, err := os.MkdirTemp("", "tmux-test-") //nolint:usetesting // see above
	if err != nil {
		t.Fatal(err)
	}
	p := &program{t: t, path: path, dir: dir}
	p.run("new-session", "-d", "-s", "s0", "-n", "first", "-x", "80", "-y", "24", "exec sleep 1000")
	t.Cleanup(func() {
		// The context of the test is over here.
		c := exec.Command(path, "-L", "test", "kill-server") //nolint:noctx // see above
		c.Env = append(os.Environ(), "TMUX_TMPDIR="+dir)
		_ = c.Run()
		_ = os.RemoveAll(dir)
	})
	p.run("set-option", "-g", "automatic-rename", "off")
	fields := ""
	for _, name := range []string{"window", "pane", "new_pane", "old_pane", "window_index", "old_window", "new_window", "old_window_index"} {
		fields += ",#{hook_" + name + "}"
	}
	for _, hook := range loggedHooks {
		p.run("set-hook", "-g", hook, "set-option -Fga @log '#{hook}"+fields+" '")
	}
	return p
}

// state returns the panes and the events since the last call.
func (p *program) state() string {
	p.t.Helper()
	text := p.run("list-panes", "-a", "-F", stateFormat) + "\n" + p.run("show-options", "-gqv", "@log")
	p.run("set-option", "-g", "@log", "")
	return text
}

// TestCommandsOracle runs the same random commands on C tmux and on this one,
// and compares the output, the panes and the events after each.
func TestCommandsOracle(t *testing.T) {
	t.Parallel()
	reference, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reference); err != nil {
		t.Skipf("no reference, test/oracle/build.sh makes it: %v", err)
	}
	ours := filepath.Join(t.TempDir(), "tmux")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", ours, "../../../../cmd/tmux").CombinedOutput(); err != nil {
		t.Fatalf("building tmux: %v\n%s", err, out)
	}
	for seed := range uint64(4) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			compareCommands(t, reference, ours, seed)
		})
	}
}

func compareCommands(t *testing.T, reference, ours string, seed uint64) {
	t.Helper()
	a, b := startProgram(t, reference), startProgram(t, ours)
	g := &commandGenerator{rand.New(rand.NewPCG(seed, 1))} //nolint:gosec // the test needs the same commands each time
	want, got := a.state(), b.state()
	const steps = 40
	history := make([]string, 0, steps)
	for range steps {
		if want != got {
			t.Fatalf("after\n%s\nthe state is\n%s\nwant\n%s", strings.Join(history, "\n"), got, want)
		}
		args := g.command(want)
		history = append(history, fmt.Sprintf("%q", args))
		wantOut, gotOut := a.run(args...), b.run(args...)
		if wantOut != gotOut {
			t.Fatalf("after\n%s\nthe output is\n%s\nwant\n%s", strings.Join(history, "\n"), gotOut, wantOut)
		}
		want, got = a.state(), b.state()
	}
}

type commandGenerator struct{ *rand.Rand }

func (g *commandGenerator) one(list ...string) string { return list[g.IntN(len(list))] }

// some returns args and about a third of the flags.
func (g *commandGenerator) some(args []string, flags ...string) []string {
	return append(args, slices.DeleteFunc(flags, func(string) bool { return g.IntN(3) > 0 })...)
}

// command returns a command about one of the panes in a state.
func (g *commandGenerator) command(state string) []string {
	var panes, windows []string
	for line := range strings.Lines(state) {
		if f := strings.Fields(line); len(f) > 10 && strings.HasPrefix(f[1], "%") {
			windows, panes = append(windows, f[0]), append(panes, f[1])
		}
	}
	p, q, w, v := g.one(panes...), g.one(panes...), g.one(windows...), g.one(windows...)
	size := g.one("1", "5", "30%", "70%", "200", "x")
	if len(panes) < 4 || len(panes) < 12 && g.IntN(4) == 0 {
		switch g.IntN(4) {
		case 0:
			return append(g.some([]string{"new-window", "-t", w, "-n", g.one("a", "b/c")}, "-d", "-a", "-b", "-k"), "")
		case 1:
			return append(g.some([]string{"new-pane", "-t", p, "-x", g.one("9", "40%"), "-Y", g.one("3", "-2")}, "-d", "-Z", "-A"), "")
		default:
			return append(g.some([]string{"split-window", "-t", p, "-l", size}, "-h", "-b", "-d", "-Z"), "")
		}
	}
	list := [][]string{
		{"kill-pane", "-t", p},
		g.some([]string{"swap-pane", "-s", p, "-t", q}, "-d", "-Z"),
		g.some([]string{"swap-pane", "-t", p, g.one("-U", "-D")}, "-d", "-Z"),
		g.some([]string{"join-pane", "-s", p, "-t", q, "-l", size}, "-h", "-b", "-d"),
		g.some([]string{"join-pane", "-W", "-s", p, "-t", q, "-x", "20", "-y", "5"}, "-A", "-d"),
		g.some([]string{"break-pane", "-P", "-s", p}, "-d"),
		g.some([]string{"break-pane", "-W", "-s", p}, "-d"),
		{"move-pane", "-t", p, "-P", g.one("front", "back", "forward-loop", "backward", "centre", "top-right", "bad")},
		{"move-pane", "-t", p, "-z", g.one("0", "1", "2")},
		{"move-pane", "-t", p, g.one("-U3", "-D", "-X10", "-Y50%")},
		g.some([]string{"select-window", "-t", w}, "-T"),
		{g.one("next-window", "previous-window", "last-window")},
		g.some([]string{"select-pane", "-t", p}, "-Z"),
		{"select-pane", "-t", p, g.one("-L", "-R", "-U", "-D", "-l", "-m", "-M", "-d", "-e", "-Ta#{pane_id}")},
		g.some([]string{"last-pane", "-t", w}, "-Z"),
		{"resize-pane", "-t", p, "-Z"},
		{"resize-pane", "-t", p, g.one("-x", "-y"), size},
		{"resize-pane", "-t", p, g.one("-L", "-R", "-U", "-D"), g.one("1", "6")},
		g.some([]string{"rotate-window", "-t", w}, "-D", "-Z"),
		{"select-layout", "-t", p, g.one("even-vertical", "main-vertical", "main-horizontal", "tiled", "-E", "-o", "-n", "-p", "bad")},
		g.some([]string{"swap-window", "-s", w, "-t", v}, "-d"),
		{"move-window", "-s", w, "-t", "s0:" + g.one("", "3", "7")},
		{"resize-window", "-t", w, g.one("-x", "-y"), g.one("30", "90")},
		{"respawn-pane", "-k", "-t", p, "exec sleep 1000"},
		{"respawn-window", "-k", "-t", w, "exec sleep 1000"},
		{"rename-window", "-t", w, "w#{window_index}"},
	}
	if len(slices.Compact(windows)) > 1 {
		// The server ends with its last window.
		list = append(list, []string{"kill-window", "-t", w})
	}
	return list[g.IntN(len(list))]
}
