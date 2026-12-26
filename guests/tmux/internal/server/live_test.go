//go:build linux

package server

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// feeder is the program of each pane. The test writes the output of the program
// into the terminal itself, so that it can split the bytes anywhere. The program
// keeps what tmux types.
const feeder = `stty raw -echo; : >"$HOME/ready$TMUX_PANE"; exec cat >>"$HOME/in$TMUX_PANE"`

// liveTmux is a server with a client in control mode.
type liveTmux struct {
	*oneTmux
	in      io.WriteCloser
	replies chan string
	ttys    map[string]string

	// outer is a C tmux with a pane that is the terminal of a second client,
	// or nil.
	outer    *liveTmux
	terminal string

	// mu guards what the client reads.
	mu     sync.Mutex
	notes  []string
	output map[string]string
	// seen and seenOutput are how much of them the last state has.
	seen       int
	seenOutput map[string]int
}

var (
	errGone   = errors.New("the server or its client is gone")
	errSilent = errors.New("the server does not reply")
)

// stops reports whether err says that the server of a program stopped.
func stops(err error, path string) bool {
	return (errors.Is(err, errGone) || errors.Is(err, errSilent)) && strings.HasPrefix(err.Error(), path)
}

// startLive starts a server and its client. The client ends with the test.
func startLive(t *testing.T, path string, options ...string) *liveTmux {
	t.Helper()
	l := &liveTmux{oneTmux: newTmux(t, path), replies: make(chan string, 16), output: make(map[string]string)}
	config := strings.Join([]string{
		"set -g automatic-rename off", "set -g window-size manual", "set -g default-size 40x12", "set -g history-limit 200",
		"set -g default-command '" + feeder + "'", "set -g status off", "set -g remain-on-exit off",
		strings.Join(options, "\n"),
	}, "\n")
	if err := os.WriteFile(filepath.Join(l.dir, "conf"), []byte(config+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	editor := filepath.Join(l.dir, "vi")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\n"+feeder+"\n"), 0o700); err != nil { //nolint:gosec // tmux runs it
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// A fault of C tmux leaves no core file.
	c := exec.CommandContext(ctx, "/bin/sh", "-c", `ulimit -c 0; exec "$0" "$@"`, path, "-Lformats", "-f", filepath.Join(l.dir, "conf"),
		"-C", "new-session", "-s", "s0", "-n", "first")
	c.Dir, c.Env = l.dir, append(l.env, "VISUAL="+editor)
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	l.in = in
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(l.replies)
		l.read(out)
	}()
	t.Cleanup(func() {
		_ = in.Close()
		cancel()
		<-done
		_ = c.Wait()
	})
	return l
}

// startTerminals starts both servers with a client in a terminal each. The
// terminals are panes of one C tmux.
func startTerminals(t *testing.T, reference, port string) ([2]*liveTmux, error) {
	t.Helper()
	outer := startLive(t, reference, "set -g focus-events on")
	var both [2]*liveTmux
	if _, err := outer.ask("refresh-client -f no-output"); err != nil {
		return both, err
	}
	for i, path := range []string{reference, port} {
		// The time between two keys must not matter.
		l := startLive(t, path, "set -g status on", "set -g status-right ''", "set -g mouse on", "set -g repeat-time 0",
			"set -g assume-paste-time 0", "set -g display-time 0", "set -g display-panes-time 0", "set -g status-interval 0",
			"set -gw automatic-rename off")
		both[i] = l
		if _, err := l.ask("refresh-client -f ignore-size"); err != nil {
			return both, err
		}
		attach := fmt.Sprintf("TMUX= TMUX_TMPDIR=%s exec %s -Lformats attach -t s0", l.dir, l.path)
		text, err := outer.ask("new-window -d -P -F '#{pane_id}' " + quoteAll([]string{attach}))
		if err != nil {
			return both, err
		}
		l.outer, l.terminal = outer, strings.TrimSpace(text)
	}
	return both, nil
}

// read takes the lines of the client: the replies, the output of each pane, and
// the other lines.
func (l *liveTmux) read(r io.Reader) {
	in := bufio.NewReader(r)
	var reply strings.Builder
	guard, asked := "", false
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		word, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		switch {
		case guard != "" && (word == "%end" || word == "%error") && rest == guard:
			text := reply.String()
			if word == "%error" {
				text = "error: " + text
			}
			if asked {
				l.replies <- text
			} else {
				l.note("reply " + text)
			}
			guard = ""
		case guard != "":
			reply.WriteString(line)
		case word == "%begin":
			guard, asked = rest, strings.HasSuffix(rest, " 1")
			reply.Reset()
		case word == "%output":
			pane, text, _ := strings.Cut(rest, " ")
			l.mu.Lock()
			l.output[pane] += text
			l.mu.Unlock()
		case word == "%subscription-changed":
			// A timer sends it, and can miss a value.
		default:
			l.note(strings.TrimSuffix(line, "\n"))
		}
	}
}

