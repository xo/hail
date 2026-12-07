package dmesg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// run2 is one run of dmesg for the tests of this file.
type run2 struct {
	args   []string
	env    []string
	files  map[string]string
	term   bool
	runner applet.Runner
}

// do runs dmesg with the host of the probes: the system started on
// 2026-12-06 at 21:45:05.49 UTC. It returns the standard output, the
// standard error and the status.
func (r run2) do(t *testing.T) (string, string, int) {
	t.Helper()
	mem := vfs.NewMem()
	for name, data := range r.files {
		for i := range len(name) {
			if name[i] != '/' {
				continue
			}
			if err := vfs.Mkdir(mem, name[:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				t.Fatal(err)
			}
		}
		mode := fs.FileMode(0o644)
		if strings.HasPrefix(name, "bin/") {
			mode = 0o755
		}
		w, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, mode)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var out, errBuf bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"dmesg"}, r.args...),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errBuf,
		FS:     applettest.System(mem),
		Dir:    "/",
		Env:    applet.Environ(r.env),
		Runner: r.runner,
		Host: applet.Host{
			Procs: fakeProcs{uptime: "4494.51 9000.00\n"},
			Clock: fakeClock{now: time.Date(2026, 12, 6, 23, 0, 0, 0, time.UTC)},
		},
	}
	if r.term {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &out)
	}
	st := Dmesg.Run(context.Background(), inv).Status
	return out.String(), errBuf.String(), st
}

// The buffers of the probes of util-linux dmesg 2.42.4.
const (
	relK  = "<6>[    0.000000] Linux version 6.1\n<4>[    1.500000] warn: here\n<14>[   12.345678] user msg\nplain line\n<3>[   13.000000] err line\n<7>no time\n<30>[   14.250000] daemon: info\n[   15.000000] time only\n<0>[  100.000001] emerg\n<6>[  400.000000] later: x\n<6>[  400.500000] later2\n<6>[ 4000.000000] much later\n"
	relK2 = "<6>[    0.000000] a\n<6>[   50.000000] b\n<6>[  110.000000] c\n<6>[  125.000000] d\n<6>[  125.500000] e\n<6>[  126.000000] f\n<6>[  3.250000] g\n<6>[  12345.678901] h\n<6>[  12345.178901] i\n<6>[  400000.000000] j\n<6>[  1000000.000000] k\n<6>[   1000000.000001] l\n"
	relK3 = "<6>[    0.000000] a: x\nnext\n<4>[    1.500000] b\n<3>[   70.000000] c\n"
	relK4 = "<6>[   20.000000] a\n<6>[    7.000000] b\n<6>[    6.500000] c\n<6>[    6.900000] c2\n<6>[    6.950000] c3\n<6>[   7.450000] d\n<6>[    7.440000] d2\n<6>no time\n<6>[    7.440000] d3\n<6>[   9.000000] e\n<6>[   0.000000] f\n<6>[   1.000000] g\n<6>[   0.000001] h\n<6>[   0.000002] i\n"
	relK5 = "<6>[    0.000000] a\n<7>[   70.000000] b\n<6>[   75.000000] c\n<6>[  130.000000] \n<6>[  131.000000] d\n<7>[  200.000000] e\n<6>[  140.000000] f\n"
	relK6 = "<6>[   20.000000] a\n<6>[    7.000000] b\ncont\n<6>[    8.000000] c\ncont2\n"
)

