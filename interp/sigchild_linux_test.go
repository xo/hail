//go:build linux && !wasip2

package interp

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/proc"
)

// The variables of the environment that make the test binary a shell
// (runTestShell): the script, and whether the shell is interactive.
const (
	testShellScript      = "HAIL_TEST_SHELL_SCRIPT"
	testShellInteractive = "HAIL_TEST_SHELL_INTERACTIVE"
)

func init() {
	shellHook = runTestShell
}

// runTestShell runs the script of the environment in a shell that
// receives signals, as hail does, and ends the process with its status.
// It returns when the environment holds no script.
func runTestShell() {
	script := os.Getenv(testShellScript)
	if script == "" {
		return
	}
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"PATH=" + os.Getenv("PATH")},
		Dir:    "/",
		Stdin:  strings.NewReader(""),
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Umask:  0o022,
		Path:   self,
		Self:   self,
	})
	sh.SetInteractive(os.Getenv(testShellInteractive) != "")
	sh.HandleSignals()
	os.Exit(sh.RunString(script))
}

// sigChildTest is a script for a shell that starts with the signal entry
// ignored, or with none when entry is 0. Each line of /proc/self/status
// that the script prints becomes I when the program that printed it
// ignores sig, and - when not.
type sigChildTest struct {
	name        string
	sig         syscall.Signal
	entry       syscall.Signal
	interactive bool
	script      string
	want        string
	// unknown is true when the runtime of Go hides that hail started with
	// entry ignored (sigentry_gc.go), so that only TinyGo can pass.
	unknown bool
}

// probe is a function for the scripts of sigChildTest: a program that
// prints the signals that it ignores.
const probe = "p() { grep SigIgn /proc/self/status; }\n"

