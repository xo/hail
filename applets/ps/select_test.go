package ps

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSelection checks how the selections of ps go together, against what
// ps of procps-ng 4.0.7 does on a host. testdata/proc holds the processes
// 1 to 7 of user root, without a terminal: 1 is the parent of 2 to 6, and
// 4 is the parent of 7. Each started at the same time. The process of the
// test has no terminal, so T and t select every process.
func TestSelection(t *testing.T) {
	mem, clock := memProc(t)
	const all = "1 2 3 4 5 6 7"
	for _, tt := range []struct {
		args []string
		want string
	}{
		// A list of -p, p or --pid alone takes the place of -e, -A, a, x,
		// -a and -d. ps reads its processes in its order, with repeats.
		{[]string{"-e", "-p", "3"}, "3"},
		{[]string{"-A", "--pid=2"}, "2"},
		{[]string{"x", "p", "3"}, "3"},
		{[]string{"-e", "p3"}, "3"},
		{[]string{"-d", "-p", "2"}, "2"},
		{[]string{"-a", "-p", "2"}, "2"},
		{[]string{"-e", "-p", "3,1,3"}, "3 1 3"},
		{[]string{"-p", "0x3,03"}, "3 3"},
		// Another list, -N, a tree or a sort make it one list among the
		// others.
		{[]string{"-e", "-p", "2", "-p", "3"}, all},
		{[]string{"-p", "3", "-p", "2"}, "2 3"},
		{[]string{"-e", "-p", "2", "-u", "0"}, all},
		{[]string{"-e", "-p", "2", "-N"}, ""},
		{[]string{"-a", "-p", "2", "-N"}, "1 3 4 5 6 7"},
		{[]string{"-e", "-p", "2", "--sort=pid"}, all},
		{[]string{"-e", "-p", "2", "T"}, all},
		{[]string{"-e", "-p", "2", "--forest"}, "1 2 3 4 7 5 6"},
		// A bare process ID is not a list of p, and every argument after
		// it is one more.
		{[]string{"3", "2"}, "2 3"},
		{[]string{"-e", "3"}, all},
		{[]string{"x3"}, all},
		{[]string{"0x3"}, "3"},
		// -N selects the process group N. Only process 5 leads one. A
		// plus is the sign of a bare process ID.
		{[]string{"-5"}, "5"},
		{[]string{"-3"}, ""},
		{[]string{"-3", "-5"}, "5"},
		{[]string{"-5", "3"}, "3 5"},
		{[]string{"3", "-5"}, "3 5"},
		{[]string{"-3", "-+5"}, "5"},
		{[]string{"+3"}, "3"},
		{[]string{"+0x3", "-3"}, "3"},
		{[]string{"-e", "-3"}, all},
		{[]string{"-p", "3", "-5"}, "3 5"},
		// -q reads its processes in its order. It takes the place of the
		// simple selections before and after it.
		{[]string{"-q", "3,1,3"}, "3 1 3"},
		{[]string{"x", "-q", "2"}, "2"},
		{[]string{"-q", "2", "-e"}, "2"},
		{[]string{"-d", "-q", "2", "-a"}, "2"},
		// The tree lists its roots in the reverse of their order.
		{[]string{"-p", "2,3", "--forest"}, "3 2"},
		{[]string{"-p", "3,2", "-H"}, "3 2"},
		{[]string{"-p", "2,3,7", "--forest", "--sort=-pid"}, "7 2 3"},
		// T and t select the processes on the terminal of ps.
		{[]string{"T"}, all},
		{[]string{"T", "-N"}, ""},
		{[]string{"x", "g"}, all},
		// A number after -g is a session, and 0 or a name is a group.
		{[]string{"-g", "5"}, "5"},
		{[]string{"-g", "0"}, all},
		{[]string{"-g", "root"}, all},
		// r alone keeps the default selection, which in the BSD style
		// takes the processes on a terminal.
		{[]string{"r"}, ""},
	} {
		args := append([]string{"-o", "pid="}, tt.args...)
		got, stderr, st := runPs(mem, clock, nil, 0, args...)
		got = strings.Join(strings.Fields(got), " ")
		want := 0
		if tt.want == "" {
			want = 1
		}
		if got != tt.want || stderr != "" || st != want {
			t.Errorf("ps %v: got %q, %q, %d, want %q", args, got, stderr, st, tt.want)
		}
	}
}