// TestRelTime checks -e, -H and the formats of the time together, against
// what util-linux dmesg 2.42.4 wrote on the host.
func TestRelTime(t *testing.T) {
	scheme := map[string]string{"k": relK, "cfg/terminal-colors.d/dmesg.scheme": "time 34\nreltime 35\ntimebreak 36\n"}
	tests := []struct {
		name string
		r    run2
		want string
	}{
		{"reltime", run2{args: []string{"-F", "k", "-e"}, files: map[string]string{"k": relK}},
			"[Dec 6 21:45] Linux version 6.1\n[  +0.000000] warn: here\n[ +10.845678] user msg\n              plain line\n[  +0.654322] err line\n[  -13.000000] no time\n[  +0.000000] daemon: info\n              [   15.000000] time only\n[Dec 6 21:46] emerg\n[Dec 6 21:51] later: x\n[  +0.500000] later2\n[Dec 6 22:51] much later\n"},
		{"reltime with colors", run2{args: []string{"-F", "k", "-e", "--color=always"}, files: map[string]string{"k": relK}},
			"\x1b[32m\x1b[1m[Dec 6 21:45] \x1b[0mLinux version 6.1\n\x1b[32m[  +0.000000] \x1b[0m\x1b[33mwarn: \x1b[0m\x1b[1mhere\x1b[0m\n\x1b[32m[ +10.845678] \x1b[0muser msg\n              plain line\n\x1b[32m[  +0.654322] \x1b[0m\x1b[31merr line\x1b[0m\n\x1b[32m[  -13.000000] \x1b[0mno time\n\x1b[32m[  +0.000000] \x1b[0m\x1b[33mdaemon: \x1b[0minfo\n              [   15.000000] time only\n\x1b[32m\x1b[1m[Dec 6 21:46] \x1b[0memerg\n\x1b[32m\x1b[1m[Dec 6 21:51] \x1b[0m\x1b[33mlater: \x1b[0mx\n\x1b[32m[  +0.500000] \x1b[0mlater2\n\x1b[32m\x1b[1m[Dec 6 22:51] \x1b[0mmuch later\n"},
		{"reltime and a date with a scheme", run2{args: []string{"-F", "k", "-e", "-T", "--color=always"}, env: []string{"XDG_CONFIG_HOME=/cfg"}, files: scheme},
			"\x1b[36m[Dec 6 21:45] [Sun Dec  6 21:45:05 2026] \x1b[0mLinux version 6.1\n\x1b[34m[  +0.000000] [Sun Dec  6 21:45:06 2026] \x1b[0m\x1b[33mwarn: \x1b[0m\x1b[1mhere\x1b[0m\n\x1b[34m[ +10.845678] [Sun Dec  6 21:45:17 2026] \x1b[0muser msg\n                           plain line\n\x1b[34m[  +0.654322] [Sun Dec  6 21:45:18 2026] \x1b[0m\x1b[31merr line\x1b[0m\n\x1b[34m[  -13.000000] [Sun Dec  6 21:45:05 2026] \x1b[0mno time\n\x1b[34m[  +0.000000] [Sun Dec  6 21:45:19 2026] \x1b[0m\x1b[33mdaemon: \x1b[0minfo\n                           [   15.000000] time only\n\x1b[36m[Dec 6 21:46] [Sun Dec  6 21:46:45 2026] \x1b[0memerg\n\x1b[36m[Dec 6 21:51] [Sun Dec  6 21:51:45 2026] \x1b[0m\x1b[33mlater: \x1b[0mx\n\x1b[34m[  +0.500000] [Sun Dec  6 21:51:45 2026] \x1b[0mlater2\n\x1b[36m[Dec 6 22:51] [Sun Dec  6 22:51:45 2026] \x1b[0mmuch later\n"},
		{"negative deltas", run2{args: []string{"-F", "k", "-e", "-d"}, files: map[string]string{"k": relK4}},
			"[Dec 6 21:45] [   20.000000 <    0.000000>] a\n[  -13.000000] [    7.000000 <  -13.000000>] b\n[  -0.500000] [    6.500000 <   -0.500000>] c\n[  +0.400000] [    6.900000 <    0.400000>] c2\n[  +0.050000] [    6.950000 <    0.050000>] c3\n[  +0.500000] [    7.450000 <    0.500000>] d\n[  -0.010000] [    7.440000 <   -0.010000>] d2\n[  -7.440000] [    0.000000 <   -7.440000>] no time\n[  +0.000000] [    7.440000 <    0.000000>] d3\n[  +1.560000] [    9.000000 <    1.560000>] e\n[  -9.000000] [    0.000000 <   -9.000000>] f\n[  +0.000000] [    1.000000 <    0.000000>] g\n[  -0.999999] [    0.000001 <   -0.999999>] h\n[  +0.000001] [    0.000002 <    0.000001>] i\n"},
		{"dropped and empty messages", run2{args: []string{"-F", "k", "-e", "-d"}, files: map[string]string{"k": relK5}},
			"[Dec 6 21:45] [    0.000000 <    0.000000>] a\n[Dec 6 21:46] [   70.000000 <    0.000000>] b\n[  +5.000000] [   75.000000 <    5.000000>] c\n\n[Dec 6 21:47] [  131.000000 <   56.000000>] d\n[Dec 6 21:48] [  200.000000 <   69.000000>] e\n[Dec 6 21:47] [  140.000000 <  -60.000000>] f\n"},
		{"a level", run2{args: []string{"-F", "k", "-e", "-l", "info"}, files: map[string]string{"k": relK5}},
			"[Dec 6 21:45] a\n[Dec 6 21:46] c\n\n[Dec 6 21:47] d\n[  -60.000000] f\n"},
		{"minutes, hours and days", run2{args: []string{"-F", "k", "-e"}, files: map[string]string{"k": relK2}},
			"[Dec 6 21:45] a\n[  +0.000000] b\n[Dec 6 21:46] c\n[Dec 6 21:47] d\n[  +0.500000] e\n[  +0.500000] f\n[Dec 6 21:45] g\n[Dec 7 01:10] h\n[  -0.500000] i\n[Dec11 12:51] j\n[Dec18 11:31] k\n[  +0.000001] l\n"},
		{"next lines after a negative delta", run2{args: []string{"-F", "k", "-e"}, files: map[string]string{"k": relK6}},
			"[Dec 6 21:45] a\n[  -13.000000] b\n               cont\n[  +1.000000] c\n              cont2\n"},
		{"the delta, a date and reltime", run2{args: []string{"-F", "k", "-d", "-T", "-e", "-x"}, files: map[string]string{"k": relK3}},
			"kern  :info  : [Sun Dec  6 21:45:05 2026 <    0.000000>] [Dec 6 21:45] a: x\n                             next\nkern  :warn  : [Sun Dec  6 21:45:06 2026 <    0.000000>] [  +0.000000] b\nkern  :err   : [Sun Dec  6 21:46:15 2026 <   68.500000>] [Dec 6 21:46] c\n"},
		{"reltime, a date and the delta", run2{args: []string{"-F", "k", "-e", "-T", "-d"}, files: map[string]string{"k": relK3}},
			"[Dec 6 21:45] [Sun Dec  6 21:45:05 2026 <    0.000000>] a: x\n                                          next\n[  +0.000000] [Sun Dec  6 21:45:06 2026 <    0.000000>] b\n[Dec 6 21:46] [Sun Dec  6 21:46:15 2026 <   68.500000>] c\n"},
		{"the time format delta and a date", run2{args: []string{"-F", "k", "--time-format=delta", "-T"}, files: map[string]string{"k": relK3}},
			"[Sun Dec  6 21:45:05 2026 <    0.000000>] a: x\n                                          next\n[Sun Dec  6 21:45:06 2026 <    0.000000>] b\n[Sun Dec  6 21:46:15 2026 <   68.500000>] c\n"},
		{"human without a terminal", run2{args: []string{"-F", "k", "-H"}, files: map[string]string{"k": relK3}},
			"[Dec 6 21:45] a: x\n              next\n[  +0.000000] b\n[Dec 6 21:46] c\n"},
		{"the time format raw and reltime", run2{args: []string{"-F", "k", "--time-format=raw", "-e"}, files: map[string]string{"k": relK3}},
			"[    0.000000] [Dec 6 21:45] a: x\n              next\n[    1.500000] [  +0.000000] b\n[   70.000000] [Dec 6 21:46] c\n"},
	}
	for _, test := range tests {
		got, errText, st := test.r.do(t)
		if got != test.want || errText != "" || st != 0 {
			t.Errorf("%s: got\n%q, %q, %d; want\n%q", test.name, got, errText, st, test.want)
		}
	}
}

