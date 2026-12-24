package scp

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
	"github.com/xo/hail/applets/cp"
	"github.com/xo/hail/applets/sftpserver"
	"github.com/xo/hail/vfs"
)

const (
	// realServer is the server of OpenSSH.
	realServer = "/usr/lib/ssh/sftp-server"
	// scpEnv makes the test binary run the applet in place of the tests.
	scpEnv = "HAIL_TEST_SCP"
)

func TestMain(m *testing.M) {
	if os.Getenv(scpEnv) != "" {
		applet.Main(Scp)
	}
	os.Exit(m.Run())
}

// tree makes the files of a test.
func tree(t *testing.T, dir string) {
	t.Helper()
	at := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	dirs := []string{"r", "r/sub", "r/sub/deep", "r/empty", "l"}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		"r/one": "1\n", "r/two": strings.Repeat("two", 50000), "r/a b": "ab",
		"r/sub/f": "f", "r/sub/deep/g": "g", "l/up": "up", "l/long": strings.Repeat("x", 200), "l/ex": "ex",
	} {
		p, mode := filepath.Join(dir, name), os.FileMode(0o644)
		if name == "l/ex" {
			mode = 0o751
		}
		if err := os.WriteFile(p, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("one", filepath.Join(dir, "r/link")); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(dirs)
	for _, d := range dirs {
		if err := os.Chtimes(filepath.Join(dir, d), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// files lists the files under dir with their modes, times and bytes.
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
		if fi.ModTime().Year() == 2020 {
			b.WriteString(" 2020")
		}
		if fi.Mode().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			b.WriteString(" " + string(data[:min(len(data), 9)]) + strings.Repeat("#", len(data)%97))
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

// runReal runs scp of OpenSSH in dir. It starts no ssh, because -S names a
// script of the test, and it gets a home of its own.
func runReal(t *testing.T, dir string, env, argv []string) result {
	t.Helper()
	cmd := exec.Command("scp", argv...)
	cmd.Dir, cmd.Env = dir, env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return result{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

// runApplet runs the applet in dir with real programs.
func runApplet(dir string, env, argv []string) result {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"scp"}, argv...), Applet: "scp", Direct: true,
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: env, Umask: 0o022,
		Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o022},
	}
	res := Scp.Run(context.Background(), inv)
	return result{stdout.String(), stderr.String(), res.Status}
}

// script writes the program that takes the place of ssh. It runs the
// command of its last argument here.
func script(t *testing.T, dir string) {
	t.Helper()
	text := "#!/bin/sh\nfor a; do :; done\ncase $a in\nsftp) exec " + realServer + ";;\n*) exec /bin/sh -c \"$a\";;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// copies are the commands of TestCompare, without the flags for ssh.
var copies = []string{
	"l/up H:new",
	"l/up H:r",
	"l/up H:r/",
	"l/up H:nodir/x",
	"l/up H:nodir/",
	"l/up l/ex H:r",
	"l/up l/ex H:nodir",
	"l/up l/nope H:r",
	"l/nope l/up H:r",
	"-p l/up l/ex H:r/sub",
	"-r l H:copy",
	"-r l H:r",
	"-rp l/ H:copy",
	"l H:copy",
	"-r l/../l/. H:copy",
	"l/long H:r/two",
	"l/up H:r/nope/x",
	"H:r/one new",
	"H:r/one l",
	"H:r/two l/up",
	"H:r/one H:r/two l",
	"H:r/one H:r/two nodir",
	"H:r/nope l",
	"H:r/nope H:r/one l",
	"H:r/one l/nope/x",
	"-p H:r/one H:r/link l",
	"-r H:r copy",
	"-r H:r/ l",
	"-rp H:r copy",
	"-r H:r/$SUB l",
	"-r H:r/'sub' l",
	"-r H:~/r/sub l",
	"-rp H:r/sub l/copy",
	"H:r l",
	"H:r/sub/* l",
	"H:r/* l",
	"H:r/{one,two} l",
	"H:r/{one,sub/f} l",
	"H:r/o?e l",
	"H:r/[ot]*e l/x",
	"H:r/one H:new",
	"H:r/one H:l",
	"-r H:r H:l",
	"-p H:r/one H:r/two H:l",
	"H:r/one l/up H:r/sub",
	"H:r/nope H:l",
	"l/up new",
	"-r r/sub l/up nodir",
	"-r r/sub l",
	"l/nope new",
	"-p l/ex new",
	"-d l/ex new",
	"-d H:r/one new",
	"-d l/ex H:new",
	"bad'user@H:r/one l",
	"-l 100000000 H:r/two l",
	"-X buffer=1000 -X nrequests=3 H:r/two l",
	"scp://me@H/r/one new",
	"scp://H/r/one scp://H:22/l/",
	"scp://H:x/r/one new",
	"scp:///x new",
	"scp://[::1]/r/one new",
	"[::1]:r/one new",
	"~/r/one H:l",
	"H:~/r/one l",
	"H:~ l",
	"H:~//r/one l",
	"-R H:r/one H:new",
	"-Rrp H:r H:copy",
	"-R H:r/one u#x@H:new",
	"-v H:r/one new",
	"-v l/up H:new",
	"-vp l/up new",
	"-vr l H:copy",
}

// TestCompare runs the commands of copies with scp of OpenSSH and with the
// applet, over the SFTP protocol and over the old protocol. For the old one,
// the applet is also the program on the other host. It compares the
// outputs, the statuses and the files.
func TestCompare(t *testing.T) {
	if _, err := exec.LookPath("scp"); err != nil || runtime.GOOS != "linux" {
		t.Skip("no scp")
	}
	if _, err := os.Stat(realServer); err != nil {
		t.Skip("no " + realServer)
	}
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "scp"), []byte("#!/bin/sh\n"+scpEnv+"=1 exec '"+self+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	do := func(t *testing.T, line, flag string, local, remote bool) (result, string) {
		dir := filepath.Join(t.TempDir(), "x")
		tree(t, dir)
		script(t, dir)
		path := os.Getenv("PATH")
		if remote {
			path = bin + ":" + path
		}
		env := []string{"PATH=" + path, "HOME=" + dir, "LC_ALL=C.UTF-8", "TZ=UTC", "SUB=sub"}
		argv := []string{"-S", "./ssh"}
		if flag != "" {
			argv = append(argv, flag)
		}
		argv = append(argv, strings.Fields(strings.ReplaceAll(line, "H", "127.0.0.1"))...)
		var r result
		if local {
			r = runApplet(dir, env, argv)
		} else {
			// only the program that ssh starts is another one
			r = runReal(t, dir, env, argv)
		}
		clean := strings.NewReplacer(dir, "DIR").Replace
		r.stdout, r.stderr = clean(r.stdout), clean(r.stderr)
		if strings.Contains(line, "-v") {
			// a debug message of OpenSSH is no promise
			var keep []string
			for _, l := range strings.SplitAfter(r.stderr, "\n") {
				if !strings.Contains(l, "debug1: ") {
					keep = append(keep, l)
				}
			}
			slices.Sort(keep)
			r.stderr = strings.Join(keep, "")
		}
		return r, files(t, dir)
	}
	for _, line := range copies {
		t.Run("sftp/"+line, func(t *testing.T) {
			want, wantFiles := do(t, line, "", false, false)
			got, gotFiles := do(t, line, "", true, false)
			check(t, want, got, wantFiles, gotFiles)
		})
		t.Run("old/"+line, func(t *testing.T) {
			want, wantFiles := do(t, line, "-O", false, false)
			for _, side := range []struct {
				name          string
				local, remote bool
			}{{"client", true, false}, {"server", false, true}, {"both", true, true}} {
				t.Run(side.name, func(t *testing.T) {
					got, gotFiles := do(t, line, "-O", side.local, side.remote)
					check(t, want, got, wantFiles, gotFiles)
				})
			}
		})
	}
}

// check compares two runs.
func check(t *testing.T, want, got result, wantFiles, gotFiles string) {
	t.Helper()
	if got != want {
		t.Errorf("real %q\nhail %q", []any{want.stdout, want.stderr, want.status}, []any{got.stdout, got.stderr, got.status})
	}
	if gotFiles != wantFiles {
		w, g := strings.Split(wantFiles, "\n"), strings.Split(gotFiles, "\n")
		for i := range min(len(w), len(g)) {
			if w[i] != g[i] {
				t.Errorf("files:\nreal %q\nhail %q", w[i:min(i+3, len(w))], g[i:min(i+3, len(g))])
				return
			}
		}
		t.Errorf("files: %d, want %d", len(g), len(w))
	}
}

// rootUsers gives the ID of root to the server in memory.
type rootUsers struct{ applet.Users }

func (rootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

// memory runs programs in memory, and the applet sftp-server in place of the
// server of OpenSSH.
type memory struct{ applettest.Programs }

func (m memory) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if argv[0] == realServer {
		argv = append([]string{"sftp-server"}, argv[1:]...)
	}
	return m.Programs.Run(ctx, inv, argv)
}

// programs returns the programs of the cases: the script ./ssh, which
// writes its arguments to the file args, sftp-server, and scp for the old
// protocol.
func programs() memory {
	p := applettest.Programs{}
	server := func(ctx context.Context, inv *applet.Invocation) applet.Result {
		inv.Host.Users = rootUsers{inv.Host.Users}
		inv.Args = []string{"sftp-server"}
		return sftpserver.SftpServer.Run(ctx, inv)
	}
	p["scp"] = Scp
	p["sftp-server"] = &applet.Command{Name: "sftp-server", Run: server}
	p["run"] = &applet.Command{Name: "run", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		res, err := inv.Runner.Run(ctx, inv, strings.Fields(inv.Args[len(inv.Args)-1]))
		if err != nil {
			return applet.Exit(127)
		}
		return res
	}}
	p["ssh"] = &applet.Command{Name: "ssh", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		last := inv.Args[len(inv.Args)-1]
		f, err := inv.OpenFile("args", vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o644)
		if err != nil {
			return applet.Exit(1)
		}
		_, _ = io.WriteString(f, strings.Join(inv.Args[1:], "\n")+"\n")
		_ = f.Close()
		if last == "sftp" {
			return server(ctx, inv)
		}
		return p["run"].Run(ctx, inv)
	}}
	p["false"] = &applet.Command{Name: "false", Run: func(context.Context, *applet.Invocation) applet.Result { return applet.Exit(1) }}
	p["cp"] = cp.Cp
	return memory{p}
}

// TestGolden runs the cases of scp and compares the answers with scp of
// OpenSSH.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Scp, "scp", programs())
}

