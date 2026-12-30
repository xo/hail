package getconf

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of getconf and compares the answers with getconf
// of the GNU C library.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Getconf)
}

// limits is a part Limits with fixed answers.
type limits map[applet.Resource]uint64

func (l limits) Limit(r applet.Resource) (uint64, error) {
	if n, ok := l[r]; ok {
		return n, nil
	}
	return 0, errUnknown
}

// canned returns a getter for Linux on amd64 with the files files.
func canned(t *testing.T, files []applettest.File) *getter {
	t.Helper()
	mem := vfs.NewMem()
	if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return &getter{ctx: context.Background(), goos: "linux", goarch: "amd64", inv: &applet.Invocation{
		Args: []string{"getconf"}, FS: mem, Dir: "/",
		Host: applet.Host{
			Limits: limits{applet.OpenFiles: 1024, applet.Processes: applet.NoLimit, applet.StackSize: 8 << 20},
			Procs:  &applet.FileProcs{FS: mem},
			System: &applet.FixedSystem{Usable: 2, Installed: 8},
		},
	}}
}

// TestValues asks for variables on a system of fixed files and limits.
func TestValues(t *testing.T) {
	const cpu = "sys/devices/system/cpu/"
	library := strings.Repeat("x", 256<<10-20) + "\x00GNU C Library (Debian GLIBC 2.36-9) stable release version 2.36.\nCopyright"
	var files []applettest.File
	for _, d := range []string{"sys", "sys/devices", "sys/devices/system", "sys/devices/system/cpu", cpu + "cpu0", cpu + "cpu0/cache",
		cpu + "cpu0/cache/index0", cpu + "cpu0/cache/index1", "proc", "lib", "lib/x86_64-linux-gnu"} {
		files = append(files, applettest.File{Path: d, Dir: true})
	}
	for name, data := range map[string]string{
		cpu + "online":                                  "0-3,6\n",
		cpu + "cpu0/cache/index0/level":                 "1\n",
		cpu + "cpu0/cache/index0/type":                  "Data\n",
		cpu + "cpu0/cache/index0/size":                  "48K\n",
		cpu + "cpu0/cache/index0/ways_of_associativity": "12\n",
		cpu + "cpu0/cache/index0/coherency_line_size":   "64\n",
		cpu + "cpu0/cache/index1/level":                 "3\n",
		cpu + "cpu0/cache/index1/type":                  "Unified\n",
		cpu + "cpu0/cache/index1/size":                  "16384K\n",
		"proc/meminfo":                                  "MemTotal:       16384000 kB\nMemFree: 4096 kB\n",
		"lib/x86_64-linux-gnu/libc.so.6":                library,
	} {
		files = append(files, applettest.File{Path: name, Data: data})
	}
	g := canned(t, files)
	pages := func(kib uint64) string { return number(kib * 1024 / uint64(os.Getpagesize())) }
	for name, want := range map[string]string{
		"_NPROCESSORS_ONLN":      "5",
		"NPROCESSORS_CONF":       "8",
		"OPEN_MAX":               "1024",
		"CHILD_MAX":              "",
		"SIGQUEUE_MAX":           "",
		"ARG_MAX":                "2097152",
		"LEVEL1_DCACHE_SIZE":     "49152",
		"LEVEL1_DCACHE_ASSOC":    "12",
		"LEVEL1_DCACHE_LINESIZE": "64",
		"LEVEL1_ICACHE_SIZE":     "",
		"LEVEL3_CACHE_SIZE":      "16777216",
		"_PHYS_PAGES":            pages(16384000),
		"_AVPHYS_PAGES":          pages(4096),
		"GNU_LIBC_VERSION":       "glibc 2.36",
		"GNU_LIBPTHREAD_VERSION": "NPTL 2.36",
		"PATH":                   "/bin:/usr/bin",
		"CHAR_MIN":               "-128",
		"_POSIX_VERSION":         "200809",
	} {
		t.Run(name, func(t *testing.T) {
			for _, v := range table("linux") {
				if v.name == name {
					got, err := g.value(v)
					if err != nil {
						got = ""
					}
					if got != want {
						t.Errorf("got %q (%v), want %q", got, err, want)
					}
					return
				}
			}
			t.Error("the table has no such variable")
		})
	}
}

// TestNoLibrary asks for the release of the GNU C library on a system that
// has none, and in one whose library has no release in it.
func TestNoLibrary(t *testing.T) {
	for name, files := range map[string][]applettest.File{
		"no file":    nil,
		"no text":    {{Path: "lib64", Dir: true}, {Path: "lib64/libc.so.6", Data: "\x7fELF GNU C Library"}},
		"no release": {{Path: "lib64", Dir: true}, {Path: "lib64/libc.so.6", Data: "GNU C Library version x\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := canned(t, files)
			var out, msg bytes.Buffer
			g.inv.Stdout, g.inv.Stderr = &out, &msg
			res := g.one([]string{"GNU_LIBC_VERSION"})
			if res.Status != statusUsage || out.Len() > 0 || !strings.Contains(msg.String(), "no GNU C library") {
				t.Errorf("got status %d, %q and %q", res.Status, out.String(), msg.String())
			}
		})
	}
}

