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

	// mu guards what the client reads.
	mu     sync.Mutex
	notes  []string
	output map[string]string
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
func startLive(t *testing.T, path string) *liveTmux {
	t.Helper()
	l := &liveTmux{oneTmux: newTmux(t, path), replies: make(chan string, 16), output: make(map[string]string)}
	config := strings.Join([]string{
		"set -g automatic-rename off", "set -g window-size manual", "set -g default-size 40x12", "set -g history-limit 200",
		"set -g default-command '" + feeder + "'", "set -g status off", "set -g remain-on-exit off",
	}, "\n")
	if err := os.WriteFile(filepath.Join(l.dir, "conf"), []byte(config+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// A fault of C tmux leaves no core file.
	c := exec.CommandContext(ctx, "/bin/sh", "-c", `ulimit -c 0; exec "$0" "$@"`, path, "-Lformats", "-f", filepath.Join(l.dir, "conf"),
		"-C", "new-session", "-s", "s0", "-n", "first")
	c.Dir, c.Env = l.dir, l.env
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
	`|client-\d+|/tmp/tmux-formats-\d+`)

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
	add("list-buffers -F '#{buffer_name} #{buffer_size} #{buffer_sample}'")
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(&out, "== notes\n%s\n", strings.Join(l.notes, "\n"))
	for _, pane := range slices.Sorted(func(yield func(string) bool) {
		for pane := range l.output {
			if !yield(pane) {
				return
			}
		}
	}) {
		fmt.Fprintf(&out, "== output of %s\n%s\n", pane, l.output[pane])
	}
	return liveChanging.ReplaceAllString(out.String(), "$1"), err
}

// forget drops the output that was compared.
func (l *liveTmux) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notes = nil
	clear(l.output)
}

// liveStep is one input: a command, or parts of the output of a program.
type liveStep struct {
	command string
	pane    string
	parts   []string
}

func (s liveStep) String() string {
	if s.command != "" {
		return s.command
	}
	text := fmt.Sprintf("%s %q", s.pane, s.parts)
	if os.Getenv("TMUX_LIVE_SHORTEN") == "" && len(text) > 400 {
		text = text[:400] + "..."
	}
	return text
}

func (l *liveTmux) do(s liveStep) (string, error) {
	if s.command == "" {
		l.write(s.pane, s.parts)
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

// runLive gives each step that next returns to both servers, and compares them
// after it. It returns a *liveFault for a difference.
func runLive(t *testing.T, both [2]*liveTmux, next func(state string) (liveStep, bool)) error {
	t.Helper()
	var states [2]string
	compare := func(n int) error {
		pause := time.Millisecond
		for end := time.Now().Add(4 * time.Second); ; {
			var err error
			for i, l := range both {
				if states[i], err = l.state(); err != nil {
					return fmt.Errorf("%s after step %d: %w", l.path, n, err)
				}
			}
			if states[0] == states[1] {
				both[0].forget()
				both[1].forget()
				return nil
			}
			if time.Now().After(end) {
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
	output oracletest.Output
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
	reference, port := oracletest.Program(t), build(t)
	first, seeds, steps := liveRuns()
	for i := range seeds {
		seed := first + uint64(i)
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 3)) //nolint:gosec // the test needs the same steps each time
			g := &liveGenerator{commandGenerator{r}, oracletest.Output{Rand: r}}
			history := make([]liveStep, 0, steps)
			err := runLive(t, [2]*liveTmux{startLive(t, reference), startLive(t, port)}, func(state string) (liveStep, bool) {
				if len(history) == steps {
					return liveStep{}, false
				}
				history = append(history, g.step(state))
				return history[len(history)-1], true
			})
			if err == nil {
				return
			}
			crash := stops(err, reference)
			if crash && os.Getenv("TMUX_LIVE_SHORTEN") != "reference" {
				// Some commands end C tmux with a fault. The steps before count.
				t.Logf("seed %d: %v: %v", seed, err, history[len(history)-1])
				return
			}
			if os.Getenv("TMUX_LIVE_SHORTEN") != "" {
				history, err = shorten(t, reference, port, history, err, crash)
			}
			var text strings.Builder
			for i, s := range history[max(0, len(history)-30):] {
				fmt.Fprintf(&text, "\n%d %s", max(0, len(history)-30)+i, s)
			}
			t.Errorf("seed %d: %v%s", seed, err, text.String())
		})
	}
}

// shorten leaves out steps while a fault stays: the end of C tmux with crash,
// and otherwise a difference or the end of this tmux.
func shorten(t *testing.T, reference, port string, steps []liveStep, fault error, crash bool) ([]liveStep, error) {
	t.Helper()
	fails := func(list []liveStep) error {
		var err error
		t.Run("shorten", func(t *testing.T) {
			i := 0
			err = runLive(t, [2]*liveTmux{startLive(t, reference), startLive(t, port)}, func(string) (liveStep, bool) {
				if i++; i > len(list) {
					return liveStep{}, false
				}
				return list[i-1], true
			})
		})
		var f *liveFault
		if crash && stops(err, reference) || !crash && (errors.As(err, &f) || stops(err, port)) {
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