func (l *liveTmux) note(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notes = append(l.notes, text)
}

// replyLimit is how long a server can take for one command.
const replyLimit = 10 * time.Second

// ask runs one command in the client and returns its reply.
func (l *liveTmux) ask(line string) (string, error) {
	if _, err := io.WriteString(l.in, line+"\n"); err != nil {
		return "", errGone
	}
	select {
	case text, ok := <-l.replies:
		if !ok {
			return "", errGone
		}
		return text, nil
	case <-time.After(replyLimit):
		return "", errSilent
	}
}

// ready waits until the program of each pane runs, and finds the terminals.
func (l *liveTmux) ready() error {
	for range 400 {
		text, err := l.ask("list-panes -a -F '#{pane_id} #{pane_dead} #{pane_tty}'")
		if err != nil {
			return err
		}
		l.ttys = make(map[string]string)
		waits := false
		for line := range strings.Lines(text) {
			f := strings.Fields(line)
			if len(f) != 3 || f[1] == "1" {
				continue
			}
			l.ttys[f[0]] = f[2]
			if _, err := os.Stat(filepath.Join(l.dir, "ready"+f[0])); err != nil {
				waits = true
			}
		}
		if !waits {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return errors.New("the program of a pane does not start")
}

// write writes parts of the output of a program into the terminal of a pane.
func (l *liveTmux) write(pane string, parts []string) {
	f, err := os.OpenFile(l.ttys[pane], os.O_WRONLY|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_ = f.SetWriteDeadline(time.Now().Add(10 * time.Second))
	for i, part := range parts {
		if i > 0 {
			time.Sleep(time.Duration(i%3) * time.Millisecond)
		}
		if _, err := io.WriteString(f, part); err != nil {
			return
		}
	}
}

// liveChanging matches the variables that differ between two servers.
var liveChanging = regexp.MustCompile(`(?m)^(\w*(?:pid|tty|_path|time|activity|created|last_attached|duration|written|discarded|pending|output_generation|history_(?:all_)?bytes)|client_name)=.*$` +
	`|client-\d+|/dev/pts/\d+|/tmp/tmux-formats-\d+|/tmp/tmux\.\w+`)

// linkText is a hyperlink on the terminal. C tmux does not end one at a border,
// so the borders have one or not, by what it drew last (W280). blankEnd is the
// end of a line, which can have blank cells or none. startedText is a program in
// a tree, which shows the name from the time that something changed last.
var startedText, linkText, blankEnd = regexp.MustCompile(`: ((?:\x1b\[[0-9;]*m)*)(?:sh|stty|cat|tmux|vi)\b([^ \n]*) *`), regexp.MustCompile("(?m)\x1b]8;[^\x1b]*\x1b\\\\"), regexp.MustCompile("(?m) +$")

// state returns what the test compares.
func (l *liveTmux) state() (string, error) {
	var out strings.Builder
	list, err := l.ask("list-panes -a -F '" + stateFormat + "'")
	if err != nil {
		return "", err
	}
	out.WriteString(list)
	seen := make(map[string]bool)
	add := func(line string) {
		if err != nil {
			return
		}
		var text string
		text, err = l.ask(line)
		fmt.Fprintf(&out, "== %s\n%s", line, text)
	}
	for line := range strings.Lines(list) {
		pane := strings.Fields(line)[1]
		if seen[pane] {
			continue
		}
		seen[pane] = true
		add("display-message -a -p -t " + pane)
		add("capture-pane -e -p -S - -E - -t " + pane)
		add("capture-pane -e -p -a -q -t " + pane)
		add("capture-pane -e -p -M -q -t " + pane)
		typed, _ := os.ReadFile(filepath.Join(l.dir, "in"+pane))
		fmt.Fprintf(&out, "== typed into %s\n%q\n", pane, typed)
	}
	if l.outer != nil && err == nil {
		var shown string
		for _, line := range []string{"display-message -p -t %s '#{cursor_x},#{cursor_y} #{cursor_flag} #{cursor_shape} #{mouse_any_flag}'", "capture-pane -e -p -t %s"} {
			if shown, err = l.outer.ask(fmt.Sprintf(line, l.terminal)); err != nil {
				return "", err
			}
			shown = linkText.ReplaceAllString(startedText.ReplaceAllString(shown, ": ${1}program$2 "), "")
			fmt.Fprintf(&out, "== terminal\n%s", blankEnd.ReplaceAllString(shown, ""))
		}
	}
	add("list-buffers -F '#{buffer_name} #{buffer_size} #{buffer_sample}'")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen, l.seenOutput = len(l.notes), make(map[string]int)
	fmt.Fprintf(&out, "== notes\n%s\n", strings.Join(l.notes, "\n"))
	for _, pane := range slices.Sorted(func(yield func(string) bool) {
		for pane := range l.output {
			if !yield(pane) {
				return
			}
		}
	}) {
		if l.output[pane] == "" {
			continue
		}
		l.seenOutput[pane] = len(l.output[pane])
		fmt.Fprintf(&out, "== output of %s\n%s\n", pane, l.output[pane])
	}
	return liveChanging.ReplaceAllString(out.String(), "$1"), err
}

// forget drops the output that the last state had. What came later is for the
// next one.
func (l *liveTmux) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notes = l.notes[l.seen:]
	for pane, n := range l.seenOutput {
		l.output[pane] = l.output[pane][n:]
	}
	l.seen, l.seenOutput = 0, nil
}

// liveStep is one input: a command, or parts of the output of a program.
type liveStep struct {
	command string
	// outer is a command for the pane of the terminal, which %s stands for.
	outer string
	pane  string
	parts []string
}

func (s liveStep) String() string {
	if s.command+s.outer != "" {
		return s.command + s.outer
	}
	text := fmt.Sprintf("%s %q", s.pane, s.parts)
	if os.Getenv("TMUX_LIVE_SHORTEN") == "" && len(text) > 400 {
		text = text[:400] + "..."
	}
	return text
}

func (l *liveTmux) do(s liveStep) (string, error) {
	if s.outer != "" {
		_, err := l.outer.ask(fmt.Sprintf(s.outer, l.terminal))
		// The server reads the terminal at any time, and the next step must come
		// after it.
		time.Sleep(40 * time.Millisecond)
		return "", cmp.Or(err, l.ready())
	}
	if s.command == "" {
		l.write(s.pane, s.parts)
		time.Sleep(10 * time.Millisecond)
		return "", nil
	}
	if name, args, _ := strings.Cut(s.command, " "); strings.HasPrefix(name, "respawn-") && strings.HasPrefix(args, "-k ") {
		// The program starts again in this pane, or in the first of the window.
		_, target, _ := strings.Cut(args, "-t ")
		panes, err := l.ask("list-panes -F '#{pane_id}' -t " + target)
		if err != nil {
			return "", err
		}
		for _, pane := range strings.Fields(panes) {
			if name == "respawn-window" || pane == target {
				_ = os.Remove(filepath.Join(l.dir, "ready"+pane))
			}
		}
	}
	text, err := l.ask(s.command)
	if err != nil {
		return "", err
	}
	return liveChanging.ReplaceAllString(text, ""), l.ready()
}

// liveFault is a difference after a step.
type liveFault struct {
	step      int
	want, got string
}

func (f *liveFault) Error() string {
	want, got := strings.Split(f.want, "\n"), strings.Split(f.got, "\n")
	title := ""
	for i := range max(len(want), len(got)) {
		w, g := "nothing", "nothing"
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g && title == "== notes" {
			// The order of the notes says more than the first difference.
			return fmt.Sprintf("after step %d, notes\n got %q\nwant %q", f.step, notesOf(f.got), notesOf(f.want))
		}
		if w != g {
			at := 0
			for at < min(len(w), len(g)) && w[at] == g[at] {
				at++
			}
			at = max(0, at-200)
			cut := func(s string) string { return s[min(at, len(s)):min(at+500, len(s))] }
			return fmt.Sprintf("after step %d, %s\n got %q\nwant %q", f.step, title, cut(g), cut(w))
		}
		if strings.HasPrefix(w, "== ") {
			title = w
		}
	}
	return "no difference"
}

func notesOf(state string) string {
	_, notes, _ := strings.Cut(state, "== notes\n")
	notes, _, _ = strings.Cut(notes, "== ")
	return notes
}

// looksOutside reports whether a client of C tmux shows a place outside of the
// window. That happens when the cursor is above the window or to its left, and
// C tmux then does not draw all changes (W280). The offset is a huge number.
func (l *liveTmux) looksOutside() bool {
	if l.outer == nil {
		return false
	}
	text, err := l.ask("list-clients -F '#{window_offset_x} #{window_offset_y}'")
	return err == nil && slices.ContainsFunc(strings.Fields(text), func(n string) bool { return len(n) > 9 })
}

// redraw draws the whole terminal, if there is one.
func (l *liveTmux) redraw() error {
	if l.outer == nil {
		return nil
	}
	name, err := l.ask("list-clients -f '#{!:#{client_control_mode}}' -F '#{client_name}'")
	if err == nil && name != "" {
		_, err = l.ask("refresh-client -t " + strings.TrimSpace(name))
	}
	return err
}

// messageColour is in the status line of a client with a message or a prompt.
const messageColour = "48;2;184;134;11m"

// isStale draws the terminals again when only they differ, and reports whether
// the difference was not a fault of this tmux. It is not when C tmux left out a
// part of a change. While a message or a prompt holds the terminal, how much of
// the changes shows depends on the time, because a change that must wait draws
// the whole window.
func isStale(both [2]*liveTmux, states [2]string) bool {
	split := func(state string) (shown, rest string) {
		before, terminal, _ := strings.Cut(state, "== terminal")
		terminal, after, _ := strings.Cut(terminal, "== list-buffers")
		return strings.TrimSpace(terminal), before + after
	}
	var shown [2]string
	for _, l := range both {
		if l.outer == nil || l.redraw() != nil {
			return false
		}
	}
	time.Sleep(200 * time.Millisecond)
	var rest [2]string
	for i, l := range both {
		state, err := l.state()
		if err != nil {
			return false
		}
		shown[i], rest[i] = split(state)
	}
	if shown[0] != shown[1] || rest[0] != rest[1] {
		return false
	}
	last := shown[1][strings.LastIndexByte(shown[1], '\n')+1:]
	was, _ := split(states[1])
	return was == shown[1] || strings.Contains(last, messageColour)
}

// runLive gives each step that next returns to both servers, and compares them
// after it. It returns a *liveFault for a difference.
func runLive(both [2]*liveTmux, next func(state string) (liveStep, bool)) error {
	var states [2]string
	wait := 4 * time.Second
	if os.Getenv("TMUX_LIVE_SHORTEN") != "" {
		wait = time.Second
	}
	compare := func(n int) error {
		pause, drawn := time.Millisecond, false
		for end := time.Now().Add(wait); ; {
			var err error
			for i, l := range both {
				if states[i], err = l.state(); err != nil {
					return fmt.Errorf("%s after step %d: %w", l.path, n, err)
				}
			}
			if states[0] == states[1] {
				both[0].forget()
				both[1].forget()
				// Both can leave the same part of a terminal as it was. The next
				// step does not start with it.
				return cmp.Or(both[0].redraw(), both[1].redraw())
			}
			if time.Now().After(end) {
				if !drawn && isStale(both, states) {
					drawn = true
					// The next step draws from the same state again.
					end = time.Now().Add(wait)
					continue
				}
				return &liveFault{n, states[0], states[1]}
			}
			time.Sleep(pause)
			pause = min(2*pause, 200*time.Millisecond)
		}
	}
	for _, l := range both {
		if err := l.ready(); err != nil {
			return err
		}
	}
	for n := 0; ; n++ {
		if both[0].looksOutside() {
			return nil
		}
		if err := compare(n - 1); err != nil {
			return err
		}
		step, ok := next(states[0])
		if !ok {
			return nil
		}
		var replies [2]string
		var errs [2]error
		for i, l := range both {
			if replies[i], errs[i] = l.do(step); errs[i] != nil {
				errs[i] = fmt.Errorf("%s after step %d: %w", l.path, n, errs[i])
			}
		}
		if stops(errs[0], "") && errors.Is(errs[1], errors.Unwrap(errs[0])) {
			// Both end, or a prompt holds the queue of the client in both.
			return nil
		}
		if err := cmp.Or(errs[0], errs[1]); err != nil {
			return err
		}
		if replies[0] == "" && replies[1] == "error: no space for a new pane\n" {
			// C tmux splits a floating pane that has no room, and its layout is
			// then broken (W280).
			return nil
		}
		if replies[0] != replies[1] {
			return &liveFault{n, "== reply\n" + replies[0], "== reply\n" + replies[1]}
		}
	}
}

// liveGenerator makes random steps.
type liveGenerator struct {
	commandGenerator
	output   oracletest.Output
	terminal bool
}

// client returns a step for the terminal of a client: a size, a key or the
// mouse.
func (g *liveGenerator) client() liveStep {
	at := func(n int) string { return strconv.Itoa(1 + g.IntN(n)) }
	switch g.IntN(8) {
	case 0:
		return liveStep{outer: "resize-window -t %s -x " + strconv.Itoa(8+g.IntN(80)) + " -y " + strconv.Itoa(4+g.IntN(30))}
	case 1, 2:
		x, y := at(40), at(12)
		press := g.one("\x1b[<0;"+x+";"+y+"M", "\x1b[<2;"+x+";"+y+"M", "\x1b[<64;"+x+";"+y+"M", "\x1b[<65;"+x+";"+y+"M")
		text := press
		if !strings.HasPrefix(press, "\x1b[<6") {
			button := press[3:4]
			if g.IntN(2) == 0 {
				x, y = at(40), at(12)
				text += "\x1b[<" + g.one("32", "34") + ";" + x + ";" + y + "M"
			}
			text += "\x1b[<" + button + ";" + x + ";" + y + "m"
		}
		return liveStep{outer: "send-keys -t %s -l " + quoteAll([]string{text})}
	case 3, 4, 5:
		// C-b C is left out. C tmux draws that list higher than a small pane.
		return liveStep{outer: "send-keys -t %s C-b " + g.one("Up", "Down", "Left", "Right", "o", "z", "w", "s", "\\;", "n", "p", "l", "c", "%%", "'\"'", "[", "]", "PPage",
			"Space", "!", "M-1", "M-5", "q", "t", ",", "i", "m", "?", "=", "'{'", "'}'", "E", "C-Up", "M-Left", "'*'", "'@'", "~")}
	}
	return liveStep{outer: "send-keys -t %s " + g.one("q", "Escape", "Enter", "a", "Up", "Down", "Left", "C-c", "'some text' BSpace", "é", "F3", "C-Right", "g", "G", "/", "t", "h", "BTab", "C-u")}
}

func (g *liveGenerator) step(state string) liveStep {
	var panes []string
	windows := make(map[string]bool)
	for line := range strings.Lines(state) {
		if f := strings.Fields(line); len(f) > 10 && strings.HasPrefix(f[1], "%") {
			panes = append(panes, f[1])
			windows[f[2]] = true
		} else if strings.HasPrefix(line, "== ") {
			break
		}
	}
	pane := g.one(panes...)
	if g.terminal && g.IntN(3) == 0 {
		return g.client()
	}
	switch n := g.IntN(20); {
	case n < 12:
		var text strings.Builder
		for range 1 + g.IntN(8) {
			text.WriteString(g.part())
		}
		return liveStep{pane: pane, parts: g.split(text.String())}
	case n < 15:
		return liveStep{command: g.other(pane)}
	}
	args := g.command(state)
	if args[0] == "kill-window" && len(windows) < 2 {
		// Each window in the list can be the same one, and the server ends with
		// the last.
		return liveStep{command: "list-windows -a"}
	}
	switch args[len(args)-1] {
	case "exec sleep 1000":
		// An empty pane that starts again without a command ends at once.
		args[len(args)-1] = feeder
	case "":
		if g.IntN(4) > 0 {
			args = args[:len(args)-1]
		}
	}
	return liveStep{command: quoteAll(args)}
}

func quoteAll(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " '\"#;${}~\\>") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		quoted = append(quoted, a)
	}
	return strings.Join(quoted, " ")
}

