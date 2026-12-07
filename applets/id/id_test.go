package id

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

// TestGolden runs the cases of each applet and compares the answers with
// GNU coreutils. The cases cover what is the same on every host.
func TestGolden(t *testing.T) {
	for _, cmd := range []*applet.Command{Id, Groups, Whoami, Logname} {
		t.Run(cmd.Name, func(t *testing.T) {
			applettest.Golden(t, cmd)
		})
	}
}

const (
	passwd = "root:x:0:0::/root:/bin/bash\nken:x:1000:1000::/home/ken:/bin/bash\nnobody:x:65534:65534:Nobody:/:/usr/bin/nologin\n"
	group  = "root:x:0:brltty,root\nwheel:x:998:ken\nrender:x:989:ken\nken:x:1000:\nnobody:x:65534:\n"
)

// host returns a part Users on a file system in memory, for a process with
// the IDs ids, and the login user ID loginuid.
func host(t *testing.T, ids applet.IDs, loginuid string) *applet.FileUsers {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"etc", "proc", "proc/self"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"etc/passwd": passwd, "etc/group": group}
	if loginuid != "" {
		files["proc/self/loginuid"] = loginuid
	}
	for name, data := range files {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(f, data)
		f.Close()
	}
	return &applet.FileUsers{FS: mem, Process: &ids}
}

// run runs cmd with the arguments args on the users u.
func run(cmd *applet.Command, u applet.Users, args ...string) (string, int) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: &out, Env: applet.Environ{"LC_ALL=C"},
		Host: applet.Host{Users: u}, Applet: cmd.Name,
	}
	st := cmd.Run(context.Background(), inv).Status
	return out.String(), st
}

// TestUsers holds what GNU coreutils 9.12 printed for the same databases
// and IDs.
func TestUsers(t *testing.T) {
	ken := host(t, applet.IDs{UID: 1000, EUID: 1000, GID: 1000, EGID: 1000, Groups: []int{989, 998, 1000}}, "1000")
	setuid := host(t, applet.IDs{UID: 1000, EUID: 0, GID: 1000, EGID: 5, Groups: []int{998}}, "4294967295")
	tests := []struct {
		cmd  *applet.Command
		u    applet.Users
		args []string
		want string
		st   int
	}{
		{Id, ken, nil, "uid=1000(ken) gid=1000(ken) groups=1000(ken),989(render),998(wheel)\n", 0},
		{Id, ken, []string{"root"}, "uid=0(root) gid=0(root) groups=0(root)\n", 0},
		{Id, ken, []string{"0"}, "uid=0(root) gid=0(root) groups=0(root)\n", 0},
		{Id, ken, []string{"ken"}, "uid=1000(ken) gid=1000(ken) groups=1000(ken),998(wheel),989(render)\n", 0},
		{Id, ken, []string{"-u"}, "1000\n", 0},
		{Id, ken, []string{"-un"}, "ken\n", 0},
		{Id, ken, []string{"-Gn", "root", "ken"}, "root\nken wheel render\n", 0},
		{Id, ken, []string{"-G"}, "1000 989 998\n", 0},
		{Id, ken, []string{"-Gz", "ken"}, "1000\x00998\x00989\x00", 0},
		{Id, ken, []string{"-Gzn", "ken", "root"}, "ken\x00wheel\x00render\x00\x00root\x00\x00", 0},
		{Id, ken, []string{"-uz", "root", "ken"}, "0\x001000\x00", 0},
		{Id, ken, []string{"root", "nosuch", "ken"}, "uid=0(root) gid=0(root) groups=0(root)\nid: 'nosuch': no such user\nuid=1000(ken) gid=1000(ken) groups=1000(ken),998(wheel),989(render)\n", 1},
		{Id, ken, []string{"12345"}, "id: '12345': no such user\n", 1},
		{Id, setuid, nil, "uid=1000(ken) gid=1000(ken) euid=0(root) egid=5 groups=1000(ken),5,998(wheel)\n", 0},
		{Id, setuid, []string{"-g"}, "5\n", 0},
		{Id, setuid, []string{"-rg"}, "1000\n", 0},
		{Id, setuid, []string{"-gn"}, "id: cannot find name for group ID 5\n5\n", 1},
		{Groups, ken, nil, "ken render wheel\n", 0},
		{Groups, ken, []string{"ken", "root"}, "ken : ken wheel render\nroot : root\n", 0},
		{Groups, ken, []string{"nosuch"}, "groups: 'nosuch': no such user\n", 1},
		{Whoami, ken, nil, "ken\n", 0},
		{Whoami, setuid, nil, "root\n", 0},
		{Logname, ken, nil, "ken\n", 0},
		{Logname, setuid, nil, "logname: no login name\n", 1},
	}
	for _, tc := range tests {
		if got, st := run(tc.cmd, tc.u, tc.args...); got != tc.want || st != tc.st {
			t.Errorf("%s %q: got %q (%d), want %q (%d)", tc.cmd.Name, tc.args, got, st, tc.want, tc.st)
		}
	}
}
