//go:build (unix || windows) && !wasip2 && !tinygo && !no_applets

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/ptytest"
)

// screen is a terminal with hail in it, and what it showed.
type screen struct {
	*ptytest.Terminal
	t *testing.T

	mu   sync.Mutex
	text []byte
	done chan struct{}
}

// controls matches the sequences that a program and the console of Windows
// write between the text.
var controls = regexp.MustCompile(`\x1b\[[0-9;?>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Z]|\x1b[=>78M]`)

// hailInTerminal runs the test binary as hail -c script in a terminal of its
// own, in the directory dir. Its standard files are the terminal. PATH holds no
// program, so that the applets of hail run.
func hailInTerminal(t *testing.T, dir, script string) *screen {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); strings.ToUpper(name) {
		case "PATH", "TERM", "LC_ALL", "LANG", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "DISPLAY", "WAYLAND_DISPLAY", "MORE", "LESS":
		default:
			env = append(env, kv)
		}
	}
	env = append(env, asHail+"=1", "PATH="+filepath.Join(dir, "none"), "TERM=xterm", "LC_ALL=C.UTF-8")
	name := "hail"
	if runtime.GOOS == "openbsd" {
		// OpenBSD finds the file of a process only through this name, and a
		// child of the script starts it again.
		name = self
	}
	p, err := ptytest.Start(ptytest.Command{
		Path: self, Args: []string{name, "-c", script}, Dir: dir, Env: env,
		Size: ptytest.Size{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Skipf("the system gives no terminal: %v", err)
	}
	s := &screen{Terminal: p, t: t, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			s.mu.Lock()
			if len(s.text) < 1<<20 {
				s.text = append(s.text, b[:n]...)
			}
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = p.Close() })
	return s
}

// shown returns what the terminal showed, without its sequences and its
// blanks: the console of Windows can move the cursor where the program wrote
// a blank.
func (s *screen) shown() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(strings.Fields(controls.ReplaceAllString(string(s.text), "")), "")
}

// raw returns what the terminal showed as it is, for a message.
func (s *screen) raw() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.text)
}

// expect waits until the terminal showed want, which holds no blank.
func (s *screen) expect(want string) {
	s.t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(s.shown(), want) {
			return
		}
	}
	s.t.Fatalf("the terminal does not show %q: %q", want, s.raw())
}

// keys types text.
func (s *screen) keys(text string) {
	s.t.Helper()
	if _, err := s.Write([]byte(text)); err != nil {
		s.t.Fatal(err)
	}
}

// end waits for the end of hail and of its output.
func (s *screen) end() ptytest.Status {
	s.t.Helper()
	type result struct {
		status ptytest.Status
		err    error
	}
	ended := make(chan result, 1)
	go func() {
		st, err := s.Wait()
		ended <- result{st, err}
	}()
	var r result
	select {
	case r = <-ended:
	case <-time.After(limit):
		s.t.Fatalf("hail did not end: %q", s.raw())
	}
	if r.err != nil {
		s.t.Fatal(r.err)
	}
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		// On Linux, a process that hail left can keep the terminal open.
	}
	return r.status
}

// step is a text that the terminal must show, and the keys to type then.
type step struct {
	show, keys string
}