// TestSelectionErrors checks the errors of selections that do not go
// together, and their order. The errors of -q stand alone, and come after
// the parse, so that they do not lead to a second reading of the command
// line in the BSD style.
func TestSelectionErrors(t *testing.T) {
	mem, clock := memProc(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-q", "1", "-q", "2"}, "q/-q/--quick-pid can only be used once."},
		{[]string{"-q", "1", "-u", "0"}, "q/-q/--quick-pid cannot be combined with other selection options."},
		{[]string{"-u", "0", "-q", "1"}, "q/-q/--quick-pid cannot be combined with other selection options."},
		{[]string{"-q", "1", "T"}, "q/-q/--quick-pid cannot be combined with other selection options."},
		{[]string{"-q", "1", "-N", "--forest", "--sort=pid"}, "q/-q/--quick-pid cannot be used together with forest type listings."},
		{[]string{"-q", "1", "-H"}, "q/-q/--quick-pid cannot be used together with forest type listings."},
		{[]string{"-q", "1", "f"}, "q/-q/--quick-pid cannot be used together with forest type listings."},
		{[]string{"-q", "1", "--sort=pid", "-N"}, "q/-q,--quick-pid cannot be used together with sort options."},
		{[]string{"-q", "1", "k", "pid"}, "q/-q,--quick-pid cannot be used together with sort options."},
		{[]string{"-N", "-q", "1"}, "q/-q/--quick-pid cannot be used together with negation switches."},
	} {
		got, stderr, st := runPs(mem, clock, nil, 0, tt.args...)
		if got != "" || stderr != tt.want+"\n" || st != 1 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", tt.args, got, stderr, st, tt.want)
		}
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"g"}, "error: process selection options conflict"},
		{[]string{"a", "-a"}, "error: process selection options conflict"},
		{[]string{"x", "-d"}, "error: process selection options conflict"},
		{[]string{"-e", "g"}, "error: process selection options conflict"},
		{[]string{"-e", "a", "-a"}, "error: process selection options conflict"},
		{[]string{"g", "-p", "1"}, "error: process selection options conflict"},
		{[]string{"a", "-a", "-q", "1", "--forest"}, "error: process selection options conflict"},
		{[]string{"a", "-a", "-o", "bogus"}, `error: unknown user-defined format specifier "bogus"`},
		{[]string{"g", "-y"}, "error: modifier -y without format -l makes no sense"},
		{[]string{"-g"}, "error: list of session leaders OR effective group names must follow -g"},
		{[]string{"-g", "4294967295"}, "error: list of session leaders OR effective group IDs was invalid"},
		{[]string{"-x", "-N"}, "error: must set personality to get -x option"},
		{[]string{"1", "-e"}, "error: process ID list syntax error"},
		{[]string{"1,2"}, "error: process ID list syntax error"},
		{[]string{"-1", "x"}, "error: process ID list syntax error"},
		{[]string{"-1", "-e"}, "error: process ID list syntax error"},
		{[]string{"+x"}, "error: process ID list syntax error"},
		{[]string{"+"}, "error: process ID out of range"},
		{[]string{"+-1"}, "error: process ID out of range"},
		{[]string{"-0"}, "error: process ID out of range"},
		{[]string{"-p", "08"}, "error: process ID list syntax error"},
		{[]string{"-p", "0x80000000"}, "error: process ID out of range"},
		{[]string{"-p", "99999999999999999999"}, "error: process ID out of range"},
		{[]string{"-u", "0xffffffff"}, "error: user ID out of range"},
		{[]string{"-u", "08"}, "error: user name does not exist"},
		{[]string{"W"}, "error: obsolete W option not supported (you have a /dev/drum?)"},
		{[]string{"-V", "x"}, "error: the option is exclusive: -V"},
		{[]string{"x", "V"}, "error: the option is exclusive: V"},
		{[]string{"--version", "x"}, "error: the option is exclusive: --version"},
		{[]string{"L", "x"}, "error: the option is exclusive: L"},
		{[]string{"Z", "-o", "pid"}, "error: can not use output modifiers with user-defined output"},
		{[]string{"-D"}, "error: date format must follow -D"},
		{[]string{"-D", ""}, "error: date format must follow -D"},
		{[]string{"--date-format="}, "error: date format must follow --date-format"},
	} {
		got, stderr, st := runPs(mem, clock, nil, 0, tt.args...)
		first, _, _ := strings.Cut(stderr, "\n")
		if got != "" || first != tt.want || st != 1 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", tt.args, got, first, st, tt.want)
		}
	}
}