// TestUnknown makes sure that a variable whose value is not known on a system
// is an error there, and stays out of getconf -a.
func TestUnknown(t *testing.T) {
	g := canned(t, nil)
	g.goos = "plan9"
	var out, msg bytes.Buffer
	g.inv.Stdout, g.inv.Stderr = &out, &msg
	if res := g.one([]string{"SEM_VALUE_MAX"}); res.Status != statusUsage || out.Len() > 0 || msg.Len() == 0 {
		t.Errorf("got status %d, %q and %q", res.Status, out.String(), msg.String())
	}
	if g.all("/"); strings.Contains(out.String(), "\nSEM_VALUE_MAX") || !strings.Contains(out.String(), "INT_MAX") {
		t.Errorf("got %q", out.String())
	}
}

// TestArgMax gives the limits of the stack that change ARG_MAX, as getconf of
// glibc answered on 2026-12-28.
func TestArgMax(t *testing.T) {
	g := canned(t, nil)
	for stack, want := range map[uint64]string{applet.NoLimit: "6291456", 8 << 20: "2097152", 1 << 20: "262144", 100 << 10: "131072"} {
		g.inv.Host.Limits = limits{applet.StackSize: stack}
		if got, err := g.argMax(); got != want || err != nil {
			t.Errorf("with a stack of %d: got %q and %v, want %q", stack, got, err, want)
		}
	}
}

// changes holds the variables whose values can differ between two runs, or
// between hail and the program of the system for a reason that the
// documentation gives.
var changes = map[string]string{
	"_AVPHYS_PAGES":       "the free memory changes",
	"OPEN_MAX":            "the runtime of Go raises the limit (D35)",
	"FILESIZEBITS":        "glibc answers 32 or 255 for some file systems",
	"LEVEL1_ICACHE_ASSOC": "glibc does not know it on some processors",
}

// cygwin holds the variables whose value in the getconf of Git for Windows is
// that of its layer for Unix programs, and not that of Windows, and why.
var cygwin = map[string]string{
	"ARG_MAX":     "it has no limit, and a program of Windows takes 32767 characters",
	"CHILD_MAX":   "its own table of processes",
	"PAGESIZE":    "the 64 KiB in which Windows gives out addresses",
	"PAGE_SIZE":   "as PAGESIZE",
	"ULONG_MAX":   "it prints the number with a sign",
	"_PHYS_PAGES": "it counts pages of 64 KiB",
}

// TestSystem compares every variable that hail knows with the getconf of the
// host. A getconf that does not know a variable does not count.
func TestSystem(t *testing.T) {
	program, err := exec.LookPath("getconf")
	if err != nil {
		t.Skip("the host has no getconf")
	}
	if b, _ := exec.Command(program, "--version").CombinedOutput(); runtime.GOOS == "linux" && !strings.Contains(string(b), "(GNU libc) 2.44") {
		t.Skip("the getconf of the host is not that of glibc 2.44")
	}
	inv := &applet.Invocation{Args: []string{"getconf"}, FS: vfs.OS(), Dir: "/", Host: applet.SystemHost()}
	g := &getter{ctx: context.Background(), inv: inv, goos: runtime.GOOS, goarch: runtime.GOARCH, path: "/"}
	same := 0
	for _, v := range table(g.goos) {
		if changes[v.name] != "" || runtime.GOOS == "windows" && cygwin[v.name] != "" ||
			runtime.GOOS == "freebsd" && v.name == "_POSIX_PIPE_BUF" {
			// FreeBSD calls the last one undefined, and POSIX sets it to 512.
			continue
		}
		value, err := g.value(v)
		if err == errUndefined {
			value = "undefined"
		} else if err != nil {
			if err != errUnknown {
				t.Errorf("%s: %v", v.name, err)
			}
			continue
		}
		args := []string{v.name}
		if v.path {
			args = append(args, "/")
		}
		out, err := exec.Command(program, args...).Output()
		if err != nil {
			continue
		}
		if want := strings.TrimSuffix(string(out), "\n"); value != want {
			t.Errorf("%s is %q, and the getconf of the host says %q", v.name, value, want)
			continue
		}
		same++
	}
	if t.Logf("%d variables are the same", same); same < 20 {
		t.Errorf("only %d variables are the same", same)
	}
}
