//go:build linux

package app

// This file drives hail on a pseudo-terminal, for the tests of the
// interactive shell in repl_linux_test.go. A pseudo-terminal is a pair of
// descriptors that acts as a terminal for another program: hail reads and
// writes the follower side, and the test reads and writes the leader side.
//
// The design comes from the capture package of usql and of rline. It
// differs in three ways. A step waits for a text, such as the next prompt,
// and not only for a quiet time, so that a slow machine gives the same
// transcript. The test keeps a model of the screen, and the golden file
// holds the screen after each step and not the bytes, so that two ways to
// draw the same line give the same transcript. And every wait uses poll(2),
// with no goroutine and no deadline, so that the same code runs under
// TinyGo.

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/proc"
	"golang.org/x/sys/unix"
)

// The limits of a recording.
const (
	// stepLimit is the longest that one step waits for its text.
	stepLimit = 10 * time.Second
	// sessionLimit is the longest that a whole session runs. The child is
	// killed at the end, whatever it does.
	sessionLimit = 60 * time.Second
	// settle is how long the terminal must stay quiet after the text of a
	// step came, so that the editor finishes the line that it draws.
	settle = 150 * time.Millisecond
)

// Keys that a terminal sends.
const (
	keyEnter     = "\r"
	keyTab       = "\t"
	keyBackspace = "\x7f"
	keyUp        = "\x1b[A"
	keyCtrlA     = "\x01"
	keyCtrlC     = "\x03"
	keyCtrlD     = "\x04"
	keyCtrlZ     = "\x1a"
	keyCtrlR     = "\x12"
	keyCtrlUndo  = "\x1f"
	keyCtrlE     = "\x05"
	keyCtrlO     = "\x0f"
	keyCtrlT     = "\x14"
	keyCtrlX     = "\x18"
	keyCtrlF     = "\x06"
	keyCtrlB     = "\x02"
	keyCtrlU     = "\x15"
	keyCtrlY     = "\x19"
	keyCtrlAt    = "\x00"
	keyCtrlV     = "\x16"
	keyEsc       = "\x1b"
)

// session is one terminal session to record.
type session struct {
	// name names the golden file, and about says what the session shows.
	name, about string
	// argv0 is the name that hail runs under, "hail" when empty, and args
	// are its arguments.
	argv0 string
	args  []string
	// env holds more variables for hail, as "NAME=value".
	env []string
	// files are files to write in the home directory before hail starts,
	// by their path in it.
	files map[string]string
	// ready, when it is not empty, is the text of the first prompt. The
	// test waits for it before the first screen. Without it, the test
	// takes the first screen when the first output stops. A session whose
	// first output comes before its prompt, such as that of PROMPT_COMMAND,
	// sets it, so that a slow machine does not take the screen between the
	// two.
	ready string
	// hideKeys makes the terminal write no ^C and ^Z for the keys that send a
	// signal. Linux sends the signal first, and writes the ^C after it, only
	// if the terminal still echoes then. On a busy host, the shell can show
	// its prompt between the two, and turn the echo off. bash 5.3 lost the ^C
	// in 4 of 200 runs of job-stop so.
	hideKeys bool
	// steps are the keys to send, in order.
	steps []step
	// check, when it is not nil, looks at the home directory after the
	// session, such as at the history file.
	check func(home string) error
}

// step is the keys of one step, and the text that ends it.
type step struct {
	send string
	// expect is a text that the output after the keys must hold before the
	// next step. Empty waits only for a quiet terminal, and ended waits for
	// hail to end.
	expect string
	// now starts the next step as soon as the output holds expect, with
	// no wait for a quiet terminal, as a person who types ahead does.
	now bool
	// signal, when it is not 0, is sent to hail after the keys, as another
	// process sends it. hail is the process that the test started.
	signal unix.Signal
}

// ended is the expect of a step after which hail ends: the step waits for
// hail to close the terminal.
const ended = "\x00ended"

// frame is the screen after one step.
type frame struct {
	send   string
	screen string
}

// recording is what a session gave.
type recording struct {
	frames []frame
	// raw holds every byte that hail wrote.
	raw []byte
	// status is how hail ended.
	status proc.Status
}

// openPTY opens a pseudo-terminal and returns the descriptor of the leader
// side, in non-blocking mode, and the follower side as a file for the child.
func openPTY() (int, *os.File, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("unlocking the pseudo-terminal: %w", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("reading the number of the pseudo-terminal: %w", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("setting non-blocking mode: %w", err)
	}
	name := "/dev/pts/" + strconv.Itoa(n)
	ffd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("opening %s: %w", name, err)
	}
	ws := &unix.Winsize{Row: screenRows, Col: screenCols}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws); err != nil {
		_ = unix.Close(fd)
		_ = unix.Close(ffd)
		return -1, nil, fmt.Errorf("setting the size of the terminal: %w", err)
	}
	return fd, os.NewFile(uintptr(ffd), name), nil
}