// part returns a part of the output of a program. Some hold a picture.
func (g *liveGenerator) part() string {
	switch g.IntN(30) {
	case 3, 4, 5, 6:
		return g.lines()
	case 0:
		var s strings.Builder
		s.WriteString("\x1bPq")
		for range 1 + g.IntN(4) {
			fmt.Fprintf(&s, "#%d;2;%d;%d;%d", g.IntN(4), g.IntN(101), g.IntN(101), g.IntN(101))
			fmt.Fprintf(&s, "!%d%c%s", 1+g.IntN(60), '?'+rune(g.IntN(64)), g.one("$", "-", "-"))
		}
		return s.String() + "\x1b\\"
	case 1:
		w, h := 1+g.IntN(30), 1+g.IntN(30)
		data := bytes.Repeat([]byte{byte(g.IntN(256)), 0, 255}, w*h)
		return fmt.Sprintf("\x1b_Ga=%s,f=24,s=%d,v=%d%s;%s\x1b\\", g.one("T", "T", "t"), w, h,
			g.one("", ",i=1", ",i=2,q=1", ",c=4,r=2", ",C=1", ",z=-1", ",i=1,p=3"), base64.StdEncoding.EncodeToString(data))
	case 2:
		return "\x1b_G" + g.one("a=d", "a=d,d=A", "a=d,d=i,i=1", "a=p,i=1", "a=p,i=2,c=3,r=3", "a=d,d=I,i=2", "a=q,i=9,s=1,v=1,f=24;AAAA") + "\x1b\\"
	}
	return g.output.Part()
}

