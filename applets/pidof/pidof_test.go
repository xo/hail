package pidof

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of pidof and compares the answers with pidof of
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pidof)
}

// fakeProcs returns a /proc in memory with a few processes.
func fakeProcs(t *testing.T) *applet.FileProcs {
	t.Helper()
	mem := vfs.NewMem()
	write := func(name, data string) {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(data))
		f.Close()
	}
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		pid       int
		comm, exe string
		state     string
		cmdline   string
	}{
		{10, "sleep", "/usr/bin/sleep", "S", "sleep\x0030\x00"},
		{20, "zzsl", "/w/zzsl", "S", "./zzsl\x0020\x00"},
		{30, "sleep", "/usr/bin/sleep", "S", "/usr/bin/sleep\x005\x00"},
		{40, "bash", "/usr/bin/bash", "S", "bash\x00/w/job.sh\x00"},
		{50, "kthreadd", "", "S", ""},
		{60, "sleep", "/usr/bin/sleep", "Z", ""},
	} {
		dir := fmt.Sprintf("proc/%d", p.pid)
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		write(dir+"/stat", fmt.Sprintf("%d (%s) %s 1 1 1 0 -1 0\n", p.pid, p.comm, p.state))
		write(dir+"/cmdline", p.cmdline)
		if p.exe != "" {
			if err := mem.Symlink(p.exe, dir+"/exe"); err != nil {
				t.Fatal(err)
			}
		}
	}
	return &applet.FileProcs{FS: mem}
}

// TestFind checks what pidof finds in the /proc in memory.
func TestFind(t *testing.T) {
	tests := []struct {
		args   []string
		out    string
		status int
	}{
		{[]string{"sleep"}, "30 10\n", 0},
		{[]string{"-s", "sleep"}, "30\n", 0},
		{[]string{"-S", ",", "sleep", "zzsl"}, "30,10,20\n", 0},
		{[]string{"-S", "", "sleep"}, "30\x0010\n", 0},
		{[]string{"-d", ":", "sleep"}, "30:10\n", 0},
		{[]string{"-o", "30", "sleep"}, "10\n", 0},
		{[]string{"/usr/bin/sleep"}, "30 10\n", 0},
		{[]string{"./zzsl"}, "20\n", 0},
		{[]string{"/w/zzsl"}, "20\n", 0},
		{[]string{"job.sh"}, "", 1},
		{[]string{"-x", "job.sh"}, "40\n", 0},
		{[]string{"kthreadd"}, "", 1},
		{[]string{"-w", "kthreadd"}, "50\n", 0},
		{[]string{"-q", "sleep"}, "", 0},
	}
	for _, test := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"pidof"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{Procs: fakeProcs(t)},
		}
		st := Pidof.Run(context.Background(), inv).Status
		if out.String() != test.out || st != test.status {
			t.Errorf("%v: got %q, %d; want %q, %d", test.args, out.String(), st, test.out, test.status)
		}
	}
}