// TestFetchThread checks a list of -p or -q that names a thread and not a
// process. ps reads the thread at the top of /proc, as the kernel shows
// it there, with the ID of its process. The list matches the ID of the
// process, so the thread shows only when another selection takes it.
func TestFetchThread(t *testing.T) {
	mem, clock := memProcDir(t, filepath.Join("testdata", "threads"))
	if err := mem.Mkdir("proc/6", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stat", "status"} {
		buf, err := os.ReadFile(filepath.Join("testdata", "threads", "proc", "4", "task", "6", name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, mem, "proc/6/"+name, string(buf))
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-p", "6"}, ""},
		{[]string{"-q", "6"}, ""},
		{[]string{"-p", "6,4"}, "4 Thread-1 (work)\n4 python3"},
		{[]string{"-e", "-p", "6"}, "4 Thread-1 (work)"},
		{[]string{"-e", "-p", "6", "-o", "lwp="}, "4 Thread-1 (work) 6"},
	} {
		args := append([]string{"-o", "pid=,comm="}, tt.args...)
		got, stderr, st := runPs(mem, clock, nil, 0, args...)
		var lines []string
		for _, l := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
			if l = strings.Join(strings.Fields(l), " "); l != "" {
				lines = append(lines, l)
			}
		}
		want := 0
		if tt.want == "" {
			want = 1
		}
		if g := strings.Join(lines, "\n"); g != tt.want || stderr != "" || st != want {
			t.Errorf("ps %v: got %q, %q, %d, want %q", args, g, stderr, st, tt.want)
		}
	}
}

// TestBSDStyle checks the formats of the SysV options under an option of
// BSD, with the headers that procps-ng 4.0.7 writes: STAT after TTY, the
// time of BSD and the arguments of the command. It also checks -P, the BSD
// Z and the column size.
func TestBSDStyle(t *testing.T) {
	mem, clock := memProcDir(t, filepath.Join("testdata", "threads"))
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"x", "-f"}, "UID          PID    PPID  C STIME TTY      STAT   TIME CMD"},
		{[]string{"x", "-l"}, "F S   UID     PID    PPID  C PRI  NI ADDR SZ WCHAN  TTY        TIME CMD"},
		{[]string{"x", "-j"}, "    PID    PGID     SID TTY      STAT   TIME COMMAND"},
		{[]string{"x", "-c"}, "    PID CLS PRI TTY      STAT   TIME COMMAND"},
		{[]string{"x", "-ly"}, "S   UID     PID    PPID  C PRI  NI   RSS    SZ WCHAN  TTY        TIME CMD"},
		{[]string{"x", "-Lf"}, "UID          PID    PPID     LWP  C NLWP STIME TTY      STAT   TIME CMD"},
		{[]string{"x", "-fP"}, "UID          PID    PPID PSR  C STIME TTY      STAT   TIME CMD"},
		{[]string{"x", "-cL"}, "    PID     LWP CLS PRI TTY      STAT   TIME COMMAND"},
		{[]string{"-P"}, "    PID PSR TTY          TIME CMD"},
		{[]string{"-FP"}, "UID          PID    PPID PSR  C    SZ   RSS STIME TTY          TIME CMD"},
		{[]string{"-lP"}, "F S   UID     PID    PPID PSR  C PRI  NI ADDR SZ WCHAN  TTY          TIME CMD"},
		{[]string{"Z", "u"}, "LABEL                           USER         PID %CPU %MEM    VSZ   RSS TTY      STAT START   TIME COMMAND"},
		{[]string{"x", "-M"}, "LABEL                               PID TTY      STAT   TIME COMMAND"},
		{[]string{"-Z", "-f", "x"}, "LABEL                           UID          PID    PPID  C STIME TTY      STAT   TIME CMD"},
	} {
		args := append(tt.args, "-p", "3")
		got, stderr, st := runPs(mem, clock, nil, 0, args...)
		header, _, _ := strings.Cut(got, "\n")
		if header != tt.want || stderr != "" || st != 0 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", args, header, stderr, st, tt.want)
		}
	}
	// The row of the BSD style shows STAT, the time of BSD and the
	// arguments.
	got, _, _ := runPs(mem, clock, nil, 0, "x", "-j", "-p", "3", "--no-headers")
	if want := "      3       0       0 ?        S<     0:00 sleep 1000\n"; got != want {
		t.Errorf("ps x -j: got %q, want %q", got, want)
	}
	// size is VmData and VmStk of status.
	got, _, _ = runPs(mem, clock, nil, 0, "-o", "size,size:3=X", "-p", "4")
	if want := " SIZE   X\n21824 21824\n"; got != want {
		t.Errorf("ps -o size: got %q, want %q", got, want)
	}
}

