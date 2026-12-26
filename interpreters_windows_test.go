//go:build !no_applets && !no_applet_perl && !no_applet_python3 && !tinygo && !386

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/guests/python"
)

// hailOn runs the test binary as hail -c script in the directory dir, with
// only the programs of Windows on PATH, and returns its output.
func hailOn(t *testing.T, dir, script string) run {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, "TZ") && !strings.EqualFold(name, "PATH") {
			env = append(env, kv)
		}
	}
	env = append(env, asHail+"=1", `PATH=C:\Windows\System32`)
	return runProgram(t, self, dir, "", env, "hail", "-c", script)
}

// TestInterpretersWindows runs python3 and perl from the shell on Windows,
// with files under the paths of the shell, and programs that python starts.
func TestInterpretersWindows(t *testing.T) {
	now := time.Now().Format("2006-01-02 15")
	for _, tt := range []struct {
		name, script, out string
	}{
		{"python directory", `[ "$(python3 -c 'import os; print(os.getcwd())')" = "$PWD" ]; echo $?`, "0\n"},
		{"python files", `python3 -c 'open("o", "w").write("a"); open("o", "a").write("b")'; cat o`, "ab"},
		{"python path", `python3 -c 'import os, sys; print(sorted(os.listdir(sys.argv[1])))' "$PWD/d"`, "['x', 'y']\n"},
		{"python script", `python3 d/../s.py a "b c"`, "['d/../s.py', 'a', 'b c'] 7\n"},
		{"python chdir", `python3 -c 'import os, sys, subprocess as s; os.chdir(sys.argv[1]); print(os.listdir("."), s.check_output("ls", text=True))' "$PWD/d"`, "['x', 'y'] x\ny\n\n"},
		{"python module", `echo 'V = 8' > m.py; echo 'import m; print(m.V)' > t.py; python3 "$PWD/t.py"`, "8\n"},
		{"python status", `python3 -c 'raise SystemExit(3)'; echo $?`, "3\n"},
		{"python applet", `python3 -c 'import subprocess as s; print(s.run(["cat", "in"], capture_output=True, text=True).stdout)'`, "one two\n"},
		{"python windows program", `python3 -c 'import subprocess as s; print(s.run(["cmd.exe", "//c", "exit 5"]).returncode)'`, "5\n"},
		{"python extension", `python3 -c 'import subprocess as s; print(s.run(["cmd", "//c", "exit 6"]).returncode)'`, "6\n"},
		{"python shell", `python3 -c 'import subprocess as s; print(s.check_output("echo a b | tr a-z A-Z", shell=True, text=True), end="")'`, "A B\n"},
		{"python arguments", `python3 -c 'import subprocess as s; print(s.check_output(["printf", "%s,", "a b", "", "*", "$x", "\"q\""], text=True))'`, "a b,,*,$x,\"q\",\n"},
		{"python system", `python3 -c 'import os; print(os.system("exit 2") >> 8)'`, "2\n"},
		{"python cwd", `python3 -c 'import os, subprocess as s; print(s.check_output(["ls"], cwd="d", text=True), end=""); print(os.path.exists("d"))'`, "x\ny\nTrue\n"},
		{"python no program", `python3 -c '
import subprocess
try: subprocess.run(["no-such-program"])
except FileNotFoundError as e: print("none", e.filename)'`, "none no-such-program\n"},
		{"python time", `python3 -c 'import datetime, time; print(time.strftime("%Y-%m-%d %H")); print(datetime.datetime.now().strftime("%Y-%m-%d %H"))'`, now + "\n" + now + "\n"},
		{"date", `date '+%Y-%m-%d %H'; printf '%(%Y-%m-%d %H)T\n' -1`, now + "\n" + now + "\n"},
		{"perl directory", `[ "$(perl -MCwd -e 'print getcwd()')" = "$PWD" ]; echo $?`, "0\n"},
		{"perl files", `perl -e 'open(my $f, ">", "p") or die $!; print $f "x"; close $f; open($f, ">>", "p"); print $f "y"; close $f; print -s "p", "\n"'; cat p`, "2\nxy"},
		{"perl path", `perl -e 'opendir(my $d, $ARGV[0]) or die $!; print join(",", sort grep { !/^\./ } readdir $d), "\n"' "$PWD/d"`, "x,y\n"},
		{"perl lines", `perl -pi -e 's/one/ONE/' in2; cat in2`, "ONE two"},
		{"perl unlink", `perl -e 'print unlink("gone"), -e "gone" ? "there" : "", unlink("d"), -d "d" ? "d" : "", "\n"'`, "10d\n"},
		{"perl summer", `TZ='<-05>5<-04>4,M3.2.0/2,M11.1.0/2' perl -e 'print join(",", (localtime(1782907200))[2], (localtime(1767268800))[2]), "\n"'`, "8,7\n"},
		{"perl time", `perl -MPOSIX -e 'print strftime("%Y-%m-%d %H", localtime), "\n"'`, now + "\n"},
		{"perl status", `perl -e 'exit 4'; echo $?`, "4\n"},
		{"perl windows program", `perl -e 'print system("cmd.exe", "//c", "exit 5") >> 8, "\n"'`, "5\n"},
		{"perl extension", `perl -e 'print system("cmd //c exit 6") >> 8, "\n"'`, "6\n"},
		{"perl environment", `perl -e '$ENV{A} = "/c/x"; print qx(cmd //c "echo %A% & echo %TZ%")'`, "C:/x \n%TZ%\n"},
		{"perl process", `perl -e 'print $$ != 42, kill(0, $$), system("kill", "-0", $$), system("kill", "-0", getppid()), "\n"'`, "1100\n"},
		{"perl kill self", `perl -e 'kill "TERM", $$; sleep 5; print "no"'; echo $?`, "143\n"},
		{"perl kill", `"$BASH" -c 'echo $$ > pid; sleep 30' & n=0
while [ ! -s pid ] && [ $((n++)) -lt 100 ]; do sleep 0.1; done
perl -e 'print kill(0, @ARGV), kill("KILL", @ARGV), kill(0, 999999), $!{ESRCH} ? "ESRCH" : $!, "\n"' $(cat pid)`, "110ESRCH\n"},
		{"perl modules", `perl -MIPC::Cmd=run -MFile::Copy -e 'run(command => ["echo", "a b"], buffer => \my $b); print $b; copy("in", "c"); print -s "c", "\n"'`, "a b\n7\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, text := range map[string]string{
				"d/x": "", "d/y": "", "in": "one two", "in2": "one two", "gone": "",
				"s.py": "import sys\nprint(sys.argv, 7)\n",
			} {
				p := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			r := hailOn(t, dir, tt.script)
			if out := strings.ReplaceAll(r.stdout, "\r\n", "\n"); out != tt.out {
				t.Errorf("got %q, want %q, with the errors %q", out, tt.out, r.stderr)
			}
		})
	}
}

