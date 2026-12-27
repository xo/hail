package last

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/applets/internal/utmp/utmptest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of last and compares the answers with last of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Last)
}

// TestGoldenLastb runs the cases of lastb and compares the answers with lastb
// of util-linux.
func TestGoldenLastb(t *testing.T) {
	applettest.Golden(t, Lastb)
}

// fakeClock is a clock that stands still.
type fakeClock time.Time

func (c fakeClock) Now() time.Time { return time.Time(c) }

func (fakeClock) Sleep(context.Context, time.Duration) error { return nil }

// terminal is a part Terms on which each file is a terminal.
type terminal struct{ applet.Terminals }

func (terminal) IsTerminal(any) bool { return true }

// names is a resolver that knows one address, and counts its lookups.
type names struct {
	applet.Resolver
	n int
}

func (r *names) LookupAddr(_ context.Context, addr string) (string, error) {
	r.n++
	if addr == "192.0.2.7" {
		return "host.example\x1b[m", nil
	}
	return "", errors.New("no such name")
}

func (*names) LookupCNAME(context.Context, string) (string, error) { return "", errors.ErrUnsupported }

// logins is a part Logins that gives its entries.
type logins []applet.Login

func (l logins) EachLogin(yield func(applet.Login) bool) error {
	for _, e := range l {
		if !yield(e) {
			break
		}
	}
	return nil
}

