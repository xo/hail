package sftpserver

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// serverEnv makes the test binary run the applet in place of the tests.
const serverEnv = "HAIL_TEST_SFTP_SERVER"

func TestMain(m *testing.M) {
	if os.Getenv(serverEnv) != "" {
		applet.Main(SftpServer)
	}
	os.Exit(m.Run())
}

// rootUsers gives the ID of root to a test in memory, whose list of users
// does not hold the user of the test.
type rootUsers struct{ applet.Users }

func (rootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

// TestGolden runs the cases of sftp-server and compares the answers with
// sftp-server of OpenSSH.
func TestGolden(t *testing.T) {
	applettest.Golden(t, &applet.Command{Name: SftpServer.Name, Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		inv.Host.Users = rootUsers{inv.Host.Users}
		return SftpServer.Run(ctx, inv)
	}})
}

// syslogNet gives the messages for /dev/log.
type syslogNet struct{ strings.Builder }

func (n *syslogNet) Dial(_ context.Context, network, address string) (io.WriteCloser, error) {
	if network != "unixgram" || address != "/dev/log" {
		return nil, os.ErrNotExist
	}
	return nopCloser{n}, nil
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// TestSyslog checks the messages for the system log.
func TestSyslog(t *testing.T) {
	for _, tt := range []struct {
		args   string
		status int
		want   string
	}{
		{"-u 999", 255, `<34>|fatal: Invalid umask "999"`},
		{"-p a -p b", 255, "<34>|fatal: Permitted requests already set"},
		{"-l foo", 1, `<35>|error: Invalid log level "foo"`},
		{"-l INFO -f LOCAL1", 0, "<142>|session opened for local user root from [UNKNOWN]"},
	} {
		n := new(syslogNet)
		inv := &applet.Invocation{
			Args:  append([]string{"sftp-server"}, strings.Fields(tt.args)...),
			Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
			FS: vfs.NewMem(), Dir: "/",
			Host: applet.Host{Users: rootUsers{applettest.Users()}, Net: n},
		}
		res := SftpServer.Run(context.Background(), inv)
		pri, text, _ := strings.Cut(tt.want, "|")
		if got := n.String(); res.Status != tt.status || !strings.HasPrefix(got, pri) || !strings.Contains(got, "]: "+text) {
			t.Errorf("%s: status %d, log %q", tt.args, res.Status, got)
		}
	}
}

// openssh runs a program of OpenSSH in the directory dir. It starts no
// ssh, and gets a home of its own.
func openssh(t *testing.T, dir, stdin string, argv ...string) string {
	t.Helper()
	if _, err := exec.LookPath(argv[0]); err != nil || runtime.GOOS != "linux" {
		t.Skip("no " + argv[0])
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), serverEnv+"=1", "HOME="+t.TempDir(), "LC_ALL=C", "TZ=UTC")
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("%v: %v\n%s", argv, err, out)
	}
	return string(out)
}

// self returns the test binary, which runs the applet for openssh.
func self(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	return p
}

func write(t *testing.T, p, data string, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(p, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSftpOfOpenSSH runs the client sftp of OpenSSH with the applet.
func TestSftpOfOpenSSH(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("0123456789abcde\n", 200000)
	write(t, filepath.Join(dir, "big"), big, 0o640)
	out := openssh(t, dir, `mkdir d
put big d/one
get d/one two
cp d/one d/three
rename d/three d/four
ln -s one d/link
ln d/one d/hard
chmod 600 d/four
ls d
ls -l d/one
df d
get -r d copy
rm d/*
rmdir d
version
`, "sftp", "-D", self(t)+" -e -u 027", "-b", "-")
	for _, name := range []string{"two", "copy/one", "copy/four", "copy/hard"} {
		if read(t, filepath.Join(dir, name)) != big {
			t.Errorf("%s has other bytes", name)
		}
	}
	for _, want := range []string{
		"d/four  d/hard  d/link  d/one", "-rw-r-----    ? ", "SFTP protocol version 3",
	} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), strings.Join(strings.Fields(want), " ")) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "d")); err == nil {
		t.Error("d is left")
	}
}

// TestScpOfOpenSSH runs scp of OpenSSH with the applet in place of ssh.
func TestScpOfOpenSSH(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "ssh"), "#!/bin/sh\nexec '"+self(t)+"'\n", 0o755)
	if err := os.MkdirAll(filepath.Join(dir, "a/b"), 0o750); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("xyz\n", 300000)
	write(t, filepath.Join(dir, "a/one"), big, 0o600)
	write(t, filepath.Join(dir, "a/b/two"), "two", 0o644)
	openssh(t, dir, "", "scp", "-S", "./ssh", "-rp", "a", "127.0.0.1:up")
	openssh(t, dir, "", "scp", "-S", "./ssh", "-rp", "127.0.0.1:up", "down")
	openssh(t, dir, "", "scp", "-S", "./ssh", "-3", "127.0.0.1:down/*e", "127.0.0.1:three")
	for name, want := range map[string]string{"up/one": big, "up/b/two": "two", "down/one": big, "down/b/two": "two", "three": big} {
		if read(t, filepath.Join(dir, name)) != want {
			t.Errorf("%s has other bytes", name)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "down/one")); err != nil || fi.Mode() != 0o600 {
		t.Errorf("the mode of down/one: %v, %v", fi, err)
	}
}
