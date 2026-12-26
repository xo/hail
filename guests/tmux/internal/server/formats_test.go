//go:build unix

package server

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/pty"
)

// TestVariables compares the names of the variables with the table of C tmux.
func TestVariables(t *testing.T) {
	t.Parallel()
	table := formatVariables()
	names := make([]string, 0, len(table))
	for _, v := range table {
		names = append(names, v.name)
	}
	if !slices.IsSorted(names) {
		t.Error("the variables are not in the order of their names")
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "upstream", "tmux", "format.c"))
	if err != nil {
		t.Skip("the source of C tmux is not here")
	}
	_, text, _ := strings.Cut(string(b), "format_table[] = {")
	text, _, _ = strings.Cut(text, "\n};")
	entries := regexp.MustCompile(`\{ "(\w+)",`).FindAllStringSubmatch(text, -1)
	want := make([]string, 0, len(entries))
	for _, m := range entries {
		want = append(want, m[1])
	}
	if len(want) == 0 || !slices.Equal(names, want) {
		t.Errorf("%d variables, C tmux has %d", len(names), len(want))
		for _, name := range want {
			if !slices.Contains(names, name) {
				t.Errorf("%s is missing", name)
			}
		}
	}
}

// TestForeground looks for a program that runs in a terminal. It needs no other
// tmux, so it also tests the systems on which C tmux is not built.
func TestForeground(t *testing.T) {
	t.Parallel()
	path, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	term, err := pty.Start(pty.Command{Path: path, Args: []string{"sleep", "60"}, Env: os.Environ(), Dir: dir, Size: pty.Size{Cols: 80, Rows: 24}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		terminate(term.PID())
		_, _ = term.Wait()
		_ = term.Close()
	}()
	p := &pane{terminal: term, ttyName: term.Name(), pid: term.PID()}
	var name, cwd string
	for range 100 {
		// The name is the one of the shell of the test until the program starts.
		if name, cwd = p.foregroundName(), p.foregroundPath(); strings.Contains(name, "sleep") && cwd == dir {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("the program in front is %q in %q, want sleep in %q", name, cwd, dir)
}

func TestSortedLists(t *testing.T) {
	t.Parallel()
	at := func(n int64) time.Time { return time.Unix(n, 0) }
	list := []*link{
		{index: 1, window: &window{name: "b", width: 10, height: 10, created: at(3), activity: at(1)}},
		{index: 2, window: &window{name: "a", width: 5, height: 5, created: at(2), activity: at(3)}},
		{index: 3, window: &window{name: "c", width: 7, height: 7, created: at(1), activity: at(2)}},
	}
	for _, test := range []struct {
		by   format.Sort
		want string
	}{
		{format.Sort{Order: format.ByOrder}, "123"},
		{format.Sort{Order: format.ByOrder, Reversed: true}, "321"},
		{format.Sort{Order: format.ByName}, "213"},
		{format.Sort{Order: format.ByCreation}, "321"},
		{format.Sort{Order: format.ByActivity}, "231"},
		{format.Sort{Order: format.ByIndex, Reversed: true}, "321"},
	} {
		var got strings.Builder
		for _, l := range sortedLinks(list, sortOf(test.by)) {
			got.WriteByte(byte('0' + l.index))
		}
		if got.String() != test.want {
			t.Errorf("order %v: got %s, want %s", test.by, got.String(), test.want)
		}
	}
	if compareFold("Root", "prefix") <= 0 || compareFold("ROOT", "root") != 0 {
		t.Error("the case of a name counts")
	}
}

func TestSample(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ data, want string }{
		{"", ""}, {"a\tb\nc", `a\tb\nc`}, {"\x01", `\001`},
		{strings.Repeat("x", sampleWidth), strings.Repeat("x", sampleWidth)},
		{strings.Repeat("x", sampleWidth+1), strings.Repeat("x", sampleWidth) + "..."},
		{strings.Repeat("\n", 101), strings.Repeat(`\n`, 100) + "..."},
	} {
		if got := (&pasteBuffer{data: []byte(test.data)}).sample(); got != test.want {
			t.Errorf("sample of %q is %q, want %q", test.data, got, test.want)
		}
	}
}

// oneTmux is a tmux with a server and a folder of its own.
type oneTmux struct {
	path, dir string
	env       []string
}

// run runs one command and returns its output and its exit status.
func (o *oneTmux) run(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, o.path, append([]string{"-Lformats", "-f/dev/null"}, args...)...)
	c.Dir, c.Env = o.dir, o.env
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		out.WriteString("= " + err.Error() + "\n")
	}
	return out.String()
}