// tree returns a file system in memory with the files files, whose names
// start at the root.
func tree(t *testing.T, files map[string]string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(1000, 1000, nil)
	for name, data := range files {
		for i, c := range name {
			if c == '/' {
				if err := mem.Mkdir(name[:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
					t.Fatal(err)
				}
			}
		}
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// call runs cmd with the arguments args.
func call(t *testing.T, cmd *applet.Command, fsys vfs.Namespace, host applet.Host, env applet.Environ, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	var out, errs bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: fsys, Dir: "/", Env: env, Host: host, Applet: cmd.Name,
	}
	res := cmd.Run(ctx, inv)
	if ctx.Err() != nil {
		t.Fatalf("%q did not end", args)
	}
	return out.String(), errs.String(), res.Status
}

var utc = applet.Environ{"TZ=UTC0"}

// TestStillThere checks which sessions without a logout are still there.
func TestStillThere(t *testing.T) {
	withPID := func(r utmp.Record, pid int) utmp.Record {
		r.PID = pid
		return r
	}
	log := utmptest.Log(utmp.Linux384,
		user(-100, "old", "pts/1", ""),            // before the boot
		withPID(user(100, "ann", "tty1", ""), 7),  // the process is of ann
		withPID(user(200, "ann", "tty2", ""), 8),  // the process is of another user
		withPID(user(300, "ann", "pts/0", ""), 9), // no process, the terminal is of ann
		withPID(user(400, "bob", "pts/2", ""), 9), // no process, the terminal is of ann
		withPID(user(500, "ann", "pts/9", ""), 9), // no process and no terminal
		withPID(user(600, "ann", "../dev/pts/0", ""), 9),
		user(700, "nobody", "tty9", ""), // no such user
	)
	mem := tree(t, map[string]string{
		"log": string(log), "proc/stat": fmt.Sprintf("cpu 1\nbtime %d\n", base), "proc/7/loginuid": "1000", "proc/8/loginuid": "1001",
		"dev/pts/0": "", "dev/pts/2": "",
		"etc/passwd": "ann:x:1000:1000::/:/bin/sh\nold:x:1000:1000::/:/bin/sh\nbob:x:1001:1001::/:/bin/sh\n",
	})
	host := applet.Host{Procs: &applet.FileProcs{FS: mem}, Users: &applet.FileUsers{FS: mem}, Clock: fakeClock(time.Unix(base+1000, 0))}
	got, stderr, status := call(t, Last, mem, host, utc, "-R", "-f", "log")
	want := `nobody   tty9         Fri Dec 11 14:51    gone - no logout
ann      ../dev/pts/0 Fri Dec 11 14:50    gone - no logout
ann      pts/9        Fri Dec 11 14:48    gone - no logout
bob      pts/2        Fri Dec 11 14:46    gone - no logout
ann      pts/0        Fri Dec 11 14:45   still logged in
ann      tty2         Fri Dec 11 14:43    gone - no logout
ann      tty1         Fri Dec 11 14:41   still logged in
old      pts/1        Fri Dec 11 14:38    gone - no logout

log begins Fri Dec 11 14:38:20 2026
`
	if got != want || stderr != "" || status != 0 {
		t.Errorf("got %d %s\n%s\nwant\n%s", status, stderr, got, want)
	}
	got, _, _ = call(t, Last, mem, host, utc, "-F", "-n1", "-f", "log", "tty1")
	if want := "ann      tty1                          Fri Dec 11 14:41:40 2026   still logged in\n"; !strings.HasPrefix(got, want) {
		t.Errorf("got %s, want %s", got, want)
	}
	got, _, _ = call(t, Last, mem, host, utc, "--time-format=notime", "-n1", "-f", "log", "tty1")
	if want := "ann      tty1                            logged in\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestSystems reads the same sessions in the log of each system.
func TestSystems(t *testing.T) {
	recs := []utmp.Record{
		boot(0),
		user(100, "ann-h", "tty1", ""),
		user(200, "bob-h", "ttyp0", "192.0.2.7"),
		logout(3900, "ttyp0"),
		down(5000),
		boot(6000),
		user(6100, "cat-h", "tty1", ""),
		boot(9000),
		clock(9100, utmp.OldTime, "|"),
		clock(9200, utmp.NewTime, "{"),
	}
	want := `date     new time                      Fri Dec 11 17:13
date     old time                      Fri Dec 11 17:11
reboot   system boot                   Fri Dec 11 17:10   still running
cat-h    tty1                          Fri Dec 11 16:21 - crash  (00:48)
reboot   system boot                   Fri Dec 11 16:20   still running
shutdown system down                   Fri Dec 11 16:03 - 16:20  (00:16)
bob-h    ttyp0        192.0.2.7        Fri Dec 11 14:43 - 15:45  (01:01)
ann-h    tty1                          Fri Dec 11 14:41 - down   (01:21)
reboot   system boot                   Fri Dec 11 14:40 - 16:03  (01:23)
`
	for i := range recs {
		if recs[i].Line == "~" {
			recs[i].Host = ""
		}
	}
	for _, form := range []*utmp.Form{utmp.Linux384, utmp.Linux400, utmp.FreeBSD, utmp.FreeBSD197, utmp.NetBSD520, utmp.NetBSD516, utmp.NetBSD40, utmp.OpenBSD, utmp.MacOS} {
		mem := tree(t, map[string]string{"log": string(utmptest.Log(form, recs...))})
		got, stderr, status := call(t, Last, mem, applet.Host{}, utc, "-x", "-f", "log")
		got, _, _ = strings.Cut(got, "\nlog begins")
		if got != want || stderr != "" || status != 0 {
			t.Errorf("%v: %d %s\n%s\nwant\n%s", form, status, stderr, got, want)
		}
		got, _, _ = call(t, Last, mem, applet.Host{}, utc, "-iw", "-f", "log", "bob-h")
		if !strings.HasPrefix(got, "bob-h    ttyp0        192.0.2.7 ") && !strings.HasPrefix(got, "bob-h    ttyp0        0.0.0.0 ") || form != utmp.Linux384 && form != utmp.Linux400 && strings.Contains(got, "0.0.0.0") {
			t.Errorf("%v: -i gives %s", form, got)
		}
	}
	// macOS gives its logins through the host.
	var entries logins
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		kinds := map[string]applet.LoginKind{"reboot": applet.LoginBoot, "shutdown": applet.LoginShutdown, "date": applet.LoginOldTime, "": applet.LoginEnd}
		kind, ok := kinds[r.User]
		if !ok {
			kind = applet.LoginStart
		}
		if r.Type == utmp.NewTime {
			kind = applet.LoginNewTime
		}
		entries = append(entries, applet.Login{Kind: kind, User: r.User, Line: r.Line, Host: r.Host, PID: r.PID, Time: r.Time()})
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		got, stderr, status := call(t, Last, tree(t, nil), applet.Host{Logins: entries}, utc, "-x")
		if want := want + "\nwtmp begins Fri Dec 11 14:40:00 2026\n"; got != want || stderr != "" || status != 0 {
			t.Errorf("the logins of the host: %d %s\n%s\nwant\n%s", status, stderr, got, want)
		}
	}
	e, err := newEntries(entries)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	l := &lister{ctx: context.Background(), inv: &applet.Invocation{}, out: bufio.NewWriter(&out), format: timeFormats[1], zone: time.UTC, extended: true}
	if err := l.records(e); err != nil {
		t.Fatal(err)
	}
	if l.out.Flush(); out.String() != want {
		t.Errorf("the entries of a host:\n%s\nwant\n%s", out.String(), want)
	}
}

// TestDefaultLog checks which log each system has.
func TestDefaultLog(t *testing.T) {
	for _, test := range []struct {
		goos     string
		failures bool
		files    map[string]string
		want     string
	}{
		{"linux", false, nil, "/var/log/wtmp"},
		{"linux", true, nil, "/var/log/btmp"},
		{"freebsd", false, nil, "/var/log/utx.log"},
		{"freebsd", true, nil, ""},
		{"netbsd", false, nil, "/var/log/wtmpx"},
		{"netbsd", false, map[string]string{"var/log/wtmp": ""}, "/var/log/wtmp"},
		{"netbsd", false, map[string]string{"var/log/wtmp": "", "var/log/wtmpx": ""}, "/var/log/wtmpx"},
		{"openbsd", false, nil, "/var/log/wtmp"},
		{"darwin", false, nil, ""},
		{"windows", false, nil, ""},
	} {
		inv := &applet.Invocation{FS: tree(t, test.files), Dir: "/"}
		if got := defaultLog(inv, test.goos, test.failures); got != test.want {
			t.Errorf("%s, %v: %q, want %q", test.goos, test.failures, got, test.want)
		}
	}
}

// TestTerminal checks that no control character of a log reaches a terminal
// (D82).
func TestTerminal(t *testing.T) {
	mem := tree(t, map[string]string{
		"log":           string(utmptest.Log(utmp.Linux384, canned["control"]...)),
		"\x1b[31m\nlog": string(utmptest.Log(utmp.Linux384, canned["story"]...)),
	})
	host := applet.Host{Terms: terminal{}}
	for _, args := range [][]string{{"-w"}, {"-awT"}, {"-F"}, {"--time-format=iso"}, {"-i"}} {
		got, _, _ := call(t, Last, mem, host, utc, append(args, "-f", "log")...)
		if n := strings.Count(got, "\n"); n != 5 {
			t.Errorf("%q gives %d lines, want 5:\n%s", args, n, got)
		}
		for _, c := range []byte(got) {
			if (c < ' ' || c > '~') && c != '\n' && (c != '\t' || args[0] != "-awT") {
				t.Errorf("%q gives the byte %#x to a terminal: %q", args, c, got)
				break
			}
		}
	}
	got, _, _ := call(t, Last, mem, host, utc, "-w", "-f", "log", "n\nl\xff\x7f")
	if want := `n*Jl\377*?    tty*J3        \303\251*M*I             Fri Dec 11 14:41    gone - no logout` + "\n"; !strings.HasPrefix(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	got, _, _ = call(t, Last, mem, host, utc, "-n1", "-f", "\x1b[31m\nlog")
	if !strings.Contains(got, "\n*[[31m*Jlog begins") {
		t.Errorf("the name of the log: %q", got)
	}
	_, stderr, status := call(t, Last, mem, host, utc, "-f", "\x1b[31m")
	if want := "last: cannot open \\033[31m: No such file or directory\n"; stderr != want || status != 1 {
		t.Errorf("a missing log: %q %d, want %q", stderr, status, want)
	}
}

// TestDNS checks -d. A name of the network is escaped, and each address gets
// one lookup.
func TestDNS(t *testing.T) {
	log := utmptest.Log(utmp.Linux384, from(user(0, "a", "1", "x"), "192.0.2.7"), from(user(1, "b", "2", "x"), "192.0.2.7"), from(user(2, "c", "3", "x"), "2001:db8::1"), user(3, "d", "4", "x"))
	r := &names{}
	got, _, _ := call(t, Last, tree(t, map[string]string{"log": string(log)}), applet.Host{Resolver: r}, utc, "-dw", "--time-format=notime", "-f", "log")
	want := `d        4            0.0.0.0            no logout
c        3            2001:db8::1        no logout
b        2            host.example\033[m   no logout
a        1            host.example\033[m   no logout
`
	if got != want || r.n != 2 {
		t.Errorf("%d lookups:\n%s\nwant 2 and\n%s", r.n, got, want)
	}
}

// TestNotLogs checks files that hold no records, and what is not a file.
func TestNotLogs(t *testing.T) {
	mem := tree(t, map[string]string{"empty": "", "part": strings.Repeat("\x01", 100), "d/f": ""})
	for _, name := range []string{"empty", "part"} {
		got, stderr, status := call(t, Last, mem, applet.Host{}, utc, "-f", name)
		if !strings.HasPrefix(got, "\n"+name+" begins ") || strings.Contains(got, "1970") || stderr != "" || status != 0 {
			t.Errorf("%s: %q %q %d", name, got, stderr, status)
		}
	}
	if _, stderr, status := call(t, Last, mem, applet.Host{}, utc, "-f", "d"); stderr != "last: cannot open d: Is a directory\n" || status != 1 {
		t.Errorf("a directory: %q %d", stderr, status)
	}
	got, _, _ := call(t, Last, tree(t, map[string]string{"log": string(utmptest.Log(utmp.Linux384, user(0, "a", "b", ""))) + "\x01\x02"}), applet.Host{}, utc, "-f", "log")
	if !strings.HasPrefix(got, "a        b ") {
		t.Errorf("a log with a part of a record at its end: %q", got)
	}
}

// TestSystem runs last on the log of the host. Where last of util-linux 2.42.4
// is on PATH, it must give the same.
func TestSystem(t *testing.T) {
	env := applet.Environ{"LC_ALL=C", "TZ=UTC0"}
	stdout, stderr, status := call(t, Last, vfs.OS(), applet.SystemHost(), env, "-xF", "-n", "2000")
	switch runtime.GOOS {
	case "windows", "js", "wasip1":
		if status != 1 || !strings.Contains(stderr, "no log of logins") {
			t.Errorf("%q %d, want a message", stderr, status)
		}
		return
	}
	if status != 0 {
		// A container and a host with wtmpdb have no such file.
		if !strings.HasPrefix(stderr, "last: cannot open /var/log/") || runtime.GOOS == "darwin" {
			t.Errorf("%q %d", stderr, status)
		}
		t.Skipf("this host has no log of logins: %s", stderr)
	}
	lines := strings.Split(stdout, "\n")
	if n := len(lines); n < 3 || !strings.Contains(lines[n-2], " begins ") {
		t.Errorf("the output has no end: %q", stdout[max(0, len(stdout)-200):])
	}
	// The names in the log are those of people, so the test does not show
	// them.
	t.Logf("%d lines, %d boots", len(lines), strings.Count(stdout, "system boot"))
	if runtime.GOOS == "darwin" && !strings.Contains(stdout, "system boot") {
		t.Error("the log has no boot")
	}
	if _, stderr, status := call(t, Lastb, vfs.OS(), applet.SystemHost(), env); runtime.GOOS != "linux" && (status != 1 || !strings.Contains(stderr, "no log of the logins that failed")) {
		t.Errorf("lastb: %q %d", stderr, status)
	}
	if runtime.GOOS != "linux" || runtime.Compiler == "tinygo" {
		return
	}
	if out, err := exec.Command("last", "--version").Output(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "util-linux 2.42.4") {
		return
	}
	// Programs write to the log of the host while the test runs, so both read
	// a copy of its end.
	data, err := os.ReadFile(utmp.WtmpPath)
	if err != nil {
		t.Skip(err)
	}
	data = data[len(data)%utmp.Size:]
	data = data[max(0, len(data)-4000*utmp.Size):]
	log := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(log, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-xF"}, {"-aiw", "--time-format=iso"}, {"-R", "-s", "yesterday"}} {
		args = append(args, "-f", log)
		cmd := exec.Command("last", args...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		got, _, _ := call(t, Last, vfs.OS(), applet.SystemHost(), env, args...)
		lines, want := strings.Split(got, "\n"), strings.Split(string(out), "\n")
		differ := 0
		for i, l := range want {
			if i >= len(lines) || lines[i] != l {
				differ++
			}
		}
		// A session can end between the two runs.
		if len(lines) != len(want) || differ > 2 {
			t.Errorf("%q: %d of %d lines differ from the reference", args, differ, len(want))
		}
	}
}
