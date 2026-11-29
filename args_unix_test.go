//go:build unix && (!tinygo || linux)

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/proc"
)

// TestPlusOptions runs hail with options that start with "+" (W27), and
// compares its output, its errors and its status with what bash 5.3 gives.
// When bash 5.3 is on the path, the test runs it too, under the name hail,
// so that the answers in the table stay those of bash.
func TestPlusOptions(t *testing.T) {
	const flags = `echo "$- $SHELLOPTS"`
	const plain = "hBc braceexpand:hashall:interactive-comments\n"
	const errexit = "ehBc braceexpand:errexit:hashall:interactive-comments\n"
	// bad is what bash writes for an option that it does not take: the
	// error and its usage. usageMark stands for the usage, which is the
	// help of ox under the name hail, and the usage of bash in bash (D38).
	const usageMark = "\x00usage"
	bad := func(msg string) string {
		return "hail: " + msg + "\n" + usageMark
	}
	bash := findBash53(t)
	if bash == "" {
		t.Log("bash 5.3 is not on the path, so the test does not compare the table with bash")
	}
	for _, tt := range []struct {
		args           []string
		stdout, stderr string
		status         int
	}{
		{[]string{"+e", "-c", flags}, plain, "", 0},
		{[]string{"-e", "+e", "-c", flags}, plain, "", 0},
		{[]string{"+ex", "-c", flags}, plain, "", 0},
		{[]string{"-ex", "+x", "-c", flags}, errexit, "", 0},
		{[]string{"-ex", "+ex", "-c", flags}, plain, "", 0},
		{[]string{"-o", "errexit", "+o", "errexit", "-c", flags}, plain, "", 0},
		{[]string{"+o", "errexit", "-o", "errexit", "-c", flags}, errexit, "", 0},
		{[]string{"-e", "+o", "errexit", "-c", flags}, plain, "", 0},
		{[]string{"+o", "errexit", "-e", "-c", flags}, errexit, "", 0},
		{[]string{"+eo", "nounset", "-c", flags}, plain, "", 0},
		{[]string{"-u", "+eo", "nounset", "-c", flags}, plain, "", 0},
		{[]string{"-abfhknptuvxBCEHPT", "+abfhknptuvxBCEHPT", "-c", flags}, "c interactive-comments\n", "", 0},
		{[]string{"+B", "-c", "echo {a,b} $-"}, "{a,b} hc\n", "", 0},
		{[]string{"-e", "+e", "-c", "false; echo after"}, "after\n", "", 0},
		{[]string{"-o", "errexit", "+o", "errexit", "-c", `false; echo "after false: $-"`}, "after false: hBc\n", "", 0},
		{[]string{"-v", "+v", "-c", "echo hi"}, "hi\n", "", 0},
		{[]string{"-m", "+m", "-c", flags}, plain, "", 0},
		{[]string{"--posix", "+o", "posix", "-c", "echo $SHELLOPTS"}, "braceexpand:hashall:interactive-comments\n", "", 0},
		{[]string{"-O", "extglob", "+O", "extglob", "-c", "shopt extglob"}, "extglob             \toff\n", "", 1},
		{[]string{"+O", "extglob", "-O", "extglob", "-c", "shopt extglob"}, "extglob             \ton\n", "", 0},
		{[]string{"+O", "checkwinsize", "-c", "shopt checkwinsize"}, "checkwinsize        \toff\n", "", 1},
		{[]string{"-c", flags, "+x"}, plain, "", 0},
		// bash takes -c, -s and -l with "+" too, with the same meaning.
		{[]string{"+c", flags}, plain, "", 0},
		{[]string{"+l", "-c", "shopt login_shell"}, "login_shell         \ton\n", "", 0},
		{[]string{"+i", "-c", flags}, plain, "", 0},
		{[]string{"-i", "+i", "-c", flags}, plain, "", 0},
		{[]string{"+r", "-c", flags}, plain, "", 0},
		// bash checks the name of -o at once, and the names of -O after the
		// options and before the script.
		{[]string{"+o", "nosuch", "-c", "echo hi"}, "", "hail: line 0: hail: nosuch: invalid option name\n", 2},
		{[]string{"-o", "-c", "echo hi"}, "", "hail: line 0: hail: -c: invalid option name\n", 2},
		{[]string{"-o", "nosuch", "-z"}, "", "hail: line 0: hail: nosuch: invalid option name\n", 2},
		{[]string{"+O", "nosuch", "-c", "echo hi"}, "", "hail: line 0: nosuch: invalid shell option name\n", 2},
		{[]string{"-O", "nosuch", "/nonexistent"}, "", "hail: line 0: nosuch: invalid shell option name\n", 2},
		{[]string{"-O", "nosuch", "-z"}, "", bad("-z: invalid option"), 2},
		// A wrong letter is an error, and after errexit bash ends with 1
		// and no usage.
		{[]string{"+ez", "-c", "echo"}, "", bad("+z: invalid option"), 2},
		{[]string{"-e", "-z", "-c", "echo"}, "", "hail: -z: invalid option\n", 1},
		{[]string{"-e", "+e", "-z"}, "", bad("-z: invalid option"), 2},
		{[]string{"+e=1", "-c", "echo"}, "", bad("+=: invalid option"), 2},
		{[]string{"-e=1", "-c", "echo"}, "", "hail: -=: invalid option\n", 1},
		{[]string{"-e=", "-c", "echo"}, "", "hail: -=: invalid option\n", 1},
		{[]string{"-ex=1", "-c", "echo"}, "", "hail: -=: invalid option\n", 1},
		{[]string{"-e", "+e=1", "-c", "echo"}, "", bad("+=: invalid option"), 2},
		// Every word that starts with "+" holds options, and a lone "+" is
		// skipped (ox's D53).
		{[]string{"+z", "-c", "echo"}, "", bad("+z: invalid option"), 2},
		{[]string{"+%Y", "-c", "echo"}, "", bad("+%: invalid option"), 2},
		{[]string{"-e", "+z", "-c", "echo"}, "", "hail: +z: invalid option\n", 1},
		{[]string{"+", "-c", flags}, plain, "", 0},
		{[]string{"+", "+", "-e", "-c", flags}, errexit, "", 0},
		{[]string{"-c", "echo $1", "+", "+"}, "+\n", "", 0},
		// A letter that takes a value takes the next word, wherever it is in
		// its cluster.
		{[]string{"-oe", "errexit", "-c", flags}, errexit, "", 0},
		{[]string{"+oe", "errexit", "-c", flags}, plain, "", 0},
		{[]string{"-eo", "errexit", "-c", flags}, errexit, "", 0},
		{[]string{"-oO", "errexit", "extglob", "-c", "shopt extglob; echo $-"}, "extglob             \ton\nehBc\n", "", 0},
		{[]string{"-Onullglob", "-c", "shopt nullglob"}, "", bad("-g: invalid option"), 2},
		{[]string{"-oc", "--", "echo"}, "", "hail: line 0: hail: --: invalid option name\n", 2},
		{[]string{"-onounset", "-c", "echo"}, "", "hail: line 0: hail: -c: invalid option name\n", 2},
		{[]string{"--verbose=1", "-c", "echo hi"}, "", bad("--verbose=1: invalid option"), 2},
		// A long option takes no value after "=", and comes only before
		// the first short option or plus form. After it, bash reads "--"
		// as letters, and refuses the first "-".
		{[]string{"--norc=1", "-c", "echo hi"}, "", bad("--norc=1: invalid option"), 2},
		{[]string{"--rcfile=x", "-c", "echo hi"}, "", bad("--rcfile=x: invalid option"), 2},
		{[]string{"--norc", "--noprofile=", "-c", "echo hi"}, "", bad("--noprofile=: invalid option"), 2},
		{[]string{"--bogus=1", "-c", "echo hi"}, "", bad("--bogus=1: invalid option"), 2},
		{[]string{"-e", "--noediting", "-c", "echo hi"}, "", "hail: --: invalid option\n", 1},
		{[]string{"-o", "errexit", "--norc", "-c", "echo hi"}, "", "hail: --: invalid option\n", 1},
		{[]string{"-e", "--bogus", "-c", "echo hi"}, "", "hail: --: invalid option\n", 1},
		{[]string{"+e", "--norc", "-c", "echo hi"}, "", bad("--: invalid option"), 2},
		{[]string{"-x", "--noediting", "-c", "echo hi"}, "", bad("--: invalid option"), 2},
		{[]string{"-O", "extglob", "--norc", "-c", "echo hi"}, "", bad("--: invalid option"), 2},
		{[]string{"--norc", "--noprofile", "-c", "echo hi"}, "hi\n", "", 0},
		{[]string{"-e", "-c"}, "", "hail: -c: option requires an argument\n", 1},
		{[]string{"+e", "-c"}, "", "hail: -c: option requires an argument\n", 2},
		{[]string{"-r", "+r"}, "", bad("+r: invalid option"), 2},
		{[]string{"-e", "-r", "+r"}, "", "hail: +r: invalid option\n", 1},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			want := strings.Replace(tt.stderr, usageMark, usageText("hail"), 1)
			stdout, stderr, st := runPlain(t, "", tt.args...)
			if stdout != tt.stdout || stderr != want || st.Code != tt.status {
				t.Errorf("hail gives %q, %q, %d, want %q, %q, %d", stdout, stderr, st.Code, tt.stdout, want, tt.status)
			}
			if bash == "" {
				return
			}
			stdout, stderr, st = runPlain(t, bash, tt.args...)
			want, usage := strings.CutSuffix(tt.stderr, usageMark)
			if usage {
				// Only the error is compared, and bash gives its own usage
				// after it.
				var rest string
				stderr, rest, _ = strings.Cut(stderr, "\n")
				stderr += "\n"
				if !strings.HasPrefix(rest, "Usage:") {
					t.Errorf("bash gives no usage after the error: %q", rest)
				}
			}
			if stdout != tt.stdout || stderr != want || st.Code != tt.status {
				t.Errorf("bash gives %q, %q, %d, want %q, %q, %d", stdout, stderr, st.Code, tt.stdout, want, tt.status)
			}
		})
	}
}