func newTmux(t *testing.T, path string) *oneTmux {
	t.Helper()
	// The path of a socket must be short.
	dir, err := os.MkdirTemp("/tmp", "tmux-formats-") //nolint:usetesting // see above
	if err != nil {
		t.Fatal(err)
	}
	o := &oneTmux{path: path, dir: dir, env: []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMUX_TMPDIR=" + dir, "SHELL=/bin/sh", "TERM=screen",
		"LC_ALL=C.UTF-8", "TZ=UTC", "PS1=$ ", "GORACE=atexit_sleep_ms=0",
	}}
	t.Cleanup(func() {
		c := exec.Command(path, "-Lformats", "kill-server") //nolint:noctx // the context of the test is over
		c.Dir, c.Env = o.dir, o.env
		_ = c.Run()
		if err := os.RemoveAll(dir); err != nil {
			t.Log(err)
		}
	})
	return o
}

// build builds this tmux once for a test.
func build(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tmux")
	if out, err := exec.Command("go", "build", "-o", path, "../../../../cmd/tmux").CombinedOutput(); err != nil {
		t.Fatalf("building tmux: %v\n%s", err, out)
	}
	return path
}

// setUp are the commands that make sessions, windows, panes and buffers.
var setUp = [][]string{ //nolint:gochecknoglobals // a table of a test
	{"new-session", "-d", "-s", "one", "-n", "first", "-x", "90", "-y", "30", "sleep 100"},
	{"set", "-g", "window-size", "manual"},
	{"set", "-g", "automatic-rename", "off"},
	{"set", "-g", "@g", "global"},
	{"new-window", "-d", "-t", "one:3", "-n", "three", "cat"},
	{"split-window", "-d", "-t", "one:0", `printf '\033[?1049h\033[2;5r\033[4h\033[?25l\033[?2004h\033]2;a title\007x'; exec sleep 100`},
	{"split-window", "-d", "-h", "-t", "one:0", "cat"},
	{"new-pane", "-d", "-t", "one:0", "-x", "20", "-y", "5", "cat"},
	{"new-pane", "-d", "-t", "one:0", "-x", "25", "-y", "6", "cat"},
	{"new-session", "-d", "-s", "two", "-x", "80", "-y", "24", "cat"},
	{"link-window", "-d", "-s", "one:3", "-t", "two:9"},
	{"new-session", "-d", "-s", "group", "-t", "one"},
	{"set", "-w", "-t", "one:3", "@u", "value"},
	{"set", "-p", "-t", "one:0.1", "synchronize-panes", "on"},
	{"set", "-w", "-t", "one:3", "pane-border-status", "top"},
	{"select-pane", "-m", "-t", "one:0.1"},
	{"select-window", "-t", "one:3"},
	{"select-window", "-t", "one:0"},
	{"set-buffer", "-b", "zz", "one\ttwo\\three"},
	{"set-buffer", strings.Repeat("line\n", 100)},
	{"set-buffer", "-b", "aa", "é界 x"},
	{"bind", "-T", "mine", "-r", "x", "display a ; display 'b c'"},
	{"bind", "-n", "-N", "a note", "C-M-Up", "if x { ls } { lsw -a }"},
}

// changing matches what is another value in each run.
var changing = regexp.MustCompile( //nolint:gochecknoglobals // as above
	`(?m)^((?:pane_)?pid|pane_tty|pane_output_generation|pane_(?:start|current)_path|session_path|socket_path|\w*(?:time|activity|created|last_attached))=.*` +
		`|/tmp/tmux-formats-\d+|\(created [^)]*\)|^\d\d:\d\d: client-\d+|^\d\d:\d\d: `)

