package sysctl

import (
	"bytes"
	"context"
	"io/fs"
	"path"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of sysctl and compares the answers with sysctl
// of procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Sysctl)
}

// procSys returns a file system in memory with a small /proc/sys.
func procSys(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"proc", "proc/sys", "proc/sys/kernel", "proc/sys/kernel/random", "proc/sys/net", "proc/sys/net/eth0.100", "etc"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		"proc/sys/kernel/ostype":           "Linux\n",
		"proc/sys/kernel/printk":           "4\t4\t1\t7\n",
		"proc/sys/kernel/random/poolsize":  "256\n",
		"proc/sys/net/eth0.100/forwarding": "0\n",
		"etc/sysctl.conf":                  "kernel.ostype = Hail\n",
	} {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(data))
		f.Close()
	}
	return mem
}

// TestParameters checks what sysctl writes and sets in the /proc/sys in
// memory, as sysctl of procps-ng 4.0.7 writes it.
func TestParameters(t *testing.T) {
	tests := []struct {
		args   []string
		out    string
		status int
		ostype string
	}{
		{[]string{"kernel.ostype"}, "kernel.ostype = Linux\n", 0, "Linux\n"},
		{[]string{"-n", "kernel.ostype", "kernel.printk"}, "Linux\n4\t4\t1\t7\n", 0, "Linux\n"},
		{[]string{"-N", "kernel/ostype"}, "kernel.ostype\n", 0, "Linux\n"},
		{[]string{"-b", "kernel.ostype"}, "Linux", 0, "Linux\n"},
		{[]string{"kernel.random"}, "kernel.random.poolsize = 256\n", 0, "Linux\n"},
		{[]string{"net/eth0.100/forwarding"}, "net.eth0/100.forwarding = 0\n", 0, "Linux\n"},
		{[]string{"-a"}, "kernel.ostype = Linux\nkernel.printk = 4\t4\t1\t7\nkernel.random.poolsize = 256\nnet.eth0/100.forwarding = 0\n", 0, "Linux\n"},
		{[]string{"-a", "-r", "^kernel.r"}, "kernel.random.poolsize = 256\n", 0, "Linux\n"},
		{[]string{"kernel.ostype=Hurd"}, "kernel.ostype = Hurd\n", 0, "Hurd"},
		{[]string{"-q", "-w", "kernel.ostype = Hurd"}, "", 0, "Hurd"},
		{[]string{"--dry-run", "kernel.ostype=Hurd"}, "kernel.ostype = Hurd\n", 0, "Linux\n"},
		{[]string{"-p"}, "kernel.ostype = Hail\n", 0, "Hail"},
		{[]string{"--system"}, "* Applying /etc/sysctl.conf ...\nkernel.ostype = Hail\n", 0, "Hail"},
	}
	for _, test := range tests {
		mem := procSys(t)
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"sysctl"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/",
		}
		st := Sysctl.Run(context.Background(), inv).Status
		data, err := fs.ReadFile(mem, "proc/sys/kernel/ostype")
		if err != nil {
			t.Fatal(err)
		}
		if out.String() != test.out || st != test.status || string(data) != test.ostype {
			t.Errorf("%v: got %q, %d, %q; want %q, %d, %q", test.args, out.String(), st, data, test.out, test.status, test.ostype)
		}
	}
}

// secretFS is a file system that refuses two files, as the kernel does.
type secretFS struct {
	*vfs.Mem
}

// Resolve returns the file system itself, for the path p.
func (f secretFS) Resolve(p string) (fs.FS, string, error) {
	_, name, err := f.Mem.Resolve(p)
	return f, name, err
}

// OpenFile opens the file name with the flags flag.
func (f secretFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	if err := refuse(name); err != nil {
		return nil, err
	}
	return f.Mem.OpenFile(name, flag, perm)
}

// refuse returns the error that a read of the file name gives.
func refuse(name string) error {
	switch path.Base(name) {
	case "stable_secret":
		return &fs.PathError{Op: "read", Path: name, Err: syscall.EIO}
	case "cad_pid":
		return &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}
	}
	return nil
}

// TestRefused checks the parameters that cannot be read. sysctl of
// procps-ng 4.0.8 names one that needs more rights, also with -a, and says
// nothing about a stable_secret that nobody has set.
func TestRefused(t *testing.T) {
	const denied = "sysctl: permission denied on key 'kernel.cad_pid'\n"
	for _, tt := range []struct {
		args   []string
		out    string
		status int
	}{
		{[]string{"-a", "-r", "cad_pid|ostype|secret|flush"}, denied + "kernel.ostype = Linux\n", 1},
		{[]string{"kernel"}, denied + "kernel.ostype = Linux\nkernel.printk = 4\t4\t1\t7\nkernel.random.poolsize = 256\n", 1},
		{[]string{"-e", "kernel.cad_pid"}, denied, 1},
		{[]string{"kernel.stable_secret"}, "", 0},
		{[]string{"kernel.flush"}, "", 0},
		{[]string{"-a", "-N", "-r", "cad_pid"}, "kernel.cad_pid\n", 0},
	} {
		mem := procSys(t)
		for name, mode := range map[string]fs.FileMode{"cad_pid": 0o600, "stable_secret": 0o600, "flush": 0o200} {
			f, err := vfs.OpenFile(mem, "proc/sys/kernel/"+name, vfs.O_WRONLY|vfs.O_CREATE, mode)
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"sysctl"}, tt.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: secretFS{mem}, Dir: "/",
		}
		if st := Sysctl.Run(context.Background(), inv).Status; out.String() != tt.out || st != tt.status {
			t.Errorf("%v: got %q, %d; want %q, %d", tt.args, out.String(), st, tt.out, tt.status)
		}
	}
}

// TestSearchLimit checks that a search that takes too many steps is an error,
// and that sysctl sets no parameter then (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	const msg = ": the regular expression takes too many steps\n"
	for _, test := range []struct {
		args []string
		out  string
	}{
		{[]string{"-r", `(.)\1`, "kernel.ostype"}, "sysctl: kernel.ostype" + msg},
		{[]string{"-r", `(.)\1`, "-p"}, "sysctl: /etc/sysctl.conf(1)" + msg},
		{[]string{"-r", `(.)\1`, "--system"}, "sysctl: /etc/sysctl.conf(1)" + msg + "* Applying /etc/sysctl.conf ...\n"},
	} {
		mem := procSys(t)
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"sysctl"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/",
		}
		st := Sysctl.Run(context.Background(), inv).Status
		data, err := fs.ReadFile(mem, "proc/sys/kernel/ostype")
		if err != nil {
			t.Fatal(err)
		}
		if out.String() != test.out || st != 1 || string(data) != "Linux\n" {
			t.Errorf("%v: got %q, %d, %q, want %q, 1", test.args, out.String(), st, data, test.out)
		}
	}
}
