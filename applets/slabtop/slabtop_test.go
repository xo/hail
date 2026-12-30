package slabtop

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of slabtop and compares the answers with those of
// the reference.
func TestGolden(t *testing.T) { applettest.Golden(t, Slabtop) }

// fourKiB gives a page of memory the size of 4 KiB for the test t.
func fourKiB(t *testing.T) {
	old := pageSize
	pageSize = 4096
	t.Cleanup(func() { pageSize = old })
}

// procs is a part Procs with the file /proc/slabinfo.
type procs struct {
	applet.Procs
	text string
	err  error
}

// ReadFile returns the file.
func (p *procs) ReadFile(pid int, name string) ([]byte, error) {
	if pid != 0 || name != "slabinfo" {
		return nil, fs.ErrNotExist
	}
	return []byte(p.text), p.err
}

// The parts of a file.
const (
	head = "slabinfo - version: 2.1\n# name            <active_objs> <num_objs> <objsize> <objperslab> <pagesperslab> : tunables <limit> <batchcount> <sharedfactor> : slabdata <active_slabs> <num_slabs> <sharedavail>\n"
	file = head +
		"ext4_groupinfo_4k    660    660    184   22    1 : tunables    0    0    0 : slabdata     30     30      0\n" +
		"btrfs_inode       251480 322728   1136   28    8 : tunables    0    0    0 : slabdata  11526  11526      0\n" +
		"dentry            312345 500000    192   21    1 : tunables    0    0    0 : slabdata  23810  23811      0\n" +
		"kmalloc-8k           190    196   8192    4    8 : tunables    0    0    0 : slabdata     49     49      0\n" +
		"a_very_long_cache_name_that_goes_on_and_on 5 10 262144 1 64 : tunables    0    0    0 : slabdata     10     10      0\n" +
		"dma-kmalloc-96         0      0     96   42    1 : tunables    0    0    0 : slabdata      0      0      0\n"
)

// runText runs slabtop with the arguments args on the file text.
func runText(t *testing.T, p applet.Procs, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	return runIn(t, vfs.NewMem(), p, args...)
}