// TestListOptions runs hail with a lone -o, +o, -O or +O, which lists the
// options as bash lists them while it reads its command line, and then
// reads the commands of standard input, here none. When bash 5.3 is on the
// path, the test compares the whole output with what bash gives.
func TestListOptions(t *testing.T) {
	bash := findBash53(t)
	if bash == "" {
		t.Log("bash 5.3 is not on the path, so the test does not compare the listings with bash")
	}
	for _, tt := range []struct {
		args []string
		// first is the first line of the output, and lines its number of
		// lines.
		first  string
		lines  int
		status int
	}{
		{[]string{"-o"}, "allexport      \toff", 27, 0},
		{[]string{"+o"}, "set +o allexport", 27, 0},
		{[]string{"-O"}, "array_expand_once   \toff", 59, 0},
		{[]string{"+O"}, "shopt -u array_expand_once", 59, 0},
		{[]string{"-e", "-o", "vi", "-o"}, "allexport      \toff", 27, 0},
		{[]string{"-o", "vi", "+o", "emacs", "+o"}, "set +o allexport", 27, 0},
		{[]string{"-o", "vi", "+o", "vi", "-o"}, "allexport      \toff", 27, 0},
		{[]string{"+o", "emacs", "-o"}, "allexport      \toff", 27, 0},
		{[]string{"--noediting", "-o"}, "allexport      \toff", 27, 0},
		{[]string{"-a", "-O", "extglob", "-O"}, "array_expand_once   \toff", 59, 0},
		{[]string{"-oe"}, "allexport      \toff", 27, 0},
		{[]string{"+oe"}, "set +o allexport", 27, 0},
		{[]string{"-Oo"}, "array_expand_once   \toff", 86, 0},
		{[]string{"-e", "+eo"}, "set +o allexport", 27, 0},
		// The listing comes before an error later in the cluster.
		{[]string{"-oZ"}, "allexport      \toff", 27, 2},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			stdout, stderr, st := runPlain(t, "", tt.args...)
			lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
			if lines[0] != tt.first || len(lines) != tt.lines || st.Code != tt.status {
				t.Errorf("hail gives %d lines from %q, and status %d, want %d lines from %q, and status %d\n%s%s", len(lines), lines[0], st.Code, tt.lines, tt.first, tt.status, stdout, stderr)
			}
			if bash == "" {
				return
			}
			bout, berr, bst := runPlain(t, bash, tt.args...)
			// After an error, hail gives the help of ox and bash its own
			// usage (D38), so only the line of the error is compared.
			stderr, _, _ = strings.Cut(stderr, "\n")
			berr, _, _ = strings.Cut(berr, "\n")
			if stdout != bout || stderr != berr || st.Code != bst.Code {
				t.Errorf("hail gives %q, %q, %d, and bash %q, %q, %d", stdout, stderr, st.Code, bout, berr, bst.Code)
			}
		})
	}
}

// runPlain runs hail, or the shell at path when path is not empty, under
// the name hail, with an environment that holds only a new HOME and PATH.
func runPlain(t *testing.T, path string, args ...string) (string, string, proc.Status) {
	t.Helper()
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "XDG_CONFIG_HOME=" + filepath.Join(home, ".config")}
	if path == "" {
		self, err := os.Executable()
		if err != nil {
			t.Skipf("finding the test binary: %v", err)
		}
		path, env = self, append(env, asHail+"=1")
	}
	return runProgram(t, 60*time.Second, path, env, append([]string{"hail"}, args...)...)
}

// findBash53 returns the path of bash on the path when it is bash 5.3, the
// release that hail follows, and "" otherwise.
func findBash53(t *testing.T) string {
	t.Helper()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, "bash")
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		stdout, _, st := runPlain(t, p, "-c", `echo "${BASH_VERSINFO[0]}.${BASH_VERSINFO[1]}"`)
		if st.Code == 0 && stdout == "5.3\n" {
			return p
		}
		return ""
	}
	return ""
}
