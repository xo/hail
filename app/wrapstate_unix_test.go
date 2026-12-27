//go:build unix

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// shellStates holds the kinds of state that a program gets from its shell. The
// shell runs setup, then the program sh with the script probe through a
// wrapper, and then after.
var shellStates = []struct {
	name, setup, probe, after, want string
	// linux is true when sh of another system answers in another way.
	linux bool
}{
	{name: "soft limit", setup: "ulimit -S -n 77", probe: "ulimit -n", want: "77"},
	{name: "hard limit", setup: "ulimit -n 88", probe: "ulimit -H -n", want: "88"},
	{name: "core", setup: "ulimit -c 0", probe: "ulimit -c", want: "0"},
	{name: "cpu", setup: "ulimit -t 1000", probe: "ulimit -t", want: "1000"},
	// The shell counts blocks of 1024 bytes, and sh those of 512.
	{name: "file size", setup: "ulimit -f 100", probe: "ulimit -f", want: "200", linux: true},
	{name: "ignored", setup: "trap '' USR1", probe: "kill -USR1 $$; echo lived", want: "lived"},
	{name: "ignored QUIT", setup: "trap '' QUIT", probe: "kill -QUIT $$; echo lived", want: "lived"},
	{name: "ignored TERM", setup: "trap '' TERM", probe: "kill -TERM $$; echo lived", want: "lived"},
	{name: "caught", setup: "trap 'echo caught >&2' USR1", probe: "kill -USR1 $$; echo lived"},
	{name: "reset", setup: "trap '' USR1; trap - USR1", probe: "kill -USR1 $$; echo lived"},
	{name: "background", probe: "kill -INT $$; echo lived", after: " & wait", want: "lived"},
	{name: "umask", setup: "umask 027", probe: "umask -S", want: "u=rwx,g=rx,o="},
	{name: "directory", setup: "cd /usr", probe: "pwd", want: "/usr"},
	{name: "OLDPWD", setup: "cd /; cd /usr", probe: "echo $OLDPWD", want: "/", linux: true},
	{name: "environment", setup: "A=1; export B=2", probe: "echo $A$B", want: "2"},
	{name: "read 7", setup: `exec 7<"$D/seven"`, probe: "cat <&7", want: "seven"},
	{name: "write 8", setup: `exec 8>"$D/eight"`, probe: "echo eight >&8", after: ` >/dev/null; cat "$D/eight"`, want: "eight"},
	{name: "text on 7", setup: "exec 7<<<text", probe: "cat <&7", want: "text"},
	{name: "closed 7", setup: `exec 7<"$D/seven" 9<&7 7<&-`, probe: "(true 3<&7) 2>/dev/null || echo closed; cat <&9", want: "closed\nseven"},
	{name: "file on 0", setup: `exec <"$D/seven"`, probe: "test -p /dev/stdin && echo pipe; cat", want: "seven"},
	{name: "closed 0", setup: "exec <&-", probe: "(true 3<&0) 2>/dev/null || echo closed", want: "closed"},
	{name: "file on 1", setup: `exec 5>&1 >"$D/one"`, probe: "test -p /dev/stdout && echo pipe >&2; echo one", after: `; cat "$D/one" >&5`, want: "one"},
}