// runIn is runText on a system with the files of mem.
func runIn(t *testing.T, mem *vfs.Mem, p applet.Procs, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out, errs bytes.Buffer
	res := Slabtop.Run(ctx, &applet.Invocation{
		Args: append([]string{"slabtop"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C"}, applettest.NumericEnv(mem)...), Applet: "slabtop", Host: applet.Host{Procs: p},
	})
	if ctx.Err() != nil {
		t.Fatalf("%q did not end", args)
	}
	return out.String(), errs.String(), res.Status
}

// names returns the names of the caches in the output out, with a space
// between them.
func names(out string) string {
	var list []string
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Fields(line); i >= headLines {
			list = append(list, strings.TrimSuffix(f[7], "_very_long_cache_name_that_goes_on_and_on"))
		}
	}
	return strings.Join(list, " ")
}

// TestOnce checks the numbers against those that slabtop of procps-ng 4.0.8
// gave for the same file.
func TestOnce(t *testing.T) {
	fourKiB(t)
	const want = ` Active / Total Objects (% used)    : 564680 / 823594 (68.6%)
 Active / Total Slabs (% used)      : 35425 / 35426 (100.0%)
 Active / Total Caches (% used)     : 5 / 6 (83.3%)
 Active / Total Size (% used)       : 340468 / 456022 (74.7%)
 Minimum / Average / Maximum Object : 0.09K / 0.55K / 256.00K

    OBJS   ACTIVE  USE OBJ SIZE  SLABS OBJ/SLAB CACHE SIZE NAME                 
  500000   312345  62%    0.19K  23811       21      95244 dentry                 
  322728   251480  77%    1.11K  11526       28     368832 btrfs_inode            
     660      660 100%    0.18K     30       22        120 ext4_groupinfo_4k      
     196      190  96%    8.00K     49        4       1568 kmalloc-8k             
      10        5  50%  256.00K     10        1       2560 a_very_long_cache_name_that_goes_on_and_on
       0        0   0%    0.09K      0       42          0 dma-kmalloc-96         
`
	// The standard output of a test is not a terminal, so each run ends.
	for _, args := range [][]string{{"-o"}, {}, {"-d", "1"}, {"-o", "-s", "x"}, {"-o", "-s", ""}} {
		if out, errs, st := runText(t, &procs{text: file}, args...); out != want || errs != "" || st != 0 {
			t.Errorf("%q:\n%s\nstderr %q, status %d, want\n%s", args, out, errs, st, want)
		}
	}
	out, _, _ := runText(t, &procs{text: file}, "-o", "--human")
	for _, want := range []string{": 332Mi / 445Mi (74.7%)", "      360Mi btrfs_inode", "     1.5Mi kmalloc-8k", "         0B dma-"} {
		if !strings.Contains(out, want) {
			t.Errorf("--human lacks %q:\n%s", want, out)
		}
	}
	for key, want := range map[string]string{
		"a":    "dentry btrfs_inode ext4_groupinfo_4k kmalloc-8k a dma-kmalloc-96",
		"b":    "dma-kmalloc-96 btrfs_inode ext4_groupinfo_4k dentry kmalloc-8k a",
		"C":    "btrfs_inode dentry a kmalloc-8k ext4_groupinfo_4k dma-kmalloc-96",
		"l":    "dentry btrfs_inode kmalloc-8k ext4_groupinfo_4k a dma-kmalloc-96",
		"v":    "dentry btrfs_inode kmalloc-8k ext4_groupinfo_4k a dma-kmalloc-96",
		"name": "a btrfs_inode dentry dma-kmalloc-96 ext4_groupinfo_4k kmalloc-8k",
		"p":    "a btrfs_inode kmalloc-8k ext4_groupinfo_4k dentry dma-kmalloc-96",
		"s":    "a kmalloc-8k btrfs_inode dentry ext4_groupinfo_4k dma-kmalloc-96",
		"u":    "ext4_groupinfo_4k kmalloc-8k btrfs_inode dentry a dma-kmalloc-96",
	} {
		if out, _, _ := runText(t, &procs{text: file}, "-o", "-s", key); names(out) != want {
			t.Errorf("-s %s: %s, want %s", key, names(out), want)
		}
	}
	if out, _, _ := runText(t, &procs{text: head}, "-o"); !strings.Contains(out, "Objects (% used)    : 0 / 0 (0.0%)") || !strings.Contains(out, ": 0.00K / 0.00K / 0.00K") {
		t.Errorf("no caches:\n%s", out)
	}
	if out, _, _ := runText(t, &procs{text: head + "e\x1b[2J\u009b 1 5 100 6 2 : tunables 0 0 0 : slabdata 1 1 0\n"}, "-o"); names(out) != "e?[2J?" {
		t.Errorf("a name with an escape: %q", names(out))
	}
}

// TestErrors checks the messages for a file that hail cannot read.
func TestErrors(t *testing.T) {
	for _, test := range []struct {
		procs applet.Procs
		want  string
	}{
		{&procs{err: &fs.PathError{Op: "open", Path: "/proc/slabinfo", Err: syscall.EACCES}}, "Permission denied"},
		{&procs{text: "slabinfo - version: 3.0\n"}, applet.ErrorText(syscall.ERANGE)},
		{nil, "Only Linux has /proc/slabinfo"},
	} {
		out, errs, st := runText(t, test.procs, "-o")
		if want := "slabtop: Unable to create slabinfo structure: " + test.want + "\n"; out != "" || errs != want || st != 1 {
			t.Errorf("got %q, %q, %d, want %q", out, errs, st, want)
		}
	}
}

// TestUsage checks an operand, which slabtop does not take.
func TestUsage(t *testing.T) {
	if out, errs, st := runText(t, &procs{text: file}, "x"); out != "" || !strings.Contains(errs, "slabtop --help") || st != 1 {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
}

// screen returns the lines of the last screen in the output out.
func screen(out string) []string {
	out = out[strings.LastIndex(out, clearScreen)+len(clearScreen):]
	return strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n")
}

// TestSession drives slabtop on a terminal.
func TestSession(t *testing.T) {
	fourKiB(t)
	const wait = 5 * time.Second
	tty := applettest.NewConsole(applet.WinSize{Rows: 11, Cols: 90})
	var stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"slabtop", "-d", "1000"}, Stdin: tty, Stdout: tty, Stderr: &stderr, Applet: "slabtop",
		Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Procs: &procs{text: file}, Terms: tty.Terms},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan applet.Result, 1)
	go func() { done <- Slabtop.Run(ctx, inv) }()
	t.Cleanup(func() {
		cancel()
		tty.Hangup()
		select {
		case <-done:
		case <-time.After(wait):
			t.Error("slabtop did not end at the end of the test")
		}
	})
	idle := func() []string {
		t.Helper()
		if err := tty.WaitIdle(wait); err != nil {
			t.Fatal(err)
		}
		return screen(tty.Output())
	}
	check := func(what string, lines []string, count int, first string) {
		t.Helper()
		if len(lines) != count || !strings.HasPrefix(lines[headLines-1], reverse+"    OBJS") || !strings.HasSuffix(lines[headLines-1], plain) || !strings.Contains(lines[headLines]+" ", " "+first+" ") {
			t.Errorf("%s: %q, want %d lines and first %q", what, lines, count, first)
		}
	}
	check("the first screen", idle(), 10, "dentry")
	if m, raw := tty.Mode(); !raw || m != (applet.Mode{Signals: true, Newline: true, Flow: true}) {
		t.Errorf("mode = %+v, %v", m, raw)
	}
	for _, test := range []struct{ key, first string }{
		{"c", "btrfs_inode"}, {"N", "a_very_long_cache_name_that_goe"}, {"x", "dentry"}, {"cs", "a_very_long_cache_name_that_goe"},
	} {
		tty.Type(test.key)
		check("the key "+test.key, idle(), 10, test.first)
	}
	n := len(tty.Output())
	tty.Type("\x1b[B")
	idle()
	if out := tty.Output(); len(out) != n {
		t.Errorf("an arrow drew %q", out[n:])
	}
	tty.Resize(applet.WinSize{Rows: 30, Cols: 60})
	lines := idle()
	check("the resize", lines, 13, "a")
	for i, line := range lines {
		if n := len(strings.TrimSuffix(strings.TrimPrefix(line, reverse), plain)); n > 60 {
			t.Errorf("line %d has %d characters", i, n)
		}
	}
	tty.Stop()
	if err := tty.WaitStopped(wait); err != nil {
		t.Fatal(err)
	}
	if out := tty.Output(); !strings.HasSuffix(out, leaveScreen) {
		t.Errorf("slabtop did not leave the screen before the stop: %q", out[max(len(out)-40, 0):])
	}
	n = len(tty.Output())
	tty.Continue()
	idle()
	if out := tty.Output()[n:]; !strings.HasPrefix(out, enterScreen+clearScreen) {
		t.Errorf("slabtop did not draw its screen again after the stop: %q", out[:min(len(out), 40)])
	}
	tty.Type("Q")
	select {
	case res := <-done:
		done <- res
		if res.Status != 0 || stderr.Len() != 0 {
			t.Errorf("status %d, stderr %q", res.Status, stderr.String())
		}
	case <-time.After(wait):
		t.Fatal("slabtop did not end on Q")
	}
	if out := tty.Output(); !strings.HasSuffix(out, leaveScreen) {
		t.Errorf("slabtop did not leave the screen at its end: %q", out[max(len(out)-40, 0):])
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the mode of slabtop")
	}
}