// lines returns lines of words, which wrap and scroll into the history.
func (g *liveGenerator) lines() string {
	var s strings.Builder
	for range 1 + g.IntN(20) {
		for range g.IntN(12) {
			s.WriteString(g.one("word ", "a", " ", "longer-word", "\t", "漢字", "é", "e\u0301", "👩\u200d🚀", "🇩🇪", "\x1b[3%dm", "\x1b[48;5;%dm", "\x1b[m", "x\x1b[K",
				"\x1b]8;;http://a/%d\x1b\\link\x1b]8;;\x1b\\"))
		}
		s.WriteString(g.one("\r\n", "\r\n", "\r\n", "\n", ""))
	}
	return strings.ReplaceAll(s.String(), "%d", strconv.Itoa(g.IntN(8)))
}

// split cuts a text at random places.
func (g *liveGenerator) split(text string) []string {
	var parts []string
	for text != "" {
		n := len(text)
		if g.IntN(3) > 0 {
			n = 1 + g.IntN(n)
		}
		parts, text = append(parts, text[:n]), text[n:]
	}
	return parts
}

// other returns a command that commandGenerator does not have.
func (g *liveGenerator) other(pane string) string {
	number := func(n int) string { return strconv.Itoa(1 + g.IntN(n)) }
	switch g.IntN(20) {
	case 15:
		return "refresh-client -f " + g.one("no-output", "'!no-output'", "new-layouts", "'!new-layouts'", "ignore-size", "'!ignore-size'")
	case 16:
		return "refresh-client -A '" + pane + ":" + g.one("on", "off", "pause", "continue", "continue") + "'"
	case 17:
		return g.one("new-session -d -s other", "new-session -d -s group -t s0", "switch-client -t other", "switch-client -t s0", "switch-client -t group",
			"kill-session -t other", "rename-session -t other more", "switch-client -n", "attach-session -t group", "kill-session -t group")
	case 18:
		return g.one("display-message -t "+pane+" '#{pane_id} text'", "select-layout -t "+pane+" main-horizontal-mirrored", "swap-pane -d -s "+pane,
			"pipe-pane -t "+pane+" 'cat >/dev/null'", "respawn-pane -t "+pane, "set-window-option -t "+pane+" window-size "+g.one("latest", "manual", "smallest"),
			"list-keys -T copy-mode-vi v", "set-hook -t "+pane+" pane-resized 'set-buffer -b #{hook_width}'", "resize-window -A -t "+pane, "choose-tree -t "+pane,
			"clock-mode -t "+pane, "send-keys -t "+pane+" q")
	case 0, 1:
		return "resize-window -t " + pane + " -x " + number(90) + " -y " + number(30)
	case 2:
		return quoteAll(append(g.some([]string{"capture-pane", "-p", "-t", pane}, "-e", "-C", "-J", "-N", "-T", "-P", "-L", "-F"),
			"-S", g.one("-", "0", "-5", "3"), "-E", g.one("-", "0", "5", "-2")))
	case 3:
		return "clear-history -t " + pane + g.one("", " -H")
	case 4:
		return "send-keys -t " + pane + " " + g.one("a b C-c", "Up F5 M-x", "-l 'same old'", "-R", "-H 1b 5b 41", "C-M-S-Left Home KPEnter", "'é' BSpace DC")
	case 5:
		return "set-buffer " + g.one("text", "-a -b buffer0 more", "'é\t漢'", "-n named", "''")
	case 6:
		return "paste-buffer -t " + pane + g.one("", " -p", " -r", " -d", " -s x", " -S")
	case 7:
		return "copy-mode -t " + pane + g.one("", " -u", " -e", " -q", " -H")
	case 8, 9, 10:
		return "send-keys -t " + pane + g.one("", "", " -N 3") + " -X " + g.one("cursor-up", "cursor-left", "begin-selection", "copy-selection",
			"page-up", "halfpage-up", "history-top", "search-backward o", "search-forward t", "select-word", "cancel", "next-word", "previous-word",
			"rectangle-toggle", "copy-pipe-and-cancel", "end-of-line", "scroll-down", "refresh-from-pane", "copy-end-of-line")
	case 11, 12, 13:
		o := liveOptions[g.IntN(len(liveOptions))]
		return "set-option " + o[0] + g.one("", "", " -u") + " -t " + pane + " " + o[1] + " " + g.one(o[2:]...)
	case 14:
		return "link-window -d -s " + pane + " -t s0:" + g.one("5", "8")
	}
	return g.one("refresh-client -C "+number(90)+"x"+number(30), "refresh-client -B 'x:"+pane+":#{pane_width}'", "list-windows -a", "refresh-client -r "+pane+":'\x1b]11;rgb:1111/2222/3333\x1b\\'",
		"delete-buffer", "show-options -A -p -t "+pane, "list-panes -s -F '#{pane_format} #{line}'")
}