// wrappers holds the commands that run sh with the script in $P. An answer
// of want replaces the one of shellStates, and "-" leaves the state out,
// because the command changes that part itself.
var wrappers = []struct {
	name, cmd string
	want      map[string]string
	// link is true when an applet runs as a link to hail.
	link bool
}{
	{name: "none", cmd: `sh -c "$P"`},
	{name: "nice", cmd: `nice sh -c "$P"`},
	{name: "env", cmd: `env sh -c "$P"`},
	{name: "env", cmd: `env X=1 sh -c "$P"`},
	{name: "env", cmd: `env --ignore-signal=USR1 sh -c "$P"`, want: map[string]string{"caught": "lived", "reset": "lived"}},
	{name: "env", cmd: `env --default-signal=USR1 sh -c "$P"`, want: map[string]string{"ignored": ""}},
	{name: "timeout", cmd: `timeout 60 sh -c "$P"`, want: map[string]string{"ignored TERM": ""}},
	{name: "timeout", cmd: `timeout -s USR1 60 sh -c "$P"`, want: map[string]string{"ignored": ""}},
	{name: "timeout", cmd: `timeout --foreground 60 sh -c "$P"`, want: map[string]string{"ignored TERM": ""}},
	{name: "nohup", cmd: `nohup sh -c "$P"`},
	{name: "setsid", cmd: `setsid -w sh -c "$P"`},
	{name: "unshare", cmd: `unshare -r sh -c "$P"`},
	{name: "setpriv", cmd: `setpriv --no-new-privs sh -c "$P"`},
	{name: "chrt", cmd: `chrt -o 0 sh -c "$P"`},
	{name: "ionice", cmd: `ionice -c 2 sh -c "$P"`},
	{name: "taskset", cmd: `taskset -c "$(taskset -c -p $$ | sed 's/.*: //')" sh -c "$P"`},
	{name: "setarch", cmd: `setarch -R sh -c "$P"`},
	// flock of util-linux opens its file on the lowest free descriptor.
	{name: "flock", cmd: `flock "$D/lock" sh -c "$P"`, want: map[string]string{"closed 0": "-"}},
	{name: "time", cmd: `command time -o /dev/null sh -c "$P"`, want: map[string]string{"closed 0": "-"}},
	{name: "find", cmd: `find "$D" -maxdepth 0 -exec sh -c "$P" ';'`, want: map[string]string{"closed 0": "-"}},
	{name: "xargs", cmd: `xargs -a "$D/lock" sh -c "$P"`, want: map[string]string{"closed 0": "-"}},
	{name: "awk", cmd: `awk 'BEGIN { system(ENVIRON["P"]) }'`, want: map[string]string{"closed 0": "-"}},
	{name: "sed", cmd: `sed -n "1e $P" "$D/seven"`, want: map[string]string{"closed 0": "-"}},
	{name: "split", cmd: `split --filter='cat >/dev/null; sh -c "$P"' "$D/seven"`, want: map[string]string{"file on 0": "-", "closed 0": "-"}},
	{name: "env", cmd: `env X=1 env nice sh -c "$P"`},
	{name: "xargs", cmd: `echo x | xargs env nice sh -c "$P"`, want: map[string]string{"file on 0": "-", "closed 0": "-"}},
	// The applet nice starts env as a process, which is a copy of hail in
	// $L. The runtime of Go does not tell that copy which signals it
	// started with ignored, other than SIGHUP and SIGINT, and it opens
	// /dev/null on a closed descriptor 0.
	{name: "env", cmd: `PATH=$PATH:$L nice env sh -c "$P"`, want: map[string]string{"ignored": "-", "ignored QUIT": "-", "ignored TERM": "-", "closed 0": "-"}, link: true},
}