// TestTimeFormats checks the order and the merges of the formats of the
// time.
func TestTimeFormats(t *testing.T) {
	tests := []struct {
		formats []int
		notime  bool
		want    []int
	}{
		{nil, false, []int{timeRaw}},
		{nil, true, nil},
		{[]int{timeRel, timeCtime}, true, nil},
		{[]int{timeRel, timeRawDelta}, true, []int{timeDelta}},
		{[]int{timeCtime, timeRawDelta}, false, []int{timeCtimeDelta}},
		{[]int{timeRawDelta, timeCtime, timeRel}, false, []int{timeCtimeDelta, timeRel}},
		{[]int{timeRel, timeCtime, timeDelta}, false, []int{timeRel, timeCtimeDelta}},
		{[]int{timeRawDelta, timeDelta}, false, []int{timeRawDelta, timeDelta}},
		{[]int{timeISO, timeRawDelta}, false, []int{timeISO, timeRawDelta}},
	}
	for _, test := range tests {
		got := timeFormats(&options{formats: test.formats, notime: test.notime})
		if !slices.Equal(got, test.want) {
			t.Errorf("timeFormats(%v, %v) = %v, want %v", test.formats, test.notime, got, test.want)
		}
	}
}

// pagerRunner is a runner that records the pager that dmesg starts. It
// reads limit bytes of the standard input at most, or all of it when limit
// is negative, and writes them to the standard output after a mark.
type pagerRunner struct {
	limit int
	err   error
	argv  []string
	env   applet.Environ
}

func (p *pagerRunner) Run(_ context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	p.argv, p.env = argv, inv.Env
	if p.err != nil {
		return applet.Result{}, p.err
	}
	in := inv.Stdin
	if p.limit >= 0 {
		in = io.LimitReader(in, int64(p.limit))
	}
	buf, err := io.ReadAll(in)
	if err != nil {
		return applet.Exit(1), nil
	}
	_, _ = io.WriteString(inv.Stdout, "PAGER:"+string(buf))
	return applet.Exit(0), nil
}