// asPython is the variable that makes the test binary run as the standalone
// binary cmd/python3, which is not hail (D95).
const asPython = "HAIL_TEST_AS_PYTHON"

// init runs the binary as cmd/python3 when asPython is set. A program that it
// starts from the same file is hail.
func init() {
	if os.Getenv(asPython) != "1" {
		return
	}
	_ = os.Unsetenv(asPython)
	_ = os.Setenv(asHail, "1")
	applet.Main(python.Python3)
}

// TestStandalonePythonWindows runs cmd/python3 with and without a hail on
// PATH. It starts each program through that hail.
func TestStandalonePythonWindows(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	bin := t.TempDir()
	hail := filepath.Join(bin, "hail.exe")
	if err := os.Link(self, hail); err != nil {
		b, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hail, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const system = `C:\Windows\System32`
	for _, tt := range []struct {
		name, path, script, out string
	}{
		{"program", bin + ";" + system, `import subprocess as s; print(s.run(["cmd", "//c", "exit 6"]).returncode)`, "6\n"},
		{"applet", bin + ";" + system, `import subprocess as s; print(s.check_output(["printf", "%s,", "a b", "c"], text=True))`, "a b,c,\n"},
		{"shell", bin + ";" + system, `import subprocess as s; print(s.check_output("echo a b | tr a-z A-Z", shell=True, text=True), end="")`, "A B\n"},
		{"cwd", bin + ";" + system, `import subprocess as s; print(s.check_output(["ls"], cwd="d", text=True), end="")`, "x\n"},
		{"no hail, no program", system, `print(6 * 7)`, "42\n"},
		{"no hail", system, `
import os, subprocess
for f in (lambda: subprocess.run(["cmd.exe", "/c", "exit 5"]), lambda: os.posix_spawn("cmd.exe", ["cmd.exe"], {})):
	try: f()
	except OSError as e: print(e.strerror)`, strings.Repeat("this python starts a program through hail, and hail is not on PATH\n", 2)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "d", "x"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			var env []string
			for _, kv := range os.Environ() {
				if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, "PATH") {
					env = append(env, kv)
				}
			}
			r := runProgram(t, self, dir, "", append(env, asPython+"=1", "PATH="+tt.path), "python3", "-c", tt.script)
			if out := strings.ReplaceAll(r.stdout, "\r\n", "\n"); out != tt.out {
				t.Errorf("got %q, want %q, with the errors %q", out, tt.out, r.stderr)
			}
		})
	}
}