// liveOptions are flags, an option, and some of its values.
var liveOptions = [][]string{
	{"-s", "set-clipboard", "on", "off", "external"}, {"-s", "extended-keys", "on", "off", "always"},
	{"-s", "extended-keys-format", "csi-u", "xterm"}, {"-s", "variation-selector-always-wide", "on", "off"},
	{"-s", "backspace", "C-h", "C-?"}, {"-s", "get-clipboard", "buffer", "off"},
	{"-w", "main-pane-width", "10", "50%"}, {"-w", "main-pane-height", "3", "80%"}, {"-w", "pane-border-status", "top", "bottom", "off"},
	{"-w", "pane-scrollbars", "on", "modal", "off"}, {"-w", "pane-scrollbars-position", "left", "right"},
	{"-w", "mode-keys", "vi", "emacs"}, {"-w", "wrap-search", "on", "off"}, {"-w", "tiled-layout-max-columns", "1", "0"},
	{"-w", "synchronize-panes", "on", "off"}, {"-p", "alternate-screen", "on", "off"}, {"-p", "allow-rename", "on", "off"},
	{"-p", "allow-set-title", "on", "off"}, {"-p", "allow-passthrough", "on", "off", "all"}, {"-p", "scroll-on-clear", "on", "off"},
	{"-p", "cursor-style", "bar", "blinking-block", "default"}, {"-p", "window-style", "bg=red", "fg=blue", "default"},
	{"-w", "monitor-activity", "on", "off"}, {"-w", "monitor-bell", "on", "off"}, {"-w", "allow-set-title", "on", "off"},
	{"-w", "pane-border-indicators", "off", "both"}, {"-w", "aggressive-resize", "on", "off"}, {"-w", "pane-border-lines", "none", "double"},
	{"-g", "history-limit", "5", "50", "0"}, {"-g", "visual-bell", "on", "both", "off"}, {"-g", "base-index", "1", "0"}, {"-g", "renumber-windows", "on", "off"},
	{"-w", "pane-base-index", "1", "0"}, {"-g", "detach-on-destroy", "off"}, {"-g", "focus-events", "on", "off"},
	{"-p", "pane-colours[1]", "red", "'#010203'"}, {"-p", "remain-on-exit", "on", "off"},
}