// TestWrapperState runs a program through each wrapper with each kind of
// state of the shell, and checks that the program gets that state (W305).
// bash with the programs of the system gives the same answers. A build of the
// tests by TinyGo takes the tags no_applets and applet_NAME for each wrapper,
// because every applet is too much for it.
func TestWrapperState(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	// The PATH of hail holds no wrapper, so that every wrapper is the applet.
	bin := t.TempDir()
	for _, n := range []string{"sh", "cat", "test"} {
		p, err := exec.LookPath(n)
		if err != nil {
			t.Skipf("no %s: %v", n, err)
		}
		if err := os.Symlink(p, filepath.Join(bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	links := t.TempDir()
	if err := os.Symlink(self, filepath.Join(links, "env")); err != nil {
		t.Fatal(err)
	}
	hail := func(script string) (string, string) {
		dir := stateDir(t)
		env := []string{"LC_ALL=C", "PATH=" + bin, "D=" + dir, "L=" + links, "P=true", asHail + "=1", realApplets + "=1"}
		stdout, stderr, _ := runProgram(t, 60*time.Second, self, env, "hail", "-O", "hailapplets", "-c", script)
		return strings.TrimSpace(stdout), stderr
	}
	bash := ""
	if runtime.GOOS == "linux" {
		bash = findBash53(t)
	}
	for _, w := range wrappers {
		t.Run(strings.ReplaceAll(w.cmd, "/", "_"), func(t *testing.T) {
			if w.link && runtime.Compiler == "tinygo" {
				t.Skip("a link of a build by TinyGo closes the descriptors above 2, and raises the soft limit of open files")
			}
			if out, stderr := hail(w.cmd + " && echo ok"); !strings.HasSuffix(out, "ok") {
				t.Skipf("%s does not run here: %q", w.cmd, stderr)
			}
			system := bash != "" && runsInBash(t, bash, w.name, w.cmd)
			// One shell runs every state, each in a subshell, because hail
			// starts slowly on some systems.
			var names, wants []string
			var script strings.Builder
			for _, st := range shellStates {
				want := st.want
				if v, ok := w.want[st.name]; ok {
					want = v
				}
				if want == "-" || st.linux && runtime.GOOS != "linux" {
					continue
				}
				names, wants = append(names, st.name), append(wants, want)
				script.WriteString("export P='" + st.probe + "'\n(" + st.setup + "\n" + w.cmd + st.after + "\n)\necho " + stateEnd + "\n")
			}
			check := func(shell, out, stderr string) {
				got := strings.Split(out, stateEnd)
				if len(got) != len(names)+1 {
					t.Fatalf("%s printed %q, want %d states, with the errors %q", shell, out, len(names), stderr)
				}
				for i, name := range names {
					if g := strings.TrimSpace(got[i]); g != wants[i] {
						t.Errorf("%s: %s printed %q, want %q, with the errors %q", name, shell, g, wants[i], stderr)
					}
				}
			}
			stdout, stderr := hail(script.String())
			check("hail", stdout, stderr)
			if system {
				env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "D=" + stateDir(t)}
				stdout, stderr, _ := runProgram(t, 60*time.Second, bash, env, "bash", "-c", script.String())
				check("bash", stdout, stderr)
			}
		})
	}
}

// stateEnd is the line that a script of TestWrapperState prints after each
// state.
const stateEnd = "== end of the state"

// stateDir makes the folder $D of the scripts of TestWrapperState.
func stateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"seven": "seven\n", "lock": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runsInBash reports whether the system has the program name, and bash can
// run cmd with it.
func runsInBash(t *testing.T, bash, name, cmd string) bool {
	t.Helper()
	if _, err := exec.LookPath(name); name != "none" && err != nil {
		return false
	}
	env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "D=" + stateDir(t), "P=true"}
	out, _, _ := runProgram(t, 60*time.Second, bash, env, "bash", "-c", cmd+" && echo ok")
	return strings.HasSuffix(out, "ok\n")
}

// TestWrapperTimeout checks that timeout ends a program that stopped, and one
// that runs in a shell that ignores the signal.
func TestWrapperTimeout(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", asHail + "=1", realApplets + "=1"}
	script := `timeout 0.2 sh -c 'kill -STOP $$; echo went on'; echo $?
timeout -s INT 0.2 sh -c 'kill -STOP $$; echo went on'; echo $?
trap '' TERM
timeout 0.2 sleep 30; echo $?
`
	start := time.Now()
	stdout, stderr, _ := runProgram(t, 60*time.Second, self, env, "hail", "-O", "hailapplets", "-c", script)
	if want := "124\n124\n124\n"; stdout != want {
		t.Errorf("hail printed %q and %q, want %q", stdout, stderr, want)
	}
	if d := time.Since(start); d > 29*time.Second {
		t.Errorf("the programs ran for %v, and timeout did not end them", d)
	}
}

// TestWrapperJob checks the process group of a program that an applet runs
// in a shell with job control. The program of a job of & is in the group of
// the job, as in bash. A program of the foreground stays in the group of
// hail, and SIGTSTP does not stop it, because the applet has no job (W83).
func TestWrapperJob(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", asHail + "=1", realApplets + "=1"}
	script := `set -m
nice sh -c 'ps -o pgid= -p $$' >"$D/pgid" & job=$!
wait
read -r pgid <"$D/pgid"
[ "$pgid" = "$job" ] && echo the group of the job
nice sh -c 'kill -TSTP $$; echo went on'
env sh -c 'kill -TSTP $$; echo went on'
command time -o /dev/null sh -c 'kill -TSTP $$; echo went on'
`
	env = append(env, "D="+t.TempDir())
	stdout, stderr, st := runProgram(t, 60*time.Second, self, env, "hail", "-O", "hailapplets", "-c", script)
	want := "the group of the job\n" + strings.Repeat("went on\n", 3)
	if stdout != want || st.Code != 0 {
		t.Errorf("hail printed %q and %q, status %d, want %q", stdout, stderr, st.Code, want)
	}
}