// TestFormats compares the variables and the commands that list something with
// C tmux. No client is attached.
func TestFormats(t *testing.T) {
	t.Parallel()
	oracle, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oracle); err != nil {
		t.Skip("C tmux is not built, see test/oracle/build.sh")
	}
	both := [2]*oneTmux{newTmux(t, oracle), newTmux(t, build(t))}
	for _, o := range both {
		for _, args := range setUp {
			if out := o.run(t, args...); out != "" {
				t.Fatalf("%s: %q: %s", o.path, args, out)
			}
		}
		for range 100 {
			if o.run(t, "display", "-p", "-t", "one:0.1", "#{pane_title}#{insert_flag}") == "a title1\n" {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	compare := func(args ...string) {
		t.Helper()
		want, got := both[0].run(t, args...), both[1].run(t, args...)
		w := strings.Split(changing.ReplaceAllString(want, "$1"), "\n")
		g := strings.Split(changing.ReplaceAllString(got, "$1"), "\n")
		for i := range max(len(w), len(g)) {
			a, b := "nothing", "nothing"
			if i < len(w) {
				a = w[i]
			}
			if i < len(g) {
				b = g[i]
			}
			if a != b {
				t.Errorf("%q: line %d is %q, C tmux has %q", args, i+1, b, a)
				return
			}
		}
	}
	targets := []string{"one:0.0", "one:0.1", "one:0.2", "one:0.3", "one:0.4", "one:3", "two:0", "two:9", "group:0", "group:3"}
	for _, target := range targets {
		compare("display", "-a", "-p", "-t", target)
	}
	for _, list := range [][]string{
		{"ls"}, {"lsw", "-t", "one"}, {"lsw", "-a"}, {"lsp", "-t", "one:0"}, {"lsp", "-a"}, {"lsp", "-s", "-t", "one"}, {"lsc"}, {"lsb"}, {"lsk"},
	} {
		for _, flags := range [][]string{
			nil, {"-r"}, {"-O", "name"}, {"-O", "index", "-r"}, {"-O", "size"}, {"-O", "z", "-r"}, {"-O", "modifier"},
			{"-O", "order", "-r"}, {"-O", "wrong"}, {"-F", "#{line} #{session_name} #{window_index} #{pane_id}"},
		} {
			compare(slices.Concat(list, flags)...)
		}
	}
	for _, args := range [][]string{
		{"ls", "-f", "#{session_grouped}"}, {"lsp", "-t", "nothing"}, {"lsw", "-t", "nothing"}, {"lsc", "-t", "one"},
		{"lsk", "-N"}, {"lsk", "-Na"}, {"lsk", "-1"}, {"lsk", "-N", "-P", "x"}, {"lsk", "-T", "root"}, {"lsk", "-T", "nothing"},
		{"lsk", "C-b"}, {"lsk", "nothing"}, {"lsk", "F12"}, {"lscm"}, {"lscm", "-h"}, {"lscm", "-hh"}, {"lscm", "ls"},
		{"lscm", "list-"}, {"lscm", "nothing"}, {"showmsgs", "-J"}, {"showmsgs", "-T"},
	} {
		compare(args...)
	}
	for _, text := range []string{
		"#{W:#{window_index}#{window_flags}#{prev_window_index}#{next_window_index}#{next_@u}#{prev_@u} ,<#{window_index}>}",
		"#{W/n:#{window_name} }#{W/i:#{window_name} }#{W/r:#{window_name} }", "#{P:#{pane_index}#{pane_flags}#{pane_z} ,[#{pane_index}]}",
		"#{P/z:#{pane_index}}#{P/zr:#{pane_index}}", "#{S:#{W:#{P:#{pane_id}#{session_name}#{window_index} }}}",
		"#{S/n:#{session_name} ,[#{session_name}]}", "#{N/s:one}#{N/s:nothing}#{N/w:first}", "#{E:tree_mode_format}",
		"#{session_stack} #{session_group_list} #{window_linked_sessions_list}", "#{@u}#{@g}", "#{L:#{client_name}}",
		"#{pane_format}#{window_format}#{session_format}",
	} {
		for _, target := range []string{"one", "one:0.1", "one:3", "two", "group"} {
			compare("display", "-p", "-t", target, text)
		}
	}
	compare("display", "-v", "-p", "-t", "one", "#{W:#{window_index}}#{?a,b,c}")
	compare("showmsgs")
}
