package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/proc"
)

// TestSignalAtPrompt sends one signal to an interactive hail that waits for a
// key, at each of 20 prompts. The trap must run one time for each signal, as in
// bash (W308), and the arrow keys must edit the line after it.
func TestSignalAtPrompt(t *testing.T) {
	const prompts = 20
	paths := map[string][]string{self(t): {"-i"}}
	if bash := findBash53(t); bash != "" {
		paths[bash] = []string{"--norc", "--noprofile", "-i"}
	}
	for path, args := range paths {
		for _, sig := range []unix.Signal{unix.SIGINT, unix.SIGTERM, unix.SIGHUP} {
			if args[0] != "-i" && sig != unix.SIGINT {
				// bash ends at the prompt after SIGTERM and SIGHUP, also with
				// a trap.
				continue
			}
			t.Run(filepath.Base(path)+" "+sig.String(), func(t *testing.T) {
				t.Parallel()
				steps := []step{{send: "trap 'echo trap$((++n))-' " + strconv.Itoa(int(sig)) + keyEnter, expect: "test$ "}}
				for i := range prompts {
					steps = append(steps,
						step{signal: sig, expect: "trap" + strconv.Itoa(i+1) + "-"},
						step{send: "echo a$((" + strconv.Itoa(i) + "+10)c\x1b[D)" + keyEnter, expect: "a" + strconv.Itoa(i+10) + "c"})
				}
				steps = append(steps, step{send: "echo n=$n" + keyEnter, expect: "n="}, step{send: "exit" + keyEnter, expect: ended})
				rec, err := record(path, t.TempDir(), session{name: "signal-at-prompt", args: args, steps: steps})
				if err != nil {
					t.Fatalf("%v\nraw output: %q", err, rawOf(rec))
				}
				if want := "n=" + strconv.Itoa(prompts) + "\r\n"; !strings.Contains(string(rec.raw), want) {
					t.Errorf("the output lacks %q:\n%q", want, rec.raw)
				}
			})
		}
	}
}

// TestSignalEndsPrompt ends an interactive hail with a signal while it waits
// for a key. rline leaves these signals to the shell, so the shell must give
// the terminal back in the mode that it had (W308).
func TestSignalEndsPrompt(t *testing.T) {
	for _, sig := range []unix.Signal{unix.SIGHUP, unix.SIGUSR1} {
		t.Run(sig.String(), func(t *testing.T) {
			leader, follower, err := openPTY()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = unix.Close(leader) }()
			// The mode of a terminal lives as long as a descriptor of it.
			defer func() { _ = follower.Close() }()
			mode := func() unix.Termios {
				tio, err := unix.IoctlGetTermios(int(follower.Fd()), unix.TCGETS)
				if err != nil {
					t.Fatal(err)
				}
				return *tio
			}
			before := mode()
			home := t.TempDir()
			p, err := proc.Start(self(t), []string{"hail", "-i"}, &proc.Attr{
				Dir: home,
				Env: []string{
					asHail + "=1", "HOME=" + home, "XDG_CONFIG_HOME=" + home + "/.config", "INPUTRC=" + home + "/.inputrc",
					"TERM=xterm-256color", "PATH=/usr/bin:/bin", "LANG=C", "PS1=test$ ", systemProfileVar + "=" + home + "/etc-profile",
				},
				Files:   []*os.File{follower, follower, follower},
				Setsid:  true,
				Setctty: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan proc.Status, 1)
			go func() {
				st, _ := p.Wait()
				ended <- st
			}()
			defer func() { _ = unix.Kill(p.Pid, unix.SIGKILL) }()
			go func() {
				// Nothing blocks hail in a write, and the leader ends the read.
				buf := make([]byte, 4096)
				for {
					if n, err := unix.Read(leader, buf); n <= 0 && err != unix.EINTR && err != unix.EAGAIN {
						return
					}
				}
			}()
			deadline := time.Now().Add(20 * time.Second)
			for mode().Lflag&unix.ICANON != 0 {
				if time.Now().After(deadline) {
					t.Fatal("hail does not wait for a key")
				}
				time.Sleep(time.Millisecond)
			}
			if err := unix.Kill(p.Pid, sig); err != nil {
				t.Fatal(err)
			}
			select {
			case st := <-ended:
				if st.Signal != sig {
					t.Errorf("hail ended with %+v, want the signal %v", st, sig)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("hail goes on after the signal")
			}
			if after := mode(); after != before {
				t.Errorf("the mode of the terminal is %+v, want %+v", after, before)
			}
		})
	}
}
