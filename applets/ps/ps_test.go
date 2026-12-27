package ps

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of ps and compares the answers with procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ps)
}

// fakeClock is a clock that stands still.
type fakeClock struct {
	now time.Time
}

func (c fakeClock) Now() time.Time {
	return c.now
}

func (c fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	return nil
}

// memProc returns a file system in memory with the files of testdata/proc
// in /proc, a user root in /etc/passwd, and the clock of the moment that
// testdata/proc was taken at.
func memProc(t *testing.T) (*vfs.Mem, applet.Clock) {
	t.Helper()
	return memProcDir(t, "testdata")
}

// memProcDir returns a file system in memory with the files of dir/proc in
// /proc, as memProc does, and the clock of dir/now.
func memProcDir(t *testing.T, dir string) (*vfs.Mem, applet.Clock) {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"etc", "dev", "dev/pts"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, mem, "etc/passwd", "root:x:0:0:root:/root:/bin/sh\nken:x:1000:1000::/home/ken:/bin/sh\n")
	writeFile(t, mem, "etc/group", "root:x:0:\n")
	writeFile(t, mem, "dev/pts/0", "")
	err := filepath.WalkDir(filepath.Join(dir, "proc"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := filepath.ToSlash(strings.TrimPrefix(p, dir+string(filepath.Separator)))
		if d.IsDir() {
			return mem.Mkdir(name, 0o755)
		}
		buf, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		writeFile(t, mem, name, string(buf))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	buf, err := os.ReadFile(filepath.Join(dir, "now"))
	if err != nil {
		t.Fatal(err)
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(buf)), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return mem, fakeClock{time.Unix(sec, 0)}
}

// writeFile writes the file name of mem.
func writeFile(t *testing.T, mem *vfs.Mem, name, data string) {
	t.Helper()
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// runPs runs ps on the file system mem, with the variables env. With cols
// above 0, the standard output is a terminal of cols columns and 30 rows.
func runPs(mem *vfs.Mem, clock applet.Clock, env []string, cols int, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	var terms applet.Terminals
	if cols > 0 {
		terms = applettest.NewTerms(applet.WinSize{Cols: uint16(cols), Rows: 30}, &stdout)
	}
	inv := &applet.Invocation{
		Args: append([]string{"ps"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC"}, env...),
		Host: applet.Host{
			Procs: &applet.FileProcs{FS: mem}, Clock: clock, Terms: terms,
			Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}},
		},
	}
	st := Ps.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestListings compares the listings of a /proc in memory with what ps of
// procps-ng 4.0.7 printed for the same processes. Line N of
// testdata/cases.txt holds the arguments, and testdata/caseNN.out the
// answer.
func TestListings(t *testing.T) {
	listings(t, "testdata")
}

// TestThreads compares the listings of threads with what ps of procps-ng
// 4.0.7 printed for the same processes. testdata/threads holds a sleep, PID
// 3, and a python3 with three threads, PID 4, which a script took in a new
// namespace of process IDs. Each case selects the two with -p 3,4.
func TestThreads(t *testing.T) {
	listings(t, filepath.Join("testdata", "threads"), "-p", "3,4")
}

// listings runs the cases of dir/cases.txt on the /proc of dir, each with
// the arguments extra after its own, and compares the answers with the
// files dir/caseNN.out.
func listings(t *testing.T, dir string, extra ...string) {
	t.Helper()
	mem, clock := memProcDir(t, dir)
	buf, err := os.ReadFile(filepath.Join(dir, "cases.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(strings.TrimSpace(string(buf)), "\n") {
		args := append(strings.Fields(line), extra...)
		want, err := os.ReadFile(filepath.Join(dir, "case"+leftPad(i+1)+".out"))
		if err != nil {
			t.Fatal(err)
		}
		got, stderr, st := runPs(mem, clock, nil, 0, args...)
		status := 0
		if strings.Count(string(want), "\n") < 2 {
			// A listing of a header alone selects no process.
			status = 1
		}
		if st != status || stderr != "" {
			t.Errorf("ps %s: status %d, stderr %q", line, st, stderr)
		}
		if got != string(want) {
			t.Errorf("ps %s:\ngot:\n%s\nwant:\n%s", line, got, want)
		}
	}
}

// leftPad returns n with two digits.
func leftPad(n int) string {
	s := strconv.Itoa(n)
	if len(s) < 2 {
		s = "0" + s
	}
	return s
}

// TestWidth checks the width of the output: the last column of a command
// ends at the width of the terminal or of COLUMNS, and a width below 9 is
// bogus.
func TestWidth(t *testing.T) {
	mem, clock := memProc(t)
	for _, tt := range []struct {
		env    []string
		cols   int
		args   []string
		want   string
		stderr string
	}{
		{nil, 12, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 slee\n", ""},
		{[]string{"COLUMNS=13"}, 12, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 sleep\n", ""},
		{nil, 9, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 sleep 100\n", ""},
		{nil, 0, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 sleep 100\n", ""},
		{nil, 12, []string{"-p", "2", "-o", "pid,args", "ww"}, "    PID COMMAND\n      2 sleep 100\n", ""},
		{nil, 12, []string{"-p", "2", "-o", "args,pid"}, "COMMAND                         PID\nsleep 100                         2\n", ""},
		{[]string{"COLUMNS=5"}, 0, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 sleep 1\n", "your 5x24 screen size is bogus. expect trouble\n"},
		{[]string{"COLUMNS=5"}, 40, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 sleep 1\n", "your 5x30 screen size is bogus. expect trouble\n"},
		{[]string{"COLUMNS=5", "LINES=7"}, 40, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 sleep 1\n", "your 5x7 screen size is bogus. expect trouble\n"},
		{nil, 6, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 slee\n", "your 6x30 screen size is bogus. expect trouble\n"},
		{[]string{"COLUMNS=x"}, 12, []string{"-p", "2", "-o", "pid,args"}, "    PID COMMAND\n      2 slee\n", ""},
	} {
		got, stderr, st := runPs(mem, clock, tt.env, tt.cols, tt.args...)
		if got != tt.want || stderr != tt.stderr || st != 0 {
			t.Errorf("ps %v with %v and %d columns: got %q, %q, %d, want %q, %q", tt.args, tt.env, tt.cols, got, stderr, st, tt.want, tt.stderr)
		}
	}
}

// TestUsage checks the status and the first line of the errors that print
// the usage of ps, which the golden cases leave out.
func TestUsage(t *testing.T) {
	mem, clock := memProc(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-o", "bogus"}, `error: unknown user-defined format specifier "bogus"`},
		{[]string{"--sort", "bogus"}, "error: unknown sort specifier"},
		{[]string{"--sort="}, "error: long sort specification must follow --sort"},
		{[]string{"-p", "x"}, "error: process ID list syntax error"},
		{[]string{"-p", "0"}, "error: process ID out of range"},
		{[]string{"-p", "1,,2"}, "error: improper list"},
		{[]string{"-p"}, "error: list of process IDs must follow -p"},
		{[]string{"-q"}, "error: List of process IDs must follow -q."},
		{[]string{"--sid"}, "error: some sid thing(s) must follow --sid"},
		{[]string{"-g"}, "error: list of session leaders OR effective group names must follow -g"},
		{[]string{"-g", "nosuch"}, "error: list of session leaders OR effective group IDs was invalid"},
		{[]string{"-u", "nosuch"}, "error: user name does not exist"},
		{[]string{"-u", "4294967295"}, "error: user ID out of range"},
		{[]string{"-G", "nosuch"}, "error: group name does not exist"},
		{[]string{"-t", "nosuch"}, "error: TTY could not be found"},
		{[]string{"-Q"}, "error: unsupported SysV option"},
		{[]string{"z"}, "error: unsupported option (BSD syntax)"},
		{[]string{"--bogus"}, "error: unknown gnu long option"},
		{[]string{"--cols", "x"}, "error: number of columns must follow --cols, --width, or --columns"},
		{[]string{"-o", "pid:x"}, "error: column widths must be unsigned decimal numbers"},
		{[]string{"-o", ",,"}, "error: improper format list"},
		{[]string{"--no-headers", "--headers"}, "error: only one heading option may be specified"},
		{[]string{"-y"}, "error: modifier -y without format -l makes no sense"},
		{[]string{"-l", "-o", "pid"}, "error: conflicting format options"},
		{[]string{"u", "j"}, "error: conflicting format options"},
		{[]string{"-o", "pid", "-O", "tty"}, "error: option -O can not follow other format options"},
		{[]string{"o", "pid", "O", "tty"}, "error: option O is neither first format nor sort order"},
		{[]string{"O", "--bogus"}, "error: bad sorting code"},
		{[]string{"O", "+pid"}, "error: bad sorting code"},
		{[]string{"O", ","}, "error: bad sorting code"},
		{[]string{"O", "pp"}, "error: bad sorting code"},
		{[]string{"O", "pq"}, "error: bad sorting code"},
		{[]string{"O", "-"}, "error: bad sorting code"},
		{[]string{"O", ""}, "error: format or sort specification must follow O"},
		{[]string{"-DF", "%F"}, "error: garbage option"},
		{[]string{"-Df", "%F", "-p", "1"}, "error: garbage option"},
		{[]string{"%F"}, "error: garbage option"},
		{[]string{"-p", "1", "_"}, "error: garbage option"},
		{[]string{"-%"}, "error: garbage option"},
		{[]string{""}, "error: garbage option"},
		{[]string{"-D%F"}, "error: unsupported SysV option"},
		{[]string{"-p", "1", "-Dx"}, "error: must set personality to get -x option"},
		{[]string{"-j", "-o", "pid"}, "error: can not use output modifiers with user-defined output"},
		{[]string{"-y", "-o", "pid"}, "error: can not use output modifiers with user-defined output"},
		{[]string{"-P", "-O", "pid"}, "error: can not use output modifiers with user-defined output"},
		{[]string{"-fj", "-o", "pid"}, "error: conflicting format options"},
		{[]string{"-fZ", "-o", "pid"}, "error: conflicting format options"},
		{[]string{"-fj", "-o", "bogus"}, `error: unknown user-defined format specifier "bogus"`},
		{[]string{"u", "-o", "bogus"}, `error: unknown user-defined format specifier "bogus"`},
		{[]string{"-D", "%F", "-f", "-o", "pid"}, "error: conflicting format options"},
		{[]string{"-D", "%F", "-c", "-o", "pid"}, "error: can not use output modifiers with user-defined output"},
		{[]string{"-O"}, "error: format or sort specification must follow -O"},
		{[]string{"-L", "-T"}, "error: thread flags conflict; can't use both -L and -T"},
		{[]string{"H", "m"}, "error: thread flags conflict; can't use H with m or -m"},
		{[]string{"Hm", "-o", "pid"}, "error: thread flags conflict; can't use H with m or -m"},
		{[]string{"-L", "--forest"}, "error: thread display conflicts with forest display"},
		{[]string{"-LT", "--forest"}, "error: thread display conflicts with forest display"},
		{[]string{"-LH"}, "error: thread display conflicts with forest display"},
		{[]string{"H", "f"}, "error: thread display conflicts with forest display"},
		{[]string{"-m", "f"}, "error: thread display conflicts with forest display"},
		{[]string{"-L", "-m", "-o", "pid"}, "error: -L/-T with H/m/-m and -o/-O/o/O is nonsense"},
		{[]string{"-T", "H", "-O", "pid"}, "error: -L/-T with H/m/-m and -o/-O/o/O is nonsense"},
	} {
		got, stderr, st := runPs(mem, clock, nil, 0, tt.args...)
		first, _, _ := strings.Cut(stderr, "\n")
		if got != "" || first != tt.want || st != 1 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", tt.args, got, first, st, tt.want)
		}
	}
}

// TestSelect checks the selections that need a terminal or another user:
// -t, the default of the BSD style, and -q after another selection.
func TestSelect(t *testing.T) {
	mem, clock := memProc(t)
	for _, tt := range []struct {
		args   []string
		want   string
		stderr string
		status int
	}{
		{[]string{"-t", "pts/0"}, "    PID TTY          TIME CMD\n", "", 1},
		{[]string{"-t", "-", "-o", "pid="}, "      1\n      2\n      3\n      4\n      5\n      6\n      7\n", "", 0},
		{[]string{"x", "-o", "pid=", "--sort=-pid"}, "      7\n      6\n      5\n      4\n      3\n      2\n      1\n", "", 0},
		{[]string{"u"}, "USER         PID %CPU %MEM    VSZ   RSS TTY      STAT START   TIME COMMAND\n", "", 1},
		{[]string{"-q", "2", "ax", "-o", "pid="}, "      2\n", "", 0},
		{[]string{"-p", "1", "-q", "2"}, "", "q/-q/--quick-pid cannot be combined with other selection options.\n", 1},
		{[]string{"-p", "4194303"}, "    PID TTY          TIME CMD\n", "", 1},
		{[]string{"-U", "1000"}, "    PID TTY          TIME CMD\n", "", 1},
	} {
		got, stderr, st := runPs(mem, clock, nil, 0, tt.args...)
		if got != tt.want || stderr != tt.stderr || st != tt.status {
			t.Errorf("ps %v: got %q, %q, %d, want %q, %q, %d", tt.args, got, stderr, st, tt.want, tt.stderr, tt.status)
		}
	}
}

// TestDashBSD checks the second reading of procps: a command line that
// fails, and that has no option of BSD without a dash, is read once more
// as options of BSD. Then m names the old format of the memory, and
// --forest draws the tree. If the second reading fails too, the first
// error stands.
func TestDashBSD(t *testing.T) {
	mem, clock := memProcDir(t, filepath.Join("testdata", "threads"))
	const header = "    PID TTY      MAJFLT MINFLT   TRS   DRS  SIZE  SWAP   RSS  SHRD   LIB   DT COMMAND\n"
	// H lists each thread as a process: the three of PID 4. The tree
	// lists its roots, 3 and 4, in the reverse of their order.
	for _, tt := range []struct {
		args []string
		pids []string
	}{
		{[]string{"-m", "--forest", "-p", "3,4"}, []string{"4", "3"}},
		{[]string{"--forest", "-m", "-p", "3,4"}, []string{"4", "3"}},
		{[]string{"-m", "-H", "-p", "3,4"}, []string{"3", "4", "4", "4"}},
		{[]string{"-mH", "-p", "3,4"}, []string{"3", "4", "4", "4"}},
	} {
		args := tt.args
		got, stderr, st := runPs(mem, clock, nil, 0, args...)
		lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
		var pids []string
		for _, l := range lines[1:] {
			pids = append(pids, strings.Fields(l)[0])
		}
		if st != 0 || stderr != "" || !strings.HasPrefix(got, header) || strings.Join(pids, ",") != strings.Join(tt.pids, ",") {
			t.Errorf("ps %v: got %q, %q, %d", args, got, stderr, st)
		}
		for _, l := range lines[1:] {
			if f := strings.Fields(l); len(f) < 12 || f[7] != "-" || f[9] != "-" || f[10] != "-" || f[11] != "-" {
				t.Errorf("ps %v: row %q, want - for SWAP, SHRD, LIB and DT", args, l)
			}
		}
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-m", "--forest", "x"}, "error: thread display conflicts with forest display"},
		{[]string{"-m", "-o", "pid", "--forest"}, "error: thread display conflicts with forest display"},
		{[]string{"-T", "-L"}, "error: thread flags conflict; can't use both -L and -T"},
		{[]string{"T", "L"}, "error: the option is exclusive: L"},
	} {
		got, stderr, st := runPs(mem, clock, nil, 0, tt.args...)
		first, _, _ := strings.Cut(stderr, "\n")
		if got != "" || first != tt.want || st != 1 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", tt.args, got, first, st, tt.want)
		}
	}
}

// orderedProcs gives the threads of each process in the order of order,
// as the kernel gives a folder task in the order in which the threads
// started.
type orderedProcs struct {
	*applet.FileProcs
	order map[int][]string
}

func (p orderedProcs) ReadDirOrder(pid int, name string) ([]string, error) {
	if name == "task" {
		if o, ok := p.order[pid]; ok {
			return o, nil
		}
	}
	return p.FileProcs.ReadDirOrder(pid, name)
}

// TestThreadOrder checks that ps lists the threads of a process in the
// order of its folder task, and not in increasing order, as procps does.
func TestThreadOrder(t *testing.T) {
	mem, clock := memProcDir(t, filepath.Join("testdata", "threads"))
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-L", "-o", "pid,lwp", "-p", "4"}, "    PID     LWP\n      4       4\n      4       7\n      4       6\n"},
		{[]string{"-m", "-o", "pid,tid", "-p", "4"}, "    PID     TID\n      4       -\n      -       4\n      -       7\n      -       6\n"},
		{[]string{"H", "-o", "tid", "-p", "4"}, "    TID\n      4\n      7\n      6\n"},
	} {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"ps"}, tt.args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
			Host: applet.Host{
				Procs: orderedProcs{&applet.FileProcs{FS: mem}, map[int][]string{4: {"4", "7", "6"}}}, Clock: clock,
				Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}},
			},
		}
		st := Ps.Run(context.Background(), inv).Status
		if stdout.String() != tt.want || stderr.Len() != 0 || st != 0 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", tt.args, stdout.String(), stderr.String(), st, tt.want)
		}
	}
}

// namedProcs is a part Procs that names the user of the process 1, as that
// of Windows names a user without a number.
type namedProcs struct{ *applet.FileProcs }

func (namedProcs) UserName(pid int) (string, bool) { return "TrustedInstaller", pid == 1 }

// TestUserName checks the user of a process without the number of a user.
func TestUserName(t *testing.T) {
	mem, clock := memProc(t)
	writeFile(t, mem, "proc/1/status", "Uid:\t-1\t-1\t-1\t-1\n")
	for _, tt := range []struct {
		procs applet.Procs
		want  string
	}{
		{namedProcs{&applet.FileProcs{FS: mem}}, "TrustedInstaller\n"},
		{&applet.FileProcs{FS: mem}, "?\n"},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: []string{"ps", "-o", "user:20=", "-p", "1"}, Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
			Host: applet.Host{Procs: tt.procs, Clock: clock, Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}}},
		}
		if st := Ps.Run(context.Background(), inv).Status; out.String() != tt.want || st != 0 {
			t.Errorf("got %q, %d, want %q", out.String(), st, tt.want)
		}
	}
}