// TestPager checks the pager of -H.
func TestPager(t *testing.T) {
	files := map[string]string{"k": relK3, "bin/less": "", "bin/pg": "", "nox": ""}
	plain := "a: x\nnext\nb\nc\n"
	path := "PATH=/bin"
	tests := []struct {
		name     string
		args     []string
		env      []string
		term     bool
		paged    bool
		argv     []string
		less, lv string
	}{
		{"less by default", []string{"-H", "-t"}, []string{path}, true, true, []string{"sh", "-c", "less"}, "FRSX", "-c"},
		{"PAGER", []string{"-H", "-t"}, []string{path, "PAGER=  pg -x 'a b'"}, true, true, []string{"sh", "-c", "  pg -x 'a b'"}, "FRSX", "-c"},
		{"LESS and LV kept", []string{"-H", "-t"}, []string{path, "LESS=abc", "LV="}, true, true, []string{"sh", "-c", "less"}, "abc", ""},
		{"a path", []string{"-H", "-t"}, []string{path, "PAGER=/bin/pg"}, true, true, []string{"sh", "-c", "/bin/pg"}, "FRSX", "-c"},
		{"a path that cannot run", []string{"-H", "-t"}, []string{path, "PAGER=/nox"}, true, false, nil, "", ""},
		{"a pager not on PATH", []string{"-H", "-t"}, []string{"PATH=/usr/bin"}, true, false, nil, "", ""},
		{"a tab after the name", []string{"-H", "-t"}, []string{path, "PAGER=pg\t-x"}, true, false, nil, "", ""},
		{"cat", []string{"-H", "-t"}, []string{path, "PAGER=cat"}, true, false, nil, "", ""},
		{"empty", []string{"-H", "-t"}, []string{path, "PAGER="}, true, false, nil, "", ""},
		{"blanks", []string{"-H", "-t"}, []string{path, "PAGER=  "}, true, false, nil, "", ""},
		{"-P", []string{"-H", "-t", "-P"}, []string{path}, true, false, nil, "", ""},
		{"a pipe", []string{"-H", "-t"}, []string{path}, false, false, nil, "", ""},
		{"no -H", []string{"-e", "-t"}, []string{path}, true, false, nil, "", ""},
	}
	for _, test := range tests {
		pr := &pagerRunner{limit: -1}
		got, errText, st := run2{args: append([]string{"-F", "k"}, test.args...), env: test.env, files: files, term: test.term, runner: pr}.do(t)
		want := plain
		if test.paged {
			want = "PAGER:" + plain
		}
		if got != want || errText != "" || st != 0 || !slices.Equal(pr.argv, test.argv) {
			t.Errorf("%s: got %q, %q, %d, argv %q; want %q, argv %q", test.name, got, errText, st, pr.argv, want, test.argv)
			continue
		}
		if test.paged && (pr.env.Get("LESS") != test.less || pr.env.Get("LV") != test.lv) {
			t.Errorf("%s: LESS=%q LV=%q, want %q and %q", test.name, pr.env.Get("LESS"), pr.env.Get("LV"), test.less, test.lv)
		}
	}
}

// TestPagerEnds checks a pager that does not start, and a pager that ends
// before it reads the output.
func TestPagerEnds(t *testing.T) {
	big := strings.Repeat("<6>[    1.000000] a line of a long buffer\n", 4000)
	run := func(buf string, pr *pagerRunner) (string, string, int) {
		return run2{args: []string{"-F", "k", "-H", "-t"}, env: []string{"PATH=/bin"}, files: map[string]string{"k": buf, "bin/less": ""}, term: true, runner: pr}.do(t)
	}
	notFound := &fs.PathError{Op: "exec", Path: "sh", Err: syscall.ENOENT}
	if got, errText, st := run(relK3, &pagerRunner{err: notFound}); got != "a: x\nnext\nb\nc\n" || errText != "" || st != 0 {
		t.Errorf("no pager: got %q, %q, %d", got, errText, st)
	}
	if got, errText, st := run(big, &pagerRunner{err: errors.New("cannot run")}); len(got) != 4000*len("a line of a long buffer\n") || errText != "" || st != 0 {
		t.Errorf("no pager, a long output: got %d bytes, %q, %d", len(got), errText, st)
	}
	// util-linux writes a short output into the buffer of the pipe, and
	// a long one fails without a message.
	if got, errText, st := run(relK3, &pagerRunner{limit: 0}); got != "PAGER:" || errText != "" || st != 0 {
		t.Errorf("a short output: got %q, %q, %d", got, errText, st)
	}
	if got, errText, st := run(big, &pagerRunner{limit: 10}); got != "PAGER:a line of " || errText != "" || st != 1 {
		t.Errorf("a long output: got %q, %q, %d", got, errText, st)
	}
}