// TestChildSignalActions checks the action of a signal in a program that
// the shell starts, after trap changed the signal, in the main shell, a
// subshell, a command substitution, a job of & and exec. bash 5.3 gives
// the answers of the cases. Where bash is on PATH, the test runs the
// scripts under it too. These cases follow the signal tests of yash.
func TestChildSignalActions(t *testing.T) {
	tests := []sigChildTest{
		{
			// An interactive shell that started with SIGHUP ignored lets
			// trap change it. Its programs still start with SIGHUP
			// ignored, but after a trap with a command, and in a subshell
			// after trap changed it.
			name: "interactive, SIGHUP ignored", sig: syscall.SIGHUP, entry: syscall.SIGHUP, interactive: true,
			script: probe + `p; (p)
trap : HUP
p; (p); x=$(p); echo "$x"; { p; } & wait $!
trap - HUP
p
trap '' HUP
(trap - HUP; p)
trap -p HUP`,
			want: "I\nI\n-\n-\nI\n-\nI\n-\ntrap -- '' SIGHUP",
		},
		{
			// exec in an interactive shell keeps the handler that bash
			// puts on SIGHUP, and the program starts with its default
			// action.
			name: "interactive exec, SIGHUP ignored", sig: syscall.SIGHUP, entry: syscall.SIGHUP, interactive: true,
			script: "exec grep SigIgn /proc/self/status",
			want:   "-",
		},
		{
			// An interactive shell that started with SIGINT ignored keeps
			// it ignored, and trap does not change it.
			name: "interactive, SIGINT ignored", sig: syscall.SIGINT, entry: syscall.SIGINT, interactive: true,
			script: probe + `trap 'echo trapped' INT
trap -p INT
p; (trap - INT; p)`,
			want: "trap -- '' SIGINT\nI\nI",
		},
		{
			name: "interactive, SIGTERM ignored", sig: syscall.SIGTERM, entry: syscall.SIGTERM, interactive: true, unknown: true,
			script: probe + `trap 'echo trapped' TERM
trap -p TERM
p
kill -TERM $$
echo ok`,
			want: "trap -- '' SIGTERM\nI\nok",
		},
		{
			// The signals of job control start with their default action
			// in the programs of an interactive shell.
			name: "interactive, SIGTSTP ignored", sig: syscall.SIGTSTP, entry: syscall.SIGTSTP, interactive: true, unknown: true,
			script: probe + `p; (p)
trap '' TSTP
p; (trap - TSTP; p)`,
			want: "-\n-\nI\n-",
		},
		{
			// A job of & without job control starts its programs with
			// SIGINT ignored, until trap in the job resets SIGINT or sets
			// a command, unless the job inherited trap ''.
			name: "job of &, SIGINT", sig: syscall.SIGINT,
			script: probe + `p
{ p; } & wait $!
{ trap - INT; p; } & wait $!
{ trap : INT; p; } & wait $!
trap '' INT
{ trap - INT; p; } & wait $!`,
			want: "-\nI\n-\n-\nI",
		},
		{
			// trap - gives SIGPIPE its default action again in the
			// programs of the shell, and in those of a subshell.
			name: "reset after ignore, SIGPIPE", sig: syscall.SIGPIPE,
			script: probe + `trap '' PIPE
p
trap - PIPE
p
(trap '' PIPE; (trap - PIPE; p))`,
			want: "I\n-\n-",
		},
		{
			// A subshell that resets the trap '' of its parent starts its
			// programs with the default action, though the process of
			// hail ignores the signal.
			name: "reset in a subshell, SIGUSR1", sig: syscall.SIGUSR1,
			script: probe + `trap '' USR1
(trap - USR1; p)
p`,
			want: "-\nI",
		},
	}
	if self == "" {
		t.Skip("the system does not give the path of the test binary")
	}
	bash := bash53()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.unknown && !tinygoBuild {
				t.Skip("the runtime of Go hides that hail started with the signal ignored")
			}
			env := append(os.Environ(), testShellScript+"="+tt.script)
			if tt.interactive {
				env = append(env, testShellInteractive+"=1")
			}
			if got := runSigChild(t, tt, self, []string{"hail"}, env); got != tt.want {
				t.Errorf("hail printed\n%s\nwant\n%s", got, tt.want)
			}
			if bash == "" {
				return
			}
			args := []string{"bash", "--norc", "--noprofile", "+m"}
			if tt.interactive {
				args = append(args, "-i")
			}
			args = append(args, "-c", tt.script)
			env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
			if got := runSigChild(t, tt, bash, args, env); got != tt.want {
				t.Errorf("bash printed\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// bash53 returns the path of the bash on PATH when it is bash 5.3, or "".
func bash53() string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		path := filepath.Join(dir, "bash")
		if dir == "" {
			continue
		}
		if fi, err := os.Stat(path); err != nil || fi.IsDir() {
			continue
		}
		out, _, err := runOutput(path, []string{"bash", "-c", "echo ${BASH_VERSINFO[0]}.${BASH_VERSINFO[1]}"}, nil, "/", 0)
		if err != nil || out != "5.3\n" {
			return ""
		}
		return path
	}
	return ""
}

// runSigChild runs the program at path with argv and env, with the signal
// tt.entry ignored, and returns what it printed on standard output, with
// each line of /proc/self/status made I or -.
func runSigChild(t *testing.T, tt sigChildTest, path string, argv, env []string) string {
	t.Helper()
	out, _, err := runOutput(path, argv, env, t.TempDir(), tt.entry)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if mask, ok := strings.CutPrefix(line, "SigIgn:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(mask), 16, 64)
			line = "-"
			if err == nil && n&(1<<(tt.sig-1)) != 0 {
				line = "I"
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// runOutput runs the program at path with argv and env in dir, with the
// signal entry ignored unless it is 0, and returns what it printed on
// standard output and its status. It gives up on a program that runs for
// more than 30 seconds, and leaves it to run.
func runOutput(path string, argv, env []string, dir string, entry syscall.Signal) (string, proc.Status, error) {
	outR, outW, err := os.Pipe()
	if err != nil {
		return "", proc.Status{}, fmt.Errorf("making a pipe: %w", err)
	}
	attr := &proc.Attr{Dir: dir, Env: env, Files: []*os.File{nil, outW, nil}, Starter: self}
	if entry != 0 {
		attr.Ignore = []syscall.Signal{entry}
	}
	p, err := proc.Start(path, argv, attr)
	_ = outW.Close()
	if err != nil {
		_ = outR.Close()
		return "", proc.Status{}, fmt.Errorf("starting %s: %w", path, err)
	}
	defer outR.Close()
	var out bytes.Buffer
	var st proc.Status
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(&out, outR)
		st, _ = p.Wait()
	}()
	select {
	case <-done:
		return out.String(), st, nil
	case <-time.After(30 * time.Second):
		return "", proc.Status{}, fmt.Errorf("%s ran for more than 30 seconds", path)
	}
}

// TestShellSignals checks what a signal does to the shell itself, where
// hail once differed from bash 5.3 in the signal tests of yash. Where bash
// 5.3 is on PATH, the test runs the scripts under it too.
func TestShellSignals(t *testing.T) {
	tests := []struct {
		name   string
		entry  syscall.Signal
		script string
		stdout string
		// sig is the signal that ends the shell, or 0 when it exits.
		sig syscall.Signal
		// tinygo is true for a case that only a build by TinyGo passes
		// (syncSignals).
		tinygo bool
	}{
		{
			// trap - INT in a shell that started with SIGINT ignored
			// leaves the trap, but SIGINT then ends the shell.
			name: "reset of an ignored SIGINT", entry: syscall.SIGINT,
			script: "trap - INT; trap -p INT; kill -INT $$; echo after",
			stdout: "trap -- '' SIGINT\n", sig: syscall.SIGINT,
		},
		{
			// SIGINT that comes while the shell waits for a program
			// that does not die of it leaves the shell, as bash takes it
			// that the program handled it.
			name: "reset of an ignored SIGINT, during a program", entry: syscall.SIGINT,
			script: "trap - INT; sh -c 'kill -INT $PPID; exit 0'; echo after",
			stdout: "after\n",
		},
		{
			// SIGPIPE from another process ends the shell.
			name:   "SIGPIPE from another process",
			script: "sh -c 'kill -PIPE $PPID'; echo after",
			sig:    syscall.SIGPIPE, tinygo: true,
		},
		{
			// A write of a subshell to a pipe with no reader ends the
			// subshell, and not the shell.
			name:   "SIGPIPE of a write",
			script: "(while echo x; do :; done) | true; echo \"end $?\"",
			stdout: "end 0\n",
		},
		{
			// SIGINT that reached only the program does not run the
			// trap, as the shell did not get it.
			name:   "SIGINT of a program alone",
			script: "trap 'echo trapped' INT; sh -c 'kill -INT $$'; echo \"status $?\"",
			stdout: "status 130\n",
		},
	}
	if self == "" {
		t.Skip("the system does not give the path of the test binary")
	}
	bash := bash53()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.tinygo && !tinygoBuild {
				t.Skip("the runtime of Go ignores this signal")
			}
			check := func(who, path string, argv, env []string) {
				t.Helper()
				out, st, err := runOutput(path, argv, env, t.TempDir(), tt.entry)
				if err != nil {
					t.Fatal(err)
				}
				var sig syscall.Signal
				if s, ok := st.Signal.(syscall.Signal); ok {
					sig = s
				}
				if out != tt.stdout || sig != tt.sig {
					t.Errorf("%s printed %q and ended by the signal %d, want %q and %d", who, out, sig, tt.stdout, tt.sig)
				}
			}
			check("hail", self, []string{"hail"}, append(os.Environ(), testShellScript+"="+tt.script))
			if bash != "" {
				check("bash", bash, []string{"bash", "-c", tt.script}, []string{"PATH=" + os.Getenv("PATH")})
			}
		})
	}
}
