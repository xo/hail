package hostname

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of both applets and compares the answers with
// GNU inetutils. The name of the host differs from host to host, so the
// cases cover the errors.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Hostname)
	applettest.GoldenFile(t, Dnsdomainname, "dnsdomainname")
}

// TestNames checks what the applets print on a fixed host.
func TestNames(t *testing.T) {
	mem := vfs.NewMem()
	mem.Mkdir("etc", 0o755)
	f, _ := vfs.OpenFile(mem, "etc/hosts", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	io.WriteString(f, "# hosts\n127.0.0.1 localhost\n10.0.0.2 box.example.org box b2 # a comment\n::2 box.example.org box\n")
	f.Close()
	sys := &applet.FixedSystem{Info: applet.Uname{Nodename: "box"}}
	tests := []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Hostname, nil, "box\n"},
		{Hostname, []string{"-f"}, "box.example.org\n"},
		{Hostname, []string{"--long"}, "box.example.org\n"},
		{Hostname, []string{"-d"}, "example.org\n"},
		{Hostname, []string{"-a"}, "box b2\n"},
		{Hostname, []string{"-i"}, "10.0.0.2 ::2\n"},
		{Hostname, []string{"-y"}, "(none)\n"},
		{Hostname, []string{"-s", "x"}, "box\n"},
		{Hostname, []string{"x"}, "hostname: sethostname: Operation not permitted\n"},
		{Dnsdomainname, nil, "example.org\n"},
	}
	for _, tc := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{tc.cmd.Name}, tc.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C"},
			Host: applet.Host{System: sys}, Applet: tc.cmd.Name,
		}
		tc.cmd.Run(context.Background(), inv)
		if out.String() != tc.want {
			t.Errorf("%s %q: got %q, want %q", tc.cmd.Name, tc.args, out.String(), tc.want)
		}
	}
}