// TestSystem reads the caches of the host. Only root of Linux can.
func TestSystem(t *testing.T) {
	out, errs, st := runText(t, applet.SystemHost().Procs, "-o")
	want := "Only Linux has /proc/slabinfo"
	if runtime.GOOS == "linux" {
		if st == 0 {
			if len(strings.Split(out, "\n")) < headLines+10 {
				t.Errorf("the caches of the host:\n%s", out)
			}
			return
		}
		want = "Permission denied"
		if strings.Contains(errs, "No such file") {
			t.Skip("this kernel has no /proc/slabinfo")
		}
	}
	if out != "" || st != 1 || errs != fmt.Sprintf("slabtop: Unable to create slabinfo structure: %s\n", want) {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
}

// TestNumeric checks the numbers in a locale with a comma as the decimal sign.
// slabtop of procps-ng 4.0.8 wrote the same values for this file in the locale
// de_DE.UTF-8.
func TestNumeric(t *testing.T) {
	fourKiB(t)
	mem := vfs.NewMem()
	applettest.CommaLocale(t, mem)
	p := &procs{text: head + "foo.bar 100 150 1600 20 8 : tunables 0 0 0 : slabdata 8 8 0\n"}
	for _, args := range [][]string{{"-o"}, {"-o", "--human"}} {
		out, errs, st := runIn(t, mem, p, args...)
		for _, want := range []string{"100 / 150 (66,7%)", "8 / 8 (100,0%)", ": 1,56K / 1,56K / 1,56K\n", "    1,56K      8", " foo.bar "} {
			if !strings.Contains(out, want) {
				t.Errorf("%q: got %q, want %q in it", args, out, want)
			}
		}
		if strings.Count(out, ".") != 1 || errs != "" || st != 0 {
			t.Errorf("%q = %d, %q, %q", args, st, out, errs)
		}
	}
}
