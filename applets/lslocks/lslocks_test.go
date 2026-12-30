package lslocks

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/scenetest"
)

// suite runs lslocks on the systems in testdata.
var suite = &scenetest.Suite{
	Cmd: Lslocks, Version: "lslocks from util-linux 2.42.4",
	Cases: "cases.yaml", Answers: "golden.yaml",
}

// TestGolden compares the answers to testdata/cases.yaml with those of
// lslocks of util-linux. The flag -record records them.
func TestGolden(t *testing.T) { suite.Golden(t) }

// runLine runs lslocks with the flags of line on the system s.
func runLine(t testing.TB, s *scenetest.System, line string) scenetest.Answer {
	t.Helper()
	return suite.Run(t, s, nil, append([]string{"lslocks"}, strings.Fields(line)...))
}

// TestLines checks that each line of LIBSMARTCOLS_JSON=lines is JSON. The
// reference leaves out the colon before the array of the holders.
func TestLines(t *testing.T) {
	a := suite.Run(t, scenetest.Read(t, "locks"), []string{"LIBSMARTCOLS_JSON=lines"}, []string{"lslocks", "-J", "--output-all"})
	holders := 0
	for _, l := range a.Stdout {
		var v struct {
			PID     int
			Holders []string
		}
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Errorf("%v: %s", err, l)
		}
		holders += len(v.Holders)
	}
	if len(a.Stdout) != 14 || holders != 4 {
		t.Errorf("got %d lines and %d holders, want 14 and 4", len(a.Stdout), holders)
	}
}

// TestColumns checks the list of the columns.
func TestColumns(t *testing.T) {
	a := runLine(t, scenetest.Read(t, "empty"), "-H")
	if a.Status != 0 || len(a.Stderr) > 0 || len(a.Stdout) != len(columns) {
		t.Fatalf("got %s", a)
	}
	for i, l := range a.Stdout {
		if f := strings.Fields(l); len(f) < 3 || f[0] != columns[i].Name || !strings.HasPrefix(f[1], "<") {
			t.Errorf("got the line %q", l)
		}
	}
}

// TestBadLines reads text that is no list of locks.
func TestBadLines(t *testing.T) {
	for text, want := range map[string]string{
		"":                                       "",
		"\n":                                     "failed to parse ID: ''",
		"x":                                      "failed to parse ID: 'x'",
		"1:":                                     "failed to parse '1:'",
		"1: a":                                   "failed to parse '1: a'",
		"1: FLOCK ADVISORY READ x 08:11:1 0 EOF": "failed to parse PID: 'x'",
		"1: FLOCK ADVISORY READ 1 08:11 0 EOF":   "failed to parse '08:11'",
		"1: FLOCK ADVISORY READ 1 08:11:1 y EOF": "failed to parse start: 'y'",
		"1: FLOCK ADVISORY READ 1 08:11:1 0 z":   "failed to parse end: 'z'",
		"1: -> FLOCK ADVISORY READ 1 08:11:1 0":  "failed to parse '1: -> FLOCK ADVISORY READ 1 08:11:1 0'",
		"1: FLOCK ADVISORY READ 1 08:11:99999999999999999999 0 EOF": "failed to parse '08:11:99999999999999999999'",
	} {
		_, err := parseLocks(text)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: got the error %q, want %q", text, got, want)
		}
	}
}

// FuzzLocks reads any text as a list of locks.
func FuzzLocks(f *testing.F) {
	f.Add("1: FLOCK  ADVISORY  READ 7 08:11:1001 0 EOF\n1: -> POSIX  ADVISORY  WRITE 9 08:11:1002 1 2\n")
	f.Fuzz(func(t *testing.T, text string) {
		locks, err := parseLocks(text)
		if n := strings.Count(text, "\n") + 1; err == nil && len(locks) > n {
			t.Errorf("got %d locks of %d lines", len(locks), n)
		}
	})
}

// hostLocks is a part Procs that lists the locks, as that of FreeBSD does.
type hostLocks struct {
	applet.Procs
	locks []applet.FileLock
	err   error
}

func (h hostLocks) FileLocks() ([]applet.FileLock, error) { return h.locks, h.err }