// TestDevTTY opens /dev/tty in a terminal, while the standard files are other
// files. On Windows the terminal is a console, and hail gives it the name
// (W329). The other systems show that the scripts are right.
func TestDevTTY(t *testing.T) {
	for _, tt := range []struct {
		name, script string
		steps        []step
		// want is a text that the terminal shows at the end, and never is one
		// that it does not show, or "".
		want, never string
		// late is true for a program that turns the echo off after its prompt. The
		// kernel of Unix can echo the keys before that. The console of Windows
		// echoes them when the program reads them.
		late bool
	}{
		{
			name:   "read",
			script: `echo go: >/dev/tty; echo no | { read x </dev/tty; echo "got<$x>${#x}" >/dev/tty; } >/dev/null`,
			steps:  []step{{"go:", "yes\r"}}, want: "got<yes>3",
		},
		{
			name:   "read and write",
			script: `exec 3<>/dev/tty; echo go: >&3; read x <&3; echo next: >&3; read y <&3; echo "got<$x$y>" >&3`,
			steps:  []step{{"go:", "yes\r"}, {"next:", "no\r"}}, want: "got<yesno>",
		},
		{
			name:   "read of the standard input",
			script: `echo go:; read x; echo "got<$x>${#x}"`,
			steps:  []step{{"go:", "yes\r"}}, want: "got<yes>3",
		},
		{
			name:   "escape sequences and UTF-8",
			script: `printf '\033[1mb\303\251\342\202\254old\033[0m:end\n' >/dev/tty`,
			want:   "bé€old:end", never: "[1m",
		},
		{
			name: "tests",
			script: `[ -e /dev/tty ] && [ -c /dev/tty ] && [ -r /dev/tty ] && [ -w /dev/tty ] && [ ! -f /dev/tty ] && [ ! -s /dev/tty ] &&
				[ -t 0 ] </dev/tty && [ -t 1 ] >/dev/tty && [ -t 5 ] 5<>/dev/tty && [ /dev/tty -ef /dev/tty ] && echo all:right`,
			want: "all:right",
		},
		{
			name:   "ls",
			script: `ls -l /dev/tty | { read mode rest; echo "mode<${mode%%[.+@]}>"; }`,
			want:   "mode<crw-",
		},
		{
			name:   "tee and cat",
			script: `echo go: | tee /dev/tty >/dev/null; head -n 1 /dev/tty | tr a-z A-Z`,
			steps:  []step{{"go:", "yes\r"}}, want: "YES",
		},
		{
			name:   "stdin of a child",
			script: `echo go:; "$BASH" -c '[ -t 0 ] && read x && echo "got<$x>${#x}"' </dev/tty`,
			steps:  []step{{"go:", "yes\r"}}, want: "got<yes>3",
		},
		{
			name:   "both files of a child",
			script: `"$BASH" -c '[ -t 0 ] && [ -t 1 ] && echo go: && read x && echo "got<$x>"' <>/dev/tty >&0 2>&0`,
			steps:  []step{{"go:", "yes\r"}}, want: "got<yes>",
		},
		{
			name:   "xargs -p",
			script: `echo a | xargs -p echo got:`,
			steps:  []step{{"?...", "y\r"}}, want: "got:a",
		},
		{
			name:   "xargs -o",
			script: `echo a | xargs -o "$BASH" -c 'echo go:; read x; echo "got<$x>"'`,
			steps:  []step{{"go:", "yes\r"}}, want: "got<yes>",
		},
		{
			name:   "cpio --rename",
			script: `echo text >f; echo f | cpio -o --quiet >a; rm f; echo go:; cpio -i --rename --quiet <a; ls`,
			steps:  []step{{"go:", "other\r"}}, want: "aother",
		},
		{
			name:   "ssh-keygen",
			script: `ssh-keygen -q -t ed25519 -C c -f k </dev/null >/dev/null && ssh-keygen -y -P hidden1 -f k >/dev/null && echo opened`,
			steps:  []step{{"passphrase", "hidX\x7fden1\r"}, {"again", "hidden1\r"}}, want: "opened", never: "hid",
		},
		{
			name:   "7z",
			script: `echo text >f; 7z a -p a.7z f && 7z t -phidden1 a.7z >/dev/null && echo opened`,
			steps:  []step{{"password:", "hidden1\r"}}, want: "opened", never: "hid", late: true,
		},
		{
			name:   "less",
			script: `seq 100 | less; echo after:less`,
			steps:  []step{{"23", "G"}, {"100", "q"}}, want: "after:less",
		},
		{
			name:   "more",
			script: `seq 100 | more; echo after:more`,
			steps:  []step{{"--More--", "q"}}, want: "after:more",
		},
		{
			name:   "nano",
			script: `echo some:text >f; echo no | nano f; echo after:nano`,
			steps:  []step{{"some:text", "\x18"}}, want: "after:nano",
		},
		{
			name:   "names of descriptors",
			script: `echo a >/dev/stdout; echo b >/dev/stderr; echo c >/dev/fd/1; echo d | cat /dev/stdin /dev/fd/0`,
			want:   "abcd",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := hailInTerminal(t, t.TempDir(), tt.script)
			for _, st := range tt.steps {
				s.expect(st.show)
				s.keys(st.keys)
			}
			s.expect(tt.want)
			if st := s.end(); !st.Success() {
				t.Errorf("hail ended with %v: %q", st, s.raw())
			}
			if tt.never != "" && (!tt.late || runtime.GOOS == "windows") && strings.Contains(s.shown(), tt.never) {
				t.Errorf("the terminal shows %q: %q", tt.never, s.raw())
			}
		})
	}
}
