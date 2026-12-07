package sysctl

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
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
