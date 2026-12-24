package sftp

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/sftpserver"
	"github.com/xo/hail/vfs"
)

// realServer is the server of OpenSSH.
const realServer = "/usr/lib/ssh/sftp-server"

// rootUsers gives the ID of root to the server in memory.
type rootUsers struct{ applet.Users }

func (rootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

// memory runs the applet sftp-server in place of the server of OpenSSH and
// of the script ./ssh of the cases.
type memory struct{ applettest.Programs }

func (m memory) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if argv[0] == realServer {
		argv = append([]string{"sftp-server"}, argv[1:]...)
	}
	if argv[0] == "/bin/sh" {
		// the cases run only "exit 1" with a shell
		argv = []string{"false"}
	}
	return m.Programs.Run(ctx, inv, argv)
}

// TestGolden runs the cases of sftp and compares the answers with sftp of
// OpenSSH.
func TestGolden(t *testing.T) {
	server := &applet.Command{Name: "sftp-server", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		inv.Host.Users = rootUsers{inv.Host.Users}
		if inv.Args[0] == "./ssh" {
			text := strings.Join(inv.Args[1:], "\n") + "\n"
			f, err := inv.OpenFile("args", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
			if err != nil {
				return applet.Exit(1)
			}
			_, _ = io.WriteString(f, text)
			_ = f.Close()
		}
		inv.Args = inv.Args[:1]
		return sftpserver.SftpServer.Run(ctx, inv)
	}}
	no := &applet.Command{Name: "false", Run: func(context.Context, *applet.Invocation) applet.Result { return applet.Exit(1) }}
	applettest.GoldenRunner(t, Sftp, "sftp", memory{applettest.Programs{"sftp-server": server, "ssh": server, "false": no}})
}