// liveRuns returns the first seed, their number and the number of steps. The
// variable TMUX_LIVE has others for a longer run, as in TMUX_LIVE="100 20 200".
func liveRuns() (first uint64, seeds, steps int) {
	first, seeds, steps = 1, 3, 40
	if v := os.Getenv("TMUX_LIVE"); v != "" {
		fmt.Sscan(v, &first, &seeds, &steps) //nolint:errcheck // a value that is no number keeps the default
	}
	return first, seeds, steps
}

// TestSameInput gives C tmux and this tmux the same output of programs, commands
// and sizes, and compares after each step what the panes hold, the formats, what
// the programs read, and what a client in control mode reads (W272).
//
// With TMUX_LIVE_SHORTEN=1, a fault shows the few steps that make it, and with
// TMUX_LIVE_SHORTEN=reference also the end of C tmux by a fault of its own.
func TestSameInput(t *testing.T) {
	t.Parallel()
	compareLive(t, false)
}

// TestSameTerminal is TestSameInput with one more client in a terminal. It also
// gives the terminal the same keys and sizes, and compares what it shows.
func TestSameTerminal(t *testing.T) {
	t.Parallel()
	compareLive(t, true)
}

// TestSameSteps gives both servers with a terminal the steps that showed a fault.
func TestSameSteps(t *testing.T) {
	t.Parallel()
	reference, port := oracletest.Program(t), build(t)
	for _, test := range []struct {
		name  string
		steps []liveStep
	}{
		{"line with an image that wraps no more", []liveStep{
			{command: "resize-window -t %0 -x 60 -y 12"},
			{pane: "%0", parts: []string{strings.Repeat("x", 50) + "\x1bPq#1;2;50;50;50!20~\x1b\\", strings.Repeat("y", 6)}},
			{command: "resize-window -t %0 -x 30 -y 12"},
			{pane: "%0", parts: []string{"\x1bPq#1;2;50;50;50!20~\x1b\\"}},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := replay(t, func(t *testing.T) ([2]*liveTmux, error) { return startTerminals(t, reference, port) }, test.steps)
			if err != nil {
				t.Error(err)
			}
		})
	}
}