// TestHostLocks shows the locks that a host lists.
func TestHostLocks(t *testing.T) {
	h := hostLocks{locks: []applet.FileLock{
		{PID: 7, Type: "POSIX", Mode: "WRITE", Major: 0, Minor: 91, Inode: 5, Start: 1, End: 9, Path: "/mnt/b"},
		{PID: -1, Type: "FLOCK", Mode: "READ", Minor: 91, Inode: 6, Path: "/mnt/none"},
		{PID: 7777, Type: "POSIX", Mode: "READ", Minor: 91, Inode: 7},
	}}
	u := *suite
	u.Host = func(host *applet.Host) {
		h.Procs = host.Procs
		host.Procs = h
	}
	s := scenetest.Read(t, "locks")
	a := u.Run(t, s, nil, strings.Fields("lslocks -r --output-all"))
	want := []string{
		"COMMAND PID TYPE SIZE INODE MAJ:MIN MODE M START END PATH BLOCKER HOLDERS",
		`a-long-name-of-15 7 POSIX 2K 5 0:91 WRITE 0 1 9 /mnt/b  `,
		`(undefined) -1 FLOCK  6 0:91 READ 0 0 0 /mnt/none  `,
		`(unknown) 7777 POSIX  7 0:91 READ 0 0 0   `,
	}
	if a.Status != 0 || !slices.Equal(a.Stdout, want) {
		t.Errorf("got %s\nwant\n%s", a, strings.Join(want, "\n"))
	}
	if a := u.Run(t, s, nil, strings.Fields("lslocks -i -n -r -o PID")); strings.Join(a.Stdout, " ") != "7 -1" {
		t.Errorf("got %s", a)
	}
	h.err = errors.ErrUnsupported
	for _, args := range []string{"lslocks", "lslocks -J"} {
		a := u.Run(t, s, nil, strings.Fields(args))
		if want := "status 1\nlslocks: " + errNoList.Error(); a.String() != want {
			t.Errorf("%s: got %s, want %s", args, a, want)
		}
	}
}

// TestDevice finds the file of a lock when two open files have the number of
// its inode, and when its descriptor is 0. The reference takes the first file
// after the descriptor 0.
func TestDevice(t *testing.T) {
	const tree = `
-- run/scene.stat --
/mnt/a 4 0x811 - - - 10 -
/mnt/b 4 0x812 - - - 20 -
/mnt/c 4 0x813 - - - 30 -
-- end --
mnt/a: a
mnt/b: b
mnt/c: c
proc/7/comm: seven
proc/7/fd/3 -> /mnt/a
proc/7/fd/4 -> /mnt/b
proc/8/comm: eight
proc/8/fd/0 -> /mnt/c
-- proc/locks --
1: FLOCK  ADVISORY  READ 7 08:12:4 0 EOF
2: FLOCK  ADVISORY  READ 7 08:11:4 0 EOF
3: FLOCK  ADVISORY  READ 7 00:20:4 0 EOF
4: FLOCK  ADVISORY  READ 8 08:13:4 0 EOF
5: FLOCK  ADVISORY  READ 8 00:20:4 0 EOF
-- end --
`
	a := runLine(t, scenetest.Parse(t, tree), "-r -n -o PATH,SIZE")
	if want := []string{" ", "/mnt/c 30B", "/mnt/a 10B", "/mnt/a 10B", "/mnt/b 20B"}; !slices.Equal(a.Stdout, want) {
		t.Errorf("got %q, want %q", a.Stdout, want)
	}
}

// TestNumeric checks the sizes in a locale with a comma as the decimal sign. JSON
// keeps the point (D132).
func TestNumeric(t *testing.T) {
	s := scenetest.Read(t, "locks")
	applettest.CommaLocale(t, s)
	for args, want := range map[string]string{
		"lslocks -n -r -o PATH,SIZE": "/mnt/c 1,5K",
		"lslocks -J -o PATH,SIZE":    `"size": "1.5K"`,
	} {
		a := suite.Run(t, s, applettest.NumericEnv(s), strings.Fields(args))
		if got := strings.Join(a.Stdout, "\n"); a.Status != 0 || !strings.Contains(got, want) || strings.Contains(got, "1,5K") == strings.Contains(got, "1.5K") {
			t.Errorf("%s: got %s, want %s in it", args, a, want)
		}
	}
}