// clearEchoCtl makes the pseudo-terminal fd echo a control key as its byte,
// which moves nothing on the screen, and not as ^C.
func clearEchoCtl(fd int) error {
	tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return fmt.Errorf("reading the modes of the pseudo-terminal: %w", err)
	}
	tio.Lflag &^= unix.ECHOCTL
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, tio); err != nil {
		return fmt.Errorf("setting the modes of the pseudo-terminal: %w", err)
	}
	return nil
}

// record runs the test binary as hail on a pseudo-terminal, in the home
// directory home, sends the keys of each step, and returns the screen after each one. hail runs in a
// process group of its own, which record kills at the end, so that nothing
// that hail started outlives the test.
func record(self, home string, s session) (*recording, error) {
	for name, text := range s.files {
		path := home + "/" + name
		if i := strings.LastIndexByte(path, '/'); i > len(home) {
			if err := os.MkdirAll(path[:i], 0o700); err != nil {
				return nil, err
			}
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			return nil, err
		}
	}
	leader, follower, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer unix.Close(leader)
	if s.hideKeys {
		if err := clearEchoCtl(leader); err != nil {
			_ = follower.Close()
			return nil, err
		}
	}
	// A fixed environment, so that nothing of the person who runs the test
	// reaches hail: not the inputrc, not the history, not config.yaml.
	env := append([]string{
		asHail + "=1",
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home + "/.config",
		"INPUTRC=" + home + "/.inputrc",
		"TERM=xterm-256color",
		"PATH=/usr/bin:/bin",
		"LANG=C",
		"PS1=test$ ",
		systemProfileVar + "=" + home + "/etc-profile",
	}, s.env...)
	// A variable of the session replaces the default of the same name, so
	// that the child gets each name once.
	seen := make(map[string]bool)
	for i := len(env) - 1; i >= 0; i-- {
		name, _, _ := strings.Cut(env[i], "=")
		if seen[name] {
			env = append(env[:i], env[i+1:]...)
		}
		seen[name] = true
	}
	argv0 := s.argv0
	if argv0 == "" {
		argv0 = "hail"
	}
	// hail leads a session of its own, with the pseudo-terminal as its
	// controlling terminal, as a shell that a terminal emulator starts.
	// So its job control moves the groups of this terminal and of no
	// other.
	p, err := proc.Start(self, append([]string{argv0}, s.args...), &proc.Attr{
		Dir:     home,
		Env:     env,
		Files:   []*os.File{follower, follower, follower},
		Setsid:  true,
		Setctty: true,
	})
	_ = follower.Close()
	if err != nil {
		return nil, fmt.Errorf("starting hail: %w", err)
	}
	rec := &recording{}
	scr := newScreen()
	end := time.Now().Add(sessionLimit)
	t := &term{fd: leader, pid: p.Pid, scr: scr, rec: rec, end: end}
	runErr := t.run(s.ready, s.steps)
	// The child is done or stuck. Kill every process of its session, the
	// jobs in groups of their own among them, and then hail, and wait.
	killSession(p.Pid)
	_ = unix.Kill(-p.Pid, unix.SIGKILL)
	rec.status, _ = p.Wait()
	if runErr != nil {
		return rec, runErr
	}
	if s.check != nil {
		if err := s.check(home); err != nil {
			return rec, err
		}
	}
	return rec, nil
}

