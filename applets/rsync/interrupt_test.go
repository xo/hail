//go:build !tinygo && !js && !wasip1

package rsync

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestInterrupt stops a copy in the middle of a file. No temporary file stays,
// the old file is whole, and the next copy ends the work.
func TestInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("one process cannot send a signal to another one on Windows")
	}
	l := newLab(t)
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<17)
	for _, p := range l.pairs() {
		for _, c := range []struct {
			name    string
			sig     syscall.Signal
			options []string
			status  int
		}{
			{"SIGINT", syscall.SIGINT, nil, exitSignal},
			{"SIGTERM", syscall.SIGTERM, nil, exitSignal},
			{"SIGKILL", syscall.SIGKILL, nil, -1},
			{"--partial", syscall.SIGTERM, []string{"--partial"}, exitSignal},
			{"--partial-dir", syscall.SIGTERM, []string{"--partial-dir=.part"}, exitSignal},
			{"--inplace", syscall.SIGTERM, []string{"--inplace"}, exitSignal},
			{"--delay-updates", syscall.SIGTERM, []string{"--delay-updates"}, exitSignal},
		} {
			t.Run(p.name+", "+c.name, func(t *testing.T) {
				if c.sig == syscall.SIGKILL && (p.way != "push" || p.other != l.hail) {
					t.Skip("the receiver itself cannot clean up")
				}
				if p.client != l.hail && c.sig != syscall.SIGKILL {
					t.Skip("the client is the reference")
				}
				l := *l
				l.t = t
				for _, d := range []string{"src", "dst"} {
					if err := os.RemoveAll(filepath.Join(l.dir, d)); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(filepath.Join(l.dir, d), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				for name, data := range map[string][]byte{"src/a": []byte("a"), "src/big": big, "dst/big": []byte("old"), "dst/gone": nil} {
					if err := os.WriteFile(filepath.Join(l.dir, name), data, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				old := time.Unix(1_500_000_000, 0)
				if err := os.Chtimes(filepath.Join(l.dir, "src"), old, old); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				options := append([]string{"-a", "--delete-after", "--bwlimit=300"}, c.options...)
				cmd := l.command(ctx, p.client, l.args(p, options, "src/", "dst")...)
				var out strings.Builder
				cmd.Stdout, cmd.Stderr = &out, &out
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				// The copy must have written something, because a receiver
				// keeps no part without data.
				begun := l.wait(func() bool {
					for _, pattern := range []string{"dst/.big.*", "dst/.~tmp~/.big.*", "dst/.part/.big.*"} {
						m, _ := filepath.Glob(filepath.Join(l.dir, pattern))
						for _, name := range m {
							if fi, err := os.Stat(name); err == nil && fi.Size() > 0 {
								return true
							}
						}
					}
					fi, err := os.Stat(filepath.Join(l.dir, "dst/big"))
					return err == nil && fi.Size() > 1000
				})
				if !begun {
					t.Error("the copy did not begin")
				}
				if err := cmd.Process.Signal(c.sig); err != nil {
					t.Fatal(err)
				}
				_ = cmd.Wait()
				if st := cmd.ProcessState.ExitCode(); st != c.status {
					t.Errorf("the status is %d, and must be %d: %s", st, c.status, out.String())
				}
				partial := ""
				switch c.name {
				case "--partial", "--inplace":
					partial = "big"
				case "--partial-dir":
					partial = ".part/big"
				}
				// The other side can need a moment to see the end.
				var left []string
				if !l.wait(func() bool {
					left = nil
					for p := range l.snapshot("dst") {
						switch p {
						case ".", "a", "big", "gone", ".part", partial:
						default:
							// The reference keeps this directory too.
							if c.name != "--delay-updates" || !strings.HasPrefix(p, ".~tmp~") {
								left = append(left, p)
							}
						}
					}
					return len(left) == 0
				}) {
					t.Errorf("these files are left: %q", left)
				}
				all := l.snapshot("dst")
				if _, ok := all["gone"]; !ok {
					t.Error("a copy that did not end deleted a file")
				}
				if s, ok := all[partial]; partial != "" && (!ok || s.data == "old") {
					t.Errorf("%s does not hold what came", partial)
				}
				if s := all["big"]; partial != "big" && s.data != "old" {
					t.Errorf("the old file changed to %d bytes", len(s.data))
				}
				if a := l.run(p.client, l.args(p, append([]string{"-a", "--delete-after"}, c.options...), "src/", "dst")...); a.status != 0 {
					t.Fatalf("the next copy ends with %d: %s", a.status, a.err)
				}
				same(t, l.snapshot("src"), l.snapshot("dst"), trim)
			})
		}
	}
}

// wait waits until f returns true, for some time.
func (l *lab) wait(f func() bool) bool {
	for range 1000 {
		if f() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// TestErrorKeeps makes sure that nothing is deleted after an error of the
// sender, because the lists can lack files then.
func TestErrorKeeps(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("the test needs a directory that the user cannot read")
	}
	l := newLab(t)
	for _, p := range l.pairs() {
		for _, when := range []string{"--delete-before", "--delete-during", "--delete-delay", "--delete-after"} {
			t.Run(p.name+", "+when, func(t *testing.T) {
				l := *l
				l.t = t
				shut := filepath.Join(l.dir, "src/shut")
				_ = os.Chmod(shut, 0o755)
				for _, d := range []string{"src", "dst"} {
					if err := os.RemoveAll(filepath.Join(l.dir, d)); err != nil {
						t.Fatal(err)
					}
				}
				for _, name := range []string{"src/a", "src/shut/b", "dst/shut/b", "dst/shut/c", "dst/z/gone"} {
					if err := os.MkdirAll(filepath.Join(l.dir, filepath.Dir(name)), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(l.dir, name), []byte(name), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chmod(shut, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
				a := l.run(p.client, l.args(p, []string{"-rt", when}, "src/", "dst")...)
				if a.status != exitPartial || !strings.Contains(a.out+a.err, "IO error encountered -- skipping file deletion") {
					t.Errorf("the status is %d: %s%s", a.status, a.out, a.err)
				}
				all := l.snapshot("dst")
				for _, name := range []string{"a", "shut/b", "shut/c", "z/gone"} {
					// The deletion of a directory whose list came before
					// the error is right.
					if _, ok := all[name]; !ok && !(name == "z/gone" && strings.HasPrefix(when, "--delete-d")) {
						t.Errorf("%s is gone", name)
					}
				}
			})
		}
	}
}

// TestOwners maps owners. It needs the user root, such as in a user
// namespace.
func TestOwners(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() != 0 {
		t.Skip("only root can give a file to another user")
	}
	l := newLab(t)
	put := func(name string, uid, gid int) {
		p := filepath.Join(l.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(p, uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	put("src/a", 0, 0)
	put("src/b", 1, 2)
	put("src/c", 61234, 61235)
	put("src/set", 61234, 61235)
	if err := os.Chmod(filepath.Join(l.dir, "src/set"), 0o755|os.ModeSetuid|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	null := exec.Command("mknod", filepath.Join(l.dir, "src/fifo"), "p").Run() == nil
	// rsync 3.5.3 leaves the time of a new directory or pipe as it is when
	// only the part below a second differs. So the times are old ones.
	old := time.Unix(1_500_000_000, 123_456_000)
	for _, name := range []string{"src/a", "src/b", "src/c", "src/set", "src/fifo", "src"} {
		if err := os.Chtimes(filepath.Join(l.dir, name), old, old); err != nil && (null || name != "src/fifo") {
			t.Fatal(err)
		}
	}
	for _, p := range l.pairs() {
		for _, c := range []struct {
			options, want string
		}{
			{"-a", "0:0 1:2 61234:61235 61234:61235"},
			{"-a --numeric-ids", "0:0 1:2 61234:61235 61234:61235"},
			{"-rlptg", "0:0 0:2 0:61235 0:61235"},
			{"-a --chown=5:6", "5:6 5:6 5:6 5:6"},
			{"-a --usermap=1:7,61000-62000:8,*:9", "9:0 7:2 8:61235 8:61235"},
			{"-a --groupmap=2:7,*:9", "0:9 1:7 61234:9 61234:9"},
			{"-rt", "0:0 0:0 0:0 0:0"},
		} {
			t.Run(p.name+", "+strings.NewReplacer("*", "any", ":", "-").Replace(c.options), func(t *testing.T) {
				l := *l
				l.t = t
				if err := os.RemoveAll(filepath.Join(l.dir, "dst")); err != nil {
					t.Fatal(err)
				}
				// The second copy finds nothing to do.
				for range 2 {
					l.copy(p, strings.Fields(c.options), "src/", "dst")
				}
				all := l.snapshot("dst")
				got := strings.Join([]string{all["a"].owner, all["b"].owner, all["c"].owner, all["set"].owner}, " ")
				if got != c.want {
					t.Errorf("the owners are %s, and must be %s", got, c.want)
				}
				if strings.HasPrefix(c.options, "-a") && !strings.Contains(c.options, "=") {
					same(t, l.snapshot("src"), all, trim)
					if out := l.copy(p, append(strings.Fields(c.options), "-i"), "src/", "dst"); out != "" {
						t.Errorf("there is more to do: %s", out)
					}
				}
				if _, ok := all["fifo"]; null && !ok && strings.HasPrefix(c.options, "-a") {
					t.Error("the pipe is not in the copy")
				}
			})
		}
	}
}

// TestTimeout makes sure that --timeout ends a run whose other side is silent,
// even when a child of the program of -e holds the connection.
func TestTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test needs a script of the shell")
	}
	l := newLab(t)
	silent := filepath.Join(l.dir, "silent")
	if err := os.WriteFile(silent, []byte("#!/bin/sh\nsleep 30 2>/dev/null\nexit\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"host:dst", "host::dst"} {
		begun := time.Now()
		a := l.run(l.hail, "-r", "--timeout=1", "-e", silent, "src/", to)
		if a.status != exitTimeout || !strings.Contains(a.err, "io timeout after") {
			t.Errorf("%s: the status is %d: %s", to, a.status, a.err)
		}
		if spent := time.Since(begun); spent > 40*time.Second {
			t.Errorf("%s: the run took %s", to, spent)
		}
	}
}

// TestShellStatus makes sure that a run whose program of -e fails ends with
// the status of the reference: the larger one of 12 and that of the program.
func TestShellStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the program of -e is a script")
	}
	l := newLab(t)
	for script, want := range map[string]int{
		"exit 0": exitStream, "exit 5": exitStream, "exit 23": 23, "exit 126": 126, "exit 255": 255, "kill -9 $$": exitStream, "": exitIPC,
		// Such a program closes the connection, and then waits for its input
		// or goes on for a while.
		"exec >&-; cat >/dev/null": exitStream, "exec >&-; cat >/dev/null; exit 255": 255, "exec >&-; exec sleep 300": exitStream,
	} {
		program := filepath.Join(l.dir, "missing")
		if script != "" {
			program = filepath.Join(l.dir, "fails")
			if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, args := range [][]string{{"src/", "h:dst"}, {"h:src/", "dst"}, {"-s", "src/", "h:dst"}} {
			a := l.run(l.hail, append([]string{"-r", "-e", program}, args...)...)
			if a.status != want {
				t.Errorf("%q, %v: the status is %d, and must be %d: %s", script, args, a.status, want, a.err)
			}
		}
	}
}

// TestLastMessages makes sure that the input of the other side stays open until
// it ends, and that the messages after the end of the transfer print.
func TestLastMessages(t *testing.T) {
	l := newLab(t)
	if err := os.Mkdir(filepath.Join(l.dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.dir, "src", "f"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"27", "28", "29", "32"} {
		for _, args := range [][]string{{"src/", "host:" + l.path("dst")}, {"host:" + l.path("src/") + "/", "dst"}} {
			args = append([]string{"-r", "--protocol=" + version, "-e", l.picky, "--rsync-path=" + filepath.ToSlash(l.hail)}, args...)
			if a := l.run(l.hail, args...); a.status != 0 || a.out != "one more message\n" || a.err != "" {
				t.Errorf("%q = %d\n%s%s", args, a.status, a.out, a.err)
			}
		}
	}
	// A status without a message says where it is from.
	quiet := filepath.Join(l.dir, "quiet")
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.WriteFile(quiet, []byte("#!/bin/sh\n"+l.shell+" \"$@\"\nexit 14\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := l.run(l.hail, "-r", "-e", quiet, "--rsync-path="+l.hail, "src/", "h:"+l.path("dst"))
	if a.status != exitIPC || !strings.Contains(a.err, "ended with the status 14") {
		t.Errorf("the status is %d, with %q", a.status, a.err)
	}
}