// TestDateFormat checks -D and --date-format, which give the format of the
// column lstart, as strftime writes it. A date of 240 bytes or more shows
// as nothing, as in procps.
func TestDateFormat(t *testing.T) {
	mem, clock := memProc(t)
	got, _, _ := runPs(mem, clock, nil, 0, "-o", "lstart=", "-p", "2")
	start, err := time.Parse("Mon Jan _2 15:04:05 2006", strings.TrimSpace(got))
	if err != nil {
		t.Fatal(err)
	}
	header := fmt.Sprintf("%24s\n", "STARTED")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-D", "%F"}, fmt.Sprintf("%24s\n", start.Format("2006-01-02"))},
		{[]string{"--date-format", "%s %Q"}, fmt.Sprintf("%24s\n", strconv.FormatInt(start.Unix(), 10)+" %Q")},
		{[]string{"--date-format=%239Y"}, fmt.Sprintf("%0239d\n", start.Year())},
		{[]string{"-D", "%240Y"}, strings.Repeat(" ", 24) + "\n"},
		{[]string{"-D", "%999999999999Y"}, strings.Repeat(" ", 24) + "\n"},
	} {
		args := append(tt.args, "-o", "lstart", "-p", "2")
		got, stderr, st := runPs(mem, clock, nil, 0, args...)
		if got != header+tt.want || stderr != "" || st != 0 {
			t.Errorf("ps %v: got %q, %q, %d, want %q", args, got, stderr, st, header+tt.want)
		}
	}
}

// TestSameAs checks options that procps-ng 4.0.7 reads as other options:
// -D with more letters takes them as its format and reads them as
// options too, the BSD O takes the old letters of a sort when its text
// is no format, and -y does nothing beside a format of BSD.
func TestSameAs(t *testing.T) {
	mem, clock := memProc(t)
	for _, tt := range [][2][]string{
		{{"-DF", "-p", "1"}, {"-F", "-p", "1"}},
		{{"-Dp1", "-o", "pid,lstart"}, {"-D", "p1", "-o", "pid,lstart", "-p", "1"}},
		{{"-DD", "%F", "-o", "lstart", "-p", "1"}, {"-D", "%F", "-o", "lstart", "-p", "1"}},
		{{"O", "-p", "x"}, {"x", "--sort=-pid"}},
		{{"O", "Tp", "x"}, {"x", "--sort=start_time,pid"}},
		{{"Op-P", "x"}, {"x", "--sort=pid,-ppid"}},
		{{"-y", "u", "x"}, {"u", "x"}},
	} {
		got, gotErr, gotSt := runPs(mem, clock, nil, 0, tt[0]...)
		want, wantErr, wantSt := runPs(mem, clock, nil, 0, tt[1]...)
		if got != want || gotErr != wantErr || gotSt != wantSt || want == "" {
			t.Errorf("ps %v: got %q, %q, %d, want %q, %q, %d as ps %v", tt[0], got, gotErr, gotSt, want, wantErr, wantSt, tt[1])
		}
	}
}