// TestSocketModesAgreeWithC deletes the socket of a server with a client and
// makes it again with SIGUSR1. The mode of the socket shows whether a client is
// attached.
func TestSocketModesAgreeWithC(t *testing.T) {
	t.Parallel()
	modes := func(path string) (out []string) {
		l := startLive(t, path)
		text, err := l.ask("display-message -p '#{pid} #{socket_path}'")
		if err != nil {
			t.Fatal(err)
		}
		pid, socket := 0, ""
		if _, err := fmt.Sscan(text, &pid, &socket); err != nil || pid <= 1 {
			t.Fatalf("the server is %q: %v", text, err)
		}
		// Each new command is a client, which the server takes only after it set
		// the mode.
		add := func(attached string) {
			for range 200 {
				if strings.TrimSpace(l.run(t, "list-sessions", "-F", "#{session_attached}")) == attached {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			st, err := os.Stat(socket)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, st.Mode().Perm().String())
		}
		add("1")
		if err := os.Remove(socket); err != nil {
			t.Fatal(err)
		}
		if err := unix.Kill(pid, unix.SIGUSR1); err != nil {
			t.Fatal(err)
		}
		add("1")
		l.run(t, "detach-client", "-s", "s0")
		add("0")
		return out
	}
	want, got := modes(oracletest.Program(t)), modes(build(t))
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// livePair starts the two servers.
type livePair func(t *testing.T) ([2]*liveTmux, error)

func compareLive(t *testing.T, terminal bool) {
	t.Helper()
	reference, port := oracletest.Program(t), build(t)
	start := func(t *testing.T) ([2]*liveTmux, error) {
		if terminal {
			return startTerminals(t, reference, port)
		}
		return [2]*liveTmux{startLive(t, reference), startLive(t, port)}, nil
	}
	first, seeds, steps := liveRuns()
	for i := range seeds {
		seed := first + uint64(i)
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 3)) //nolint:gosec // the test needs the same steps each time
			g := &liveGenerator{commandGenerator{r}, oracletest.Output{Rand: r}, terminal}
			history := make([]liveStep, 0, steps)
			both, err := start(t)
			if err == nil {
				err = runLive(both, func(state string) (liveStep, bool) {
					if len(history) == steps {
						return liveStep{}, false
					}
					history = append(history, g.step(state))
					return history[len(history)-1], true
				})
			}
			if err == nil {
				return
			}
			for range 2 {
				if _, again := replay(t, start, history); again == nil {
					// The two servers read at different times, which can matter once.
					t.Logf("seed %d: another run has no fault: %v", seed, err)
					return
				}
			}
			crash := stops(err, reference)
			if crash && os.Getenv("TMUX_LIVE_SHORTEN") != "reference" {
				// Some commands end C tmux with a fault. The steps before count.
				t.Logf("seed %d: %v: %v", seed, err, history[len(history)-1])
				return
			}
			if os.Getenv("TMUX_LIVE_SHORTEN") != "" {
				history, err = shorten(t, start, history, err, crash)
			}
			var text strings.Builder
			for i, s := range history[max(0, len(history)-30):] {
				fmt.Fprintf(&text, "\n%d %s", max(0, len(history)-30)+i, s)
			}
			t.Errorf("seed %d: %v%s", seed, err, text.String())
		})
	}
}

