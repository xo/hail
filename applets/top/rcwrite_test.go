package top

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// runKeys runs top on a terminal of mem with the variables env and the
// arguments args, and types keys. -n 8 bounds the frames, so that top
// ends even when it ignores the keys.
func runKeys(t *testing.T, mem *vfs.Mem, env []string, keys string, args ...string) (string, string, int) {
	t.Helper()
	r, w := io.Pipe()
	defer r.Close()
	go func() {
		_, _ = w.Write([]byte(keys))
		_ = w.Close()
	}()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"top", "-n", "8"}, args...), Stdin: r, Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC"}, env...), Umask: 0o022,
		Host: applet.Host{
			Procs: &applet.FileProcs{FS: mem}, Clock: &keyClock{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)},
			Terms: applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 200}, &stdout),
			Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}},
		},
	}
	st := Top.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestWrite checks the key W, which writes the file of configuration as
// top of procps-ng 4.0.7 wrote it after the same keys and options. Each
// case changes testdata/toprc, which top of procps wrote without a file
// and with -d 0.5, in the places where procps changed it. W writes the
// file that top read, or else procps/toprc in XDG_CONFIG_HOME or
// ~/.config, and makes the folders of the latter.
func TestWrite(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "toprc"))
	if err != nil {
		t.Fatal(err)
	}
	defWindow := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	for _, tt := range []struct {
		name  string
		where string
		env   []string
		keys  string
		args  []string
		path  string
		edits []func(string) string
	}{
		{"no file", "", nil, "Wq", []string{"-d", "0.5"}, "home/u/.config/procps/toprc", nil},
		{"the default delay", "", nil, "Wq", nil, "home/u/.config/procps/toprc", []func(string) string{
			defWindow("Delay_time=0.500", "Delay_time=3.000"),
		}},
		{"the keys e, E and S", "", nil, "eESWq", []string{"-d", "0.5"}, "home/u/.config/procps/toprc", []func(string) string{
			defWindow("winflags=193844", "winflags=193908"),
			defWindow("Summ_mscale=1, Task_mscale=0", "Summ_mscale=2, Task_mscale=1"),
		}},
		{"the options", "", nil, "Wq", []string{"-c", "-i", "-S", "-o", "PID", "-E", "g", "-d", "2.5"}, "home/u/.config/procps/toprc", []func(string) string{
			defWindow("Delay_time=0.500", "Delay_time=2.500"),
			defWindow("winflags=193844, sortindx=18", "winflags=194004, sortindx=0"),
			defWindow("Summ_mscale=1", "Summ_mscale=2"),
		}},
		{"a sort from low to high", "", nil, "Wq", []string{"-o", "-PID", "-d", "0.5"}, "home/u/.config/procps/toprc", []func(string) string{
			defWindow("winflags=193844, sortindx=18", "winflags=193840, sortindx=0"),
		}},
		{"XDG_CONFIG_HOME", "", []string{"XDG_CONFIG_HOME=/home/u/new"}, "Wq", []string{"-d", "0.5"}, "home/u/new/procps/toprc", nil},
		{"the file in ~/.config", ".config", nil, "Wq", []string{"-d", "0.5"}, "home/u/.config/procps/toprc", nil},
		{"the old file ~/.toprc", ".toprc", nil, "Wq", []string{"-d", "0.5"}, "home/u/.toprc", nil},
		{"the commands of Y", "inspect", nil, "Wq", []string{"-d", "0.5"}, "home/u/.config/procps/toprc", []func(string) string{
			func(s string) string {
				return s + "\npipe\tOpen Files\tlsof -P -p %d 2>&1\nfile\tNUMA Info\t/proc/%d/numa_maps\n# a comment\n"
			},
		}},
	} {
		m := memProc(t)
		for _, d := range []string{"home", "home/u"} {
			if err := m.Mkdir(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		switch tt.where {
		case "inspect":
			writeRC(t, m, ".config", string(base)+"pipe\tOpen Files\tlsof -P -p %d 2>&1\nfile\tNUMA Info\t/proc/%d/numa_maps\n# a comment\n")
		case ".config", ".toprc":
			writeRC(t, m, tt.where, strings.Replace(string(base), "Delay_time=0.500", "Delay_time=1.000", 1))
		}
		env := append([]string{"HOME=/home/u"}, tt.env...)
		got, stderr, st := runKeys(t, m, env, tt.keys, tt.args...)
		if st != 0 || stderr != "" {
			t.Errorf("%s: status %d, stderr %q", tt.name, st, stderr)
		}
		msg := "\x1b[7m Wrote configuration to '/" + tt.path + "' \x1b[m"
		if !strings.Contains(got, msg) {
			t.Errorf("%s: no message %q in:\n%q", tt.name, msg, got)
		}
		buf, err := fs.ReadFile(m, tt.path)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		want := string(base)
		for _, e := range tt.edits {
			want = e(want)
		}
		if string(buf) != want {
			t.Errorf("%s: wrote:\n%s\nwant:\n%s", tt.name, buf, want)
		}
		if info, err := fs.Stat(m, tt.path); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode %v, %v, want 0644", tt.name, info.Mode(), err)
		}
	}
}

// TestWriteReadBack checks that top reads back what W wrote: the units of
// e and E, the sort of -o and the delay of -d.
func TestWriteReadBack(t *testing.T) {
	m := childProc(t)
	if err := m.Mkdir("home", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Mkdir("home/u", 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=/home/u"}
	if _, stderr, st := runKeys(t, m, env, "eESWq", "-o", "PID", "-c", "-d", "7"); st != 0 || stderr != "" {
		t.Fatalf("status %d, stderr %q", st, stderr)
	}
	r, err := readRC(&applet.Invocation{FS: m, Dir: "/", Env: applet.Environ(env)})
	if err != nil {
		t.Fatal(err)
	}
	if r.path != "/home/u/.config/procps/toprc" || r.delay != 7 || r.unit != 2 || r.taskUnit != 1 || r.sort != "PID" ||
		!r.descending || !r.cmdline || !r.cumulative || !r.idle {
		t.Errorf("read back %+v", r)
	}
	// A frame of -b shows what the file says.
	got, stderr, st := runTopEnv(m, &fakeClock{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}, env, 0, 0, "-b", "-n", "1")
	for _, want := range []string{"GiB Mem", "   10.0m", "0:01.75 sh -c l+"} {
		if !strings.Contains(got, want) || stderr != "" || st != 0 {
			t.Errorf("frame lacks %q: status %d, stderr %q\n%s", want, st, stderr, got)
		}
	}
}

// TestWriteFail checks the message of W when top cannot write the file:
// here the home folder does not exist, so top cannot make the folders.
func TestWriteFail(t *testing.T) {
	m := memProc(t)
	got, stderr, st := runKeys(t, m, []string{"HOME=/none"}, "Wq", "-d", "0.5")
	msg := "\x1b[7m Failed '/none/.config/procps/toprc' open: No such file or directory \x1b[m"
	if st != 0 || stderr != "" || !strings.Contains(got, msg) {
		t.Errorf("status %d, stderr %q, no message %q in:\n%q", st, stderr, msg, got)
	}
	if _, err := fs.Stat(m, "none"); err == nil {
		t.Errorf("top made the folder /none")
	}
}