// tree makes the files that the scripts of TestCompare use.
func tree(t *testing.T, dir string) {
	t.Helper()
	at := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, d := range []string{"r", "r/sub", "r/sub/deep", "r/empty", "l"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		"r/one": "1\n", "r/two": strings.Repeat("two", 50000), "r/[x]": "x", "r/a b": "ab", "r/.dot": "d",
		"r/sub/f": "f", "r/sub/deep/g": "g", "l/up": "up", "l/part": strings.Repeat("two", 100), "r/caf\xc3\xa9": "c", "r/esc\x1b[1m": "e",
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		hours := 0
		for _, c := range []byte(name) {
			hours += int(c)
		}
		mtime := at.Add(time.Duration(hours) * time.Hour)
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("one", filepath.Join(dir, "r/link")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"r/sub/deep", "r/sub", "r/empty", "r"} {
		if err := os.Chtimes(filepath.Join(dir, d), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// files lists the files under dir with their modes and bytes.
func files(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		b.WriteString(strings.TrimPrefix(p, dir) + " " + fi.Mode().String())
		switch {
		case fi.Mode().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			b.WriteString(" " + string(data[:min(len(data), 20)]) + "...")
			if fi.ModTime().Year() == 2020 {
				b.WriteString(fi.ModTime().UTC().String())
			}
			b.WriteString(" ")
			b.WriteString(strings.Repeat("#", len(data)%97))
		case fi.Mode()&fs.ModeSymlink != 0:
			to, err := os.Readlink(p)
			if err != nil {
				return err
			}
			b.WriteString(" -> " + to)
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// result is what a run gives.
type result struct {
	stdout, stderr string
	status         int
}

// runReal runs sftp of OpenSSH in dir. It starts no ssh, because argv names
// another program, and it gets a home of its own.
func runReal(t *testing.T, dir, stdin string, env, argv []string) result {
	t.Helper()
	cmd := exec.Command("sftp", argv...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return result{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

// runApplet runs the applet in dir with real programs.
func runApplet(dir, stdin string, env, argv []string) result {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"sftp"}, argv...), Applet: "sftp", Direct: true,
		Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: env, Umask: 0o022,
		Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o022},
	}
	res := Sftp.Run(context.Background(), inv)
	return result{stdout.String(), stderr.String(), res.Status}
}

// scripts are the commands that TestCompare gives to both programs. DIR is
// the directory of the test.
var scripts = []struct{ name, text string }{
	{"ls", "cd r\nls\nls -1\nls -a\nls -l\nls -ln\nls -lh\nls -la sub\nls -t\nls -tr\nls -S1 {one,two,link,sub}\nls -rS1 {one,two,link,sub}\nls -f1 sub/deep\nls -1r\nls sub\nls s*\nls {one,two}\nls -l o* t*\nls nope\nls n*\nls -z\nls -l one\nls -lnt {one,two,sub}\nls /\ndir empty\nls DIR/r/sub\nls -1a DIR/r\nls -l link\n"},
	{"get", "cd r\nlcd l\nget one\nget one uno\nget -p two dos\nget sub\nget -r sub\nget -r sub other\nget {one,two} x\nget * \nget o* nodir/x\nget nope\nget \\[x\\]\nget \"a b\" 'c d'\nget -P a* ..\nget -rp ../r/sub/ rec\nget link\nget\nget -q one\nget -Rp . all\nreget two part\nreget two part\nget -a one part\nreget one new\n"},
	{"put", "cd l\nlcd l\nput up\nput up down\nput -p up ../r/empty\nput *\nput -r ../r/sub\nput -r ../r/sub again\nput nope\nput * nodir\nput ../r/sub\nreput ../r/two part\nreput up up\nput\nput -r ../r/empty rec\nput ../r/{one,two} .\n"},
	{"change", "cd r\nmkdir d\nmkdir d\nmkdir -p d/e/f/\nmkdir d/x/y\nrmdir d/e\nrmdir d/e/f\nrename one uno\nrename uno two\nrename -l two sub/f\nln two hard\nln -s two soft\nsymlink nowhere else\nln nope x\ncp two copy\ncopy nope x\ncp sub y\nchmod 600 two\nchmod 0755 sub/*\nchmod 999 two\nchmod -h 600 link\nchmod\nchmod 600\nrm hard\nrm nope\nrm s*\nrm sub/deep/*\nrmdir sub\nrm \"a b\"\nchown x y\nchown 12\n"},
	{"directories", "pwd\nlpwd\ncd r/sub/deep/..\npwd\ncd\npwd\ncd nope\ncd r/one\ncd /\npwd\ncd DIR\nlcd r/sub\nlpwd\nlcd nope\nlcd ../one\nlmkdir new\nlmkdir new\nlmkdir -p a/b//c/\nlmkdir -p f/x\nlmkdir\nlumask 077\nlmkdir priv\nget DIR/r/one\nlumask 8\nlumask\nrmdir\ncd r cd\ncd -x\n"},
	{"words", "bogus\n  \n# comment\n-bogus\n@pwd\n@ -version\nVERSION\nversion x # y\nLS -1 r/su\\b\nls 'r/[x]'\nls r/[[]x]\nls \"r/\\[x\\]\"\nls r/\\[x\\]\nls 'r/a b'\nls r/a\\ b\nls \"r/a b\nls r/x\\\nprogress\nprogress\n!exit 3\n!echo hi; echo err >&2\nlls r\nlls -a r/sub\n! kill -9 $$\n?\nhelp\nbye\npwd\n"},
	{"flags", "version -z\nrename -z a b\nln -x\ndf -z\nmkdir -q\nput -z\nlls -z\nquit -x\npwd -1\nexit\nversion"},
	{"long", strings.Repeat("a", 2100) + "\n" + "ls " + strings.Repeat("a ", 200) + "\nversion"},
}

// TestCompare runs the scripts with sftp of OpenSSH and with the applet,
// both with the server of OpenSSH, and compares the outputs, the statuses
// and the files.
func TestCompare(t *testing.T) {
	if _, err := exec.LookPath("sftp"); err != nil || runtime.GOOS != "linux" {
		t.Skip("no sftp")
	}
	if _, err := os.Stat(realServer); err != nil {
		t.Skip("no " + realServer)
	}
	for _, mode := range []struct {
		name string
		argv []string
	}{
		{"input", []string{"-D", realServer + " -u 022"}},
		{"batch", []string{"-b", "-", "-D", realServer + " -u 022"}},
		{"verbose batch", []string{"-Nb", "-", "-R", "3", "-B", "1000", "-D", realServer + " -u 022"}},
		{"quiet", []string{"-q", "-D", realServer}},
		{"flags", []string{"-a", "-f", "-p", "-r", "-X", "nrequests=5", "-D", realServer}},
	} {
		for _, sc := range scripts {
			t.Run(mode.name+"/"+sc.name, func(t *testing.T) {
				text := sc.text
				if strings.Contains(mode.name, "batch") {
					// a "-" keeps a batch alive after an error
					text = "-" + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n-") + "\n"
				}
				var got [2]result
				var left [2]string
				for i, name := range []string{"real", "hail"} {
					dir := filepath.Join(t.TempDir(), name)
					tree(t, dir)
					env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LC_ALL=C.UTF-8", "TZ=UTC", "SHELL=/bin/sh"}
					in := strings.ReplaceAll(text, "DIR", dir)
					if i == 0 {
						got[i] = runReal(t, dir, in, env, mode.argv)
					} else {
						got[i] = runApplet(dir, in, env, mode.argv)
					}
					got[i].stdout = strings.ReplaceAll(got[i].stdout, dir, "DIR")
					got[i].stderr = strings.ReplaceAll(got[i].stderr, dir, "DIR")
					left[i] = files(t, dir)
					if mode.name == "flags" {
						// with -r, OpenSSH copies the files of a directory in
						// the order of the file system
						lines := strings.SplitAfter(got[i].stderr, "\n")
						slices.Sort(lines)
						got[i].stderr = strings.Join(lines, "")
					}
				}
				diff(t, "stdout", got[0].stdout, got[1].stdout)
				diff(t, "stderr", got[0].stderr, got[1].stderr)
				diff(t, "files", left[0], left[1])
				if got[0].status != got[1].status {
					t.Errorf("status %d, want %d", got[1].status, got[0].status)
				}
			})
		}
	}
}

// diff reports the first lines that differ.
func diff(t *testing.T, what, want, got string) {
	t.Helper()
	if want == got {
		return
	}
	w, g := strings.SplitAfter(want, "\n"), strings.SplitAfter(got, "\n")
	for i := range min(len(w), len(g)) {
		if w[i] != g[i] {
			t.Errorf("%s, line %d:\nreal %.200q\nhail %.200q\nafter %.200q", what, i+1, w[i:min(i+3, len(w))], g[i:min(i+3, len(g))], w[max(i-2, 0):i])
			return
		}
	}
	t.Errorf("%s: %d lines, want %d", what, len(g), len(w))
}

// TestEndless checks that sftp ends when the other side writes something
// else without an end.
func TestEndless(t *testing.T) {
	if _, err := exec.LookPath("yes"); err != nil || runtime.GOOS != "linux" {
		t.Skip("no yes")
	}
	dir := t.TempDir()
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	got := runApplet(dir, "", env, []string{"-q", "-D", "yes"})
	want := result{stderr: "Received message too long 2030729482\r\nEnsure the remote shell produces no output for non-interactive sessions.\r\n", status: 255}
	if got != want {
		t.Errorf("got %+q, want %+q", []any{got.stdout, got.stderr, got.status}, want.stderr)
	}
	if _, err := exec.LookPath("sftp"); err != nil {
		t.Skip("no sftp")
	}
	if real := runReal(t, dir, "", env, []string{"-q", "-D", "yes"}); real.status != want.status || !strings.HasPrefix(real.stderr, want.stderr) {
		// yes can write an error of its own after the message
		t.Errorf("OpenSSH gives %q, %d", real.stderr, real.status)
	}
}