// replay runs steps again, with new servers.
func replay(t *testing.T, start livePair, steps []liveStep) (both [2]*liveTmux, err error) {
	t.Helper()
	t.Run("again", func(t *testing.T) {
		if both, err = start(t); err != nil {
			return
		}
		i := 0
		err = runLive(both, func(string) (liveStep, bool) {
			if i++; i > len(steps) {
				return liveStep{}, false
			}
			return steps[i-1], true
		})
	})
	return both, err
}

// shorten leaves out steps while a fault stays: the end of C tmux with crash,
// and otherwise a difference or the end of this tmux.
func shorten(t *testing.T, start livePair, steps []liveStep, fault error, crash bool) ([]liveStep, error) {
	t.Helper()
	fails := func(list []liveStep) error {
		both, err := replay(t, start, list)
		var f *liveFault
		if crash && stops(err, both[0].path) || !crash && (errors.As(err, &f) || stops(err, both[1].path)) {
			return err
		}
		return nil
	}
	const most = 70
	runs := 0
	for size := cmp.Or(len(steps)/2, 1); size > 0 && runs < most; size /= 2 {
		for i := 0; i < len(steps) && runs < most; {
			list := slices.Concat(steps[:i], steps[min(len(steps), i+size):])
			runs++
			if err := fails(list); err != nil {
				steps, fault = list, err
			} else {
				i += size
			}
		}
	}
	return steps, fault
}
