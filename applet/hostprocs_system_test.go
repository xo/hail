package applet

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// TestSystemProcs reads the part Procs of the host. The other tests of Procs
// use samples, which cannot show that a system gives its tables in another
// form than hail expects.
func TestSystemProcs(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "freebsd", "netbsd", "openbsd", "darwin", "windows":
	default:
		t.Skip("hail has no part Procs for this system")
	}
	procs := SystemHost().Procs
	read := func(pid int, name string) string {
		t.Helper()
		b, err := procs.ReadFile(pid, name)
		if err != nil {
			t.Fatalf("%s of %d: %v", name, pid, err)
		}
		return string(b)
	}
	// field returns the number after the word name at the start of a line.
	field := func(text, name string) float64 {
		t.Helper()
		for line := range strings.Lines(text) {
			f := strings.Fields(line)
			if len(f) > 1 && f[0] == name {
				n, err := strconv.ParseFloat(f[1], 64)
				if err != nil {
					t.Fatal(err)
				}
				return n
			}
		}
		t.Fatalf("no line %s in %q", name, text)
		return 0
	}

	mem := read(0, "meminfo")
	total, free := field(mem, "MemTotal:"), field(mem, "MemFree:")
	if total < 64<<10 || free <= 0 || free > total {
		t.Errorf("total %v KiB, free %v KiB", total, free)
	}
	up, err := strconv.ParseFloat(strings.Fields(read(0, "uptime"))[0], 64)
	if err != nil || up <= 0 {
		t.Errorf("uptime = %v, %v", up, err)
	}
	stat := read(0, "stat")
	boot := time.Unix(int64(field(stat, "btime")), 0)
	if boot.Before(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) || boot.After(time.Now()) {
		t.Errorf("the system started at %v", boot)
	}
	if d := time.Since(boot).Seconds() - up; math.Abs(d) > 5 && runtime.GOOS != "linux" {
		t.Errorf("the time of the start and the uptime differ by %v s", d)
	}
	if runtime.GOOS != "darwin" {
		field(stat, "cpu0")
	}

	// A child has a name, a parent, a folder and a time of its start.
	name, args := "sleep", []string{"30"}
	if runtime.GOOS == "windows" {
		name, args = "ping", []string{"-n", "30", "127.0.0.1"}
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	pid := cmd.Process.Pid
	// The child has the name and the arguments of its program some time after
	// the exec.
	var fields, argv []string
	var comm string
	for range 100 {
		s := read(pid, "stat")
		comm = strings.ToLower(s[strings.IndexByte(s, '(')+1 : strings.LastIndexByte(s, ')')])
		fields = strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		argv = strings.Split(read(pid, "cmdline"), "\x00")
		if strings.TrimSuffix(comm, ".exe") == name && len(argv) > 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.TrimSuffix(comm, ".exe") != name || len(fields) < 20 || fields[1] != strconv.Itoa(os.Getpid()) {
		t.Fatalf("name %q, fields %q, want %q and the parent %d", comm, fields, name, os.Getpid())
	}
	ticks, err := strconv.ParseFloat(fields[19], 64)
	if err != nil {
		t.Fatal(err)
	}
	if age := up - ticks/100; age < -5 || age > 30 {
		t.Errorf("the child is %v s old", age)
	}
	if len(argv) < 2 || argv[1] != args[0] {
		t.Errorf("cmdline = %q", argv)
	}
	if runtime.GOOS == "windows" {
		dir = vfs.HostMSYS().Shell(dir)
	}
	cwd, err := procs.ReadLink(pid, "cwd")
	if err != nil || !strings.EqualFold(cwd, dir) {
		t.Errorf("cwd = %q, %v, want %q", cwd, err, dir)
	}
}