// other is a program on the other side of a connection.
type other func(r io.Reader, w io.Writer)

func (o other) Run(_ context.Context, inv *applet.Invocation, _ []string) (applet.Result, error) {
	o(inv.Stdin, inv.Stdout)
	return applet.Exit(0), nil
}

// sends is a program that sends data and ends its output. It reads its input
// to the end, so that no answer of scp meets a closed pipe.
func sends(data string) other {
	return func(r io.Reader, w io.Writer) {
		task := applet.Go(func() { _, _ = io.Copy(io.Discard, r) })
		_, _ = io.WriteString(w, data)
		if c, ok := w.(io.Closer); ok {
			_ = c.Close()
		}
		_ = task.Wait()
	}
}

// against runs scp in memory with the program o on the other side, and
// returns the status, the messages and the names of the files in the
// working directory /w and above it.
func against(t testing.TB, o applet.Runner, args ...string) (status int, stderr string, names []string) {
	t.Helper()
	ns := vfs.NewMemAs(0, 0, nil)
	for _, d := range []string{"w", "w/t"} {
		if err := ns.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"scp"}, args...), Applet: "scp", Direct: true,
		Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &out,
		FS: ns, Dir: "/w", Umask: 0o022, Runner: o,
	}
	res := Scp.Run(context.Background(), inv)
	err := fs.WalkDir(ns, ".", func(p string, _ fs.DirEntry, err error) error {
		if p != "." && p != "w" && p != "w/t" {
			names = append(names, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.Status, out.String(), names
}

// TestHostileSource checks that a source of the old protocol cannot write a
// file that the user did not ask for.
func TestHostileSource(t *testing.T) {
	for _, tt := range []struct {
		args, send string
		status     int
		want       string
		names      []string
	}{
		{"H:a t", "C0644 1 a\nx\x00", 0, "", []string{"w/t/a"}},
		{"H:a t", "C0644 1 b\nx\x00", 1, "filename does not match request", nil},
		{"H:a t", "C0644 1 ../a\nx\x00", 1, "unexpected filename: ../a", nil},
		{"H:a t", "C0644 1 /w/a\nx\x00", 1, "unexpected filename: /w/a", nil},
		{"H:.. t", "C0644 1 ..\nx\x00", 1, "unexpected filename: ..", nil},
		{"-T H:a t", "C0644 1 ../a\nx\x00", 1, "unexpected filename: ../a", nil},
		{"-T H:a t", "C0644 1 b\nx\x00", 0, "", []string{"w/t/b"}},
		{"H:a t", "D0755 0 a\nE\n", 1, "received directory without -r", nil},
		{"-r H:d t", "D0755 0 .ssh\nC0644 1 x\nx\x00E\n", 1, "filename does not match request", nil},
		{"-r H:~ t", "D0755 0 home\nE\n", 0, "", []string{"w/t/home"}},
		{"-r H:~/d t", "D0755 0 home\nE\n", 1, "filename does not match request", nil},
		{"-r H:~ t", "D0755 0 ../home\nE\n", 1, "unexpected filename: ../home", nil},
		{"-r H:d t", "D0755 0 ..\nC0644 1 x\nx\x00E\n", 1, "unexpected filename: ..", nil},
		{"-r H:d t", "D0755 0 d\nC0644 1 x\nx\x00E\n", 0, "", []string{"w/t/d", "w/t/d/x"}},
		{"-r H:d t", "D0755 0 d\nD0755 0 ..\nE\nE\n", 1, "unexpected filename: ..", []string{"w/t/d"}},
		{"-r H:x/d/ t", "D0755 0 d\nE\nC0644 1 .profile\nx\x00", 1, "filename does not match request", []string{"w/t/d"}},
		{"H:x/{a,b*}.c t", "C0644 0 a.c\n\x00C0644 0 bcd.c\n\x00C0644 0 c.c\n\x00", 1, "filename does not match request", []string{"w/t/a.c", "w/t/bcd.c"}},
		{"H:a t", "C0644 9223372036854775807 a\nx", 1, "dropped connection", []string{"w/t/a"}},
		{"H:a t", "C0644 9223372036854775808 a\nx", 1, "size out of range", nil},
		{"H:a t", "C0644 -1 a\nx", 1, "size not present", nil},
		{"H:a t", "C064 1 a\nx", 1, "bad mode", nil},
		{"H:a t", "C0644 1 a\x00b\nx", 1, "nul byte in filename", nil},
		{"H:a t", "\n", 1, "unexpected <newline>", nil},
		{"H:a t", "C0644 1", 1, "lost connection", nil},
		{"H:a t", "T1 0 x\n", 1, "atime.sec not present", nil},
		{"H:a t", "\x01\x1b[2Jbad\n", 1, "\\033[2Jbad\n", nil},
		{"H:a t", "No match.\n", 1, "No match.\n", nil},
		{"H:a{ t", "", 255, "invalid brace pattern", nil},
	} {
		o := sends(tt.send)
		status, stderr, names := against(t, o, append([]string{"-O"}, strings.Fields(tt.args)...)...)
		if status != tt.status || !strings.Contains(stderr, tt.want) || tt.want == "" && stderr != "" || !slices.Equal(names, tt.names) {
			t.Errorf("%s with %q: status %d, %q, files %q", tt.args, tt.send, status, stderr, names)
		}
	}
	// a connection that goes on without an end
	endless := other(func(r io.Reader, w io.Writer) {
		// A pipe in memory has no buffer, so the answers need a reader.
		_ = applet.Go(func() { _, _ = io.Copy(io.Discard, r) })
		for {
			if _, err := io.WriteString(w, "yyyyyyyyyyyyyyyy"); err != nil {
				return
			}
		}
	})
	for _, args := range [][]string{{"-O", "H:a", "t"}, {"H:a", "t"}} {
		if status, stderr, names := against(t, endless, args...); status == 0 || len(names) > 0 {
			t.Errorf("%q: status %d, %q, files %q", args, status, stderr, names)
		}
	}
}

// TestHostileHome checks that a server cannot choose the name of the new
// file for a path in the home directory of another user, which only the
// server knows.
func TestHostileHome(t *testing.T) {
	str := func(s string) string { return string([]byte{0, 0, 0, byte(len(s))}) + s }
	packet := func(typ byte, id, rest string) string {
		return str(string(rune(typ)) + id + rest)
	}
	var asked []string
	server := other(func(r io.Reader, w io.Writer) {
		for {
			head := make([]byte, 4)
			if _, err := io.ReadFull(r, head); err != nil {
				return
			}
			b := make([]byte, int(head[2])<<8|int(head[3]))
			if _, err := io.ReadFull(r, b); err != nil {
				return
			}
			typ, reply := b[0], ""
			id := string(b[1:min(5, len(b))])
			switch typ {
			case 1:
				reply = packet(2, "\x00\x00\x00\x03", str("expand-path@openssh.com")+str("1"))
			case 200:
				asked = append(asked, string(b[5+4+len("expand-path@openssh.com")+4:]))
				body := string([]byte{104}) + id + "\x00\x00\x00\x01" + str("/h/.bashrc") + str("") + "\x00\x00\x00\x00"
				reply = str(body)
			case 7, 17:
				reply = str(string([]byte{105}) + id + "\x00\x00\x00\x05\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x81\xa4")
			case 3:
				reply = str(string([]byte{102}) + id + str("h"))
			case 5:
				if b[len(b)-5] == 0 && len(asked) < 9 {
					asked = append(asked, "", "", "", "", "", "", "", "")
					reply = str(string([]byte{103}) + id + str("x"))
					break
				}
				fallthrough
			default:
				st := byte(0)
				if typ == 5 {
					st = 1
				}
				reply = str(string([]byte{101}) + id + string([]byte{0, 0, 0, st}) + str("") + str(""))
			}
			if _, err := io.WriteString(w, reply); err != nil {
				return
			}
		}
	})
	for arg, want := range map[string]string{"H:~u/file": "w/t/file", "H:~u": "w/t/u", "H:~u/": "w/t/u"} {
		asked = nil
		status, stderr, names := against(t, server, arg, "t")
		if status != 0 || !slices.Equal(names, []string{want}) || asked[0] != "~u" {
			t.Errorf("%s: status %d, %q, files %q, asked %q", arg, status, stderr, names, asked)
		}
	}
}

// FuzzSink gives any bytes to a sink, and checks that it writes only in its
// target.
func FuzzSink(f *testing.F) {
	f.Add("T1 0 2 0\nC0644 1 a\nx\x00")
	f.Add("D0755 0 a\nC0644 1 b\nx\x00D0000 0 c\nE\nE\n")
	f.Add("\x01error\n\x02end\n")
	f.Fuzz(func(t *testing.T, data string) {
		_, _, names := against(t, sends(data), "-O", "-rp", "H:a", "t")
		for _, name := range names {
			if name != "w/t/a" && !strings.HasPrefix(name, "w/t/a/") {
				t.Fatalf("scp wrote %q", name)
			}
		}
	})
}