// killSession kills each process in the session sid, which the test made
// for hail, as /proc gives the session of each process. The session ID is
// the process ID of hail, which the test has not waited for yet, so no
// other session can hold it.
func killSession(sid int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == sid {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The fields after the name, which ends at the last ')', are the
		// state, the parent, the group and the session.
		i := strings.LastIndexByte(string(data), ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(string(data[i+1:]))
		if len(f) > 3 && f[3] == strconv.Itoa(sid) {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	}
}

// term reads and writes the leader side of the pseudo-terminal.
type term struct {
	fd int
	// pid is the process ID of hail, which the test started.
	pid int
	scr *screen
	rec *recording
	end time.Time
	// closed is true when hail closed the terminal.
	closed bool
}

// run waits for the first prompt, with the text ready when it is not empty,
// then sends each step and waits for its text.
func (t *term) run(ready string, steps []step) error {
	if err := t.wait(ready, true, false); err != nil {
		return fmt.Errorf("waiting for the first prompt: %w", err)
	}
	t.rec.frames = append(t.rec.frames, frame{screen: t.scr.String()})
	for i, st := range steps {
		if t.closed {
			return fmt.Errorf("step %d: hail ended before it", i+1)
		}
		if _, err := unix.Write(t.fd, []byte(st.send)); err != nil {
			return fmt.Errorf("step %d: sending %q: %w", i+1, st.send, err)
		}
		if st.signal != 0 {
			if err := unix.Kill(t.pid, st.signal); err != nil {
				return fmt.Errorf("step %d: sending %v: %w", i+1, st.signal, err)
			}
		}
		if err := t.wait(st.expect, false, st.now); err != nil {
			return fmt.Errorf("step %d: after %q: %w\nscreen:\n%s", i+1, st.send, err, t.scr.String())
		}
		send := st.send
		if st.signal != 0 {
			// The transcript shows the signal after the keys.
			send += "<" + unix.SignalName(st.signal) + ">"
		}
		t.rec.frames = append(t.rec.frames, frame{send: send, screen: t.scr.String()})
	}
	return nil
}

// wait reads the output of hail until it holds expect, and then until the
// terminal is quiet for the settle time, or hail closes the terminal.
// first is true for the start, which waits for any output at all. atOnce
// ends the wait as soon as the output holds expect.
func (t *term) wait(expect string, first, atOnce bool) error {
	var got []byte
	seen := expect == "" && !first
	stop := time.Now().Add(stepLimit)
	if t.end.Before(stop) {
		stop = t.end
	}
	quietSince := time.Now()
	buf := make([]byte, 4096)
	for {
		now := time.Now()
		if now.After(stop) {
			return fmt.Errorf("no %q within %v", expect, stepLimit)
		}
		if seen && expect != ended && now.Sub(quietSince) >= settle {
			return nil
		}
		timeout := 20 * time.Millisecond
		fds := []unix.PollFd{{Fd: int32(t.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, int(timeout/time.Millisecond))
		if err != nil && err != unix.EINTR {
			return fmt.Errorf("polling the terminal: %w", err)
		}
		if n == 0 {
			continue
		}
		m, err := unix.Read(t.fd, buf)
		if m > 0 {
			got = append(got, buf[:m]...)
			t.rec.raw = append(t.rec.raw, buf[:m]...)
			for _, reply := range t.scr.Write(buf[:m]) {
				_, _ = unix.Write(t.fd, []byte(reply))
			}
			quietSince = time.Now()
			if !seen && expect != ended && (expect == "" || strings.Contains(plainText(got), expect)) {
				seen = true
				if atOnce {
					return nil
				}
			}
			continue
		}
		switch {
		case err == unix.EAGAIN || err == unix.EINTR:
		case err == unix.EIO || m == 0:
			// Linux fails the read with EIO when the last follower closed.
			t.closed = true
			if !seen && expect != "" && expect != ended {
				return fmt.Errorf("hail ended before %q", expect)
			}
			return nil
		default:
			return fmt.Errorf("reading the terminal: %w", err)
		}
	}
}

// encode renders a recording as the text of a golden file.
func (r *recording) encode(s session) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# hail pseudo-terminal transcript\nsession: %s\nabout: %s\n", s.name, s.about)
	for i, f := range r.frames {
		fmt.Fprintf(&b, "\n## step %d\nsend: %s\nscreen:\n", i, quoteKeys(f.send))
		for _, line := range strings.Split(f.screen, "\n") {
			b.WriteString("|" + line + "\n")
		}
	}
	fmt.Fprintf(&b, "\nexit: %s\n", r.status)
	return b.String()
}

// quoteKeys writes keys so that a person can read them.
func quoteKeys(s string) string {
	names := map[string]string{
		keyEnter: "<Enter>", keyTab: "<Tab>", keyBackspace: "<Backspace>",
		keyUp: "<Up>", keyCtrlA: "<Ctrl-A>", keyCtrlC: "<Ctrl-C>",
		keyCtrlD: "<Ctrl-D>", keyCtrlR: "<Ctrl-R>", keyCtrlUndo: "<Ctrl-_>",
		keyCtrlZ: "<Ctrl-Z>",
		keyCtrlE: "<Ctrl-E>", keyCtrlO: "<Ctrl-O>", keyCtrlT: "<Ctrl-T>",
		keyCtrlX: "<Ctrl-X>", keyCtrlF: "<Ctrl-F>", keyCtrlB: "<Ctrl-B>",
		keyCtrlU: "<Ctrl-U>", keyCtrlY: "<Ctrl-Y>", keyCtrlAt: "<Ctrl-@>",
		keyCtrlV: "<Ctrl-V>",
		keyEsc:   "<Esc>",
	}
	var b strings.Builder
	for s != "" {
		// The longest key wins, so that Up is not Esc and [A.
		key := ""
		for k := range names {
			if strings.HasPrefix(s, k) && len(k) > len(key) {
				key = k
			}
		}
		if key == "" {
			b.WriteByte(s[0])
			s = s[1:]
			continue
		}
		b.WriteString(names[key])
		s = s[len(key):]
	}
	return b.String()
}

// plainText returns b without the escape sequences of a terminal, so that a
// step can wait for a text that the editor draws in colors.
func plainText(b []byte) string {
	var out strings.Builder
	for i := 0; i < len(b); i++ {
		if b[i] != 0x1b {
			out.WriteByte(b[i])
			continue
		}
		if i+1 < len(b) && b[i+1] == '[' {
			j := i + 2
			for j < len(b) && (b[j] < 0x40 || b[j] > 0x7e) {
				j++
			}
			i = j
			continue
		}
		i++
	}
	return out.String()
}
