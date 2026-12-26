package unshare

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// mapWords writes m as the arguments of newuidmap.
func mapWords(m []proc.IDMap) string {
	var s []string
	for _, r := range m {
		for _, n := range []int{r.Inner, r.Outer, r.Count} {
			s = append(s, strconv.FormatUint(uint64(uint32(n)), 10))
		}
	}
	return strings.Join(s, " ")
}

// TestIDMap tests how ranges make room for the ID of --map-user. The wanted
// maps are the arguments that unshare of util-linux 2.42.4 gave to a
// newuidmap that printed them, for a user with the ID 1000.
func TestIDMap(t *testing.T) {
	auto := idRange{outer: 100000, count: 65536, auto: true}
	subids := idRange{inner: 100000, outer: 100000, count: 65536}
	explicit := func(ss ...string) (out []idRange) {
		for _, s := range ss {
			r, ok := parseRange(s)
			if !ok {
				t.Fatalf("parseRange(%q) failed", s)
			}
			out = append(out, r)
		}
		return out
	}
	const none = -1
	for _, test := range []struct {
		ranges []idRange
		single int
		want   string
	}{
		{[]idRange{auto}, none, "0 100000 65536"},
		{[]idRange{auto}, 0, "0 1000 1 1 100000 65536"},
		{[]idRange{auto}, 5, "5 1000 1 0 100000 5 6 100005 65531"},
		{[]idRange{auto}, 65535, "65535 1000 1 0 100000 65535 65536 165535 1"},
		{[]idRange{auto}, 65536, "65536 1000 1 0 100000 65536"},
		{[]idRange{{outer: 900, count: 200, auto: true}}, 150, "150 1000 1 0 900 100 100 1001 50 151 1051 50"},
		{[]idRange{subids}, 0, "0 1000 1 100000 100000 65536"},
		{[]idRange{subids}, 100000, "100000 1000 1 100001 100000 65535"},
		{[]idRange{subids}, 165536, "165536 1000 1 100000 100000 65535"},
		{[]idRange{auto, auto}, 0, "0 1000 1 1 100000 65536 1 100000 65536"},
		{explicit("5:100000:10"), 4, "4 1000 1 5 100000 10"},
		{explicit("5:100000:10"), 5, "5 1000 1 6 100000 9"},
		{explicit("5:100000:10", "100:200:10"), 9, "9 1000 1 5 100000 4 10 100004 5 100 200 10"},
		{explicit("5:100000:10"), 15, "15 1000 1 5 100000 9"},
		{explicit("5:100000:10"), 16, "16 1000 1 5 100000 10"},
		{explicit("5:990:10"), 3, "3 1000 1 5 990 9"},
		{explicit("5:995:10"), 7, "7 1000 1 5 995 2 8 997 3 11 1001 4"},
		{explicit("5:1000:10"), 7, "7 1000 1 5 1001 2 8 1003 7"},
		{explicit("5:998:10"), none, "5 998 10"},
		{explicit("5:100000:1"), 5, "5 1000 1"},
		{explicit("0:0:4294967295"), 0, "0 1000 1 1 0 1000 1001 1001 4294966294"},
		{explicit("1:2:-1"), none, "1 2 4294967293 4294967294 0 1 0 1 1"},
		{explicit("4294967294:2:4"), none, "4294967294 2 1 0 3 3"},
		{explicit("1:2:4294967296"), none, ""},
		{explicit("1:2:4294967297"), none, "1 2 1"},
		{explicit("1:2:18446744073709551616"), none, "1 2 4294967293 4294967294 0 1 0 1 1"},
		{explicit("2,1,3", "+1: 2:3"), none, "1 2 3 1 2 3"},
	} {
		var single []proc.IDMap
		if test.single != none {
			single = []proc.IDMap{{Inner: test.single, Outer: 1000, Count: 1}}
		}
		rs := idRanges{given: true, ranges: test.ranges}
		if got := mapWords(rs.idMap(single)); got != test.want {
			t.Errorf("idMap(%+v, %d) = %q, want %q", test.ranges, test.single, got, test.want)
		}
	}
}

// oneUser is a database of users with one user.
type oneUser struct {
	applet.Users
	uid  int
	name string
}

func (u oneUser) IDs() (applet.IDs, error) {
	return applet.IDs{EUID: u.uid, EGID: u.uid}, nil
}

func (u oneUser) LookupUser(_ string, uid int, byID bool) (applet.User, error) {
	if !byID || uid != u.uid || u.name == "" {
		return applet.User{}, applet.ErrNotFound
	}
	return applet.User{Name: u.name, UID: u.uid}, nil
}

// memFiles is a file system in memory at the root.
type memFiles fstest.MapFS

func (m memFiles) Resolve(p string) (fs.FS, string, error) {
	return fstest.MapFS(m), strings.TrimPrefix(p, "/"), nil
}

// TestSubIDs tests how auto, subids and all read their files.
func TestSubIDs(t *testing.T) {
	run := func(name, v, data string) (idRanges, error) {
		inv := &applet.Invocation{Dir: "/", Host: applet.Host{Users: oneUser{uid: 1000, name: name}}}
		files := fstest.MapFS{"proc/self/uid_map": {Data: []byte("         0       1000          1\n         1     100000      65536\n")}}
		if data != "none" {
			files["etc/subuid"] = &fstest.MapFile{Data: []byte(data)}
		}
		inv.FS = memFiles(files)
		var rs idRanges
		err := rs.add(inv, v, false)
		return rs, err
	}
	for _, test := range []struct {
		name, v, data, want string
	}{
		{"amy", "auto", "bob:1:2\namy:200000:10\namy:300000:20\n", "0 200000 10"},
		{"amy", "subids", "amy:200000:10", "200000 200000 10"},
		{"amy", "auto", "1000:300000:20\namy:200000:10\n", "0 300000 20"},
		{"amy", "auto", "01000:7:8\n", "0 7 8"},
		{"amy", "auto", "\n\n#amy:1:2\namyx:5:6\namy:3\namy: 7:+8\n", "0 7 8"},
		{"amy", "auto", "amy:4294967300:6\n", "0 4 6"},
		{"amy", "auto", "amy:7:0\namy:8:9\n", ""},
		{"amy", "all", "", "0 0 1 1 1 65536"},
		{"amy", "auto", "", "no line matching user amy in /etc/subuid"},
		{"amy", "auto", " amy:5:6\namy :5:6\n1001:5:6\n", "no line matching user amy in /etc/subuid"},
		{"amy", "auto", "amy:x:5\n", "failed to parse subid map: 'x'"},
		{"amy", "auto", "amy:5:6:7\n", "failed to parse subid map: '6:7'"},
		{"amy", "auto", "amy:-5:6\n", "failed to parse subid map: '-5': Numerical result out of range"},
		{"amy", "auto", "none", "could not open '/etc/subuid': No such file or directory"},
		{"", "auto", "1000:1:2\n", "you (user 1000) don't exist."},
	} {
		rs, err := run(test.name, test.v, test.data)
		got := mapWords(rs.idMap(nil))
		if err != nil {
			got = err.Error()
		}
		if got != test.want {
			t.Errorf("%s of %q: got %q, want %q", test.v, test.data, got, test.want)
		}
	}
}

// userNS skips the test where a user that is not root gets no user
// namespace.
func userNS(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("namespaces are a feature of Linux")
	}
	if os.Geteuid() == 0 {
		t.Skip("the cases are for a user that is not root")
	}
	if st, out := realRun(t, Unshare, "unshare", "-rm", "true"); st != 0 {
		t.Skipf("this host gives no user namespace to a user: %d %q", st, out)
	}
}

// TestHelpers tests what happens when newuidmap and newgidmap run, fail or
// are missing. Programs of the test take their place, so the test does not
// depend on the ranges of the host.
func TestHelpers(t *testing.T) {
	userNS(t)
	path := os.Getenv("PATH")
	uid := strconv.Itoa(os.Geteuid())
	for _, test := range []struct {
		name, uidmap, gidmap string
		args                 []string
		status               int
		want                 string
	}{
		{"both", "echo u $2 $3 $4 $5 $6 $7", "echo g $2 $3 $4", []string{"--map-users=1:2:3", "--map-user=0", "--map-groups=4:5:6", "echo", "ran"}, 0, "u 0 " + uid + " 1 1 2 3\ng 4 5 6\nran\n"},
		{"only the users", "echo u", "echo g", []string{"--map-users=1:2:3", "--map-group=7", "sh", "-c", "id -g; cat /proc/self/setgroups"}, 0, "u\n7\ndeny\n"},
		{"only the groups", "echo u", "echo g", []string{"--map-groups=1:2:3", "--map-user=7", "sh", "-c", "id -u; cat /proc/self/setgroups"}, 0, "g\n7\nallow\n"},
		{"a failed newuidmap", "echo bad >&2; exit 3", "echo g", []string{"--map-users=1:2:3", "--map-groups=4:5:6", "echo", "ran"}, 3, "bad\n"},
		{"a failed newgidmap", "echo u", "exit 4", []string{"--map-users=1:2:3", "--map-groups=4:5:6", "echo", "ran"}, 4, "u\n"},
		{"a killed newuidmap", "kill -TERM $$", "", []string{"--map-users=1:2:3", "echo", "ran"}, 1, "unshare: newuidmap failed: signal: terminated\n"},
		{"a missing newgidmap", "echo u", "", []string{"--map-groups=1:2:3", "echo", "ran"}, 127, "unshare: failed to execute newgidmap: No such file or directory\n"},
		{"the input of the helper", "cat", "", []string{"--map-users=1:2:3", "--fork", "echo", "ran"}, 0, "ran\n"},
	} {
		dir := t.TempDir()
		for name, text := range map[string]string{"newuidmap": test.uidmap, "newgidmap": test.gidmap} {
			if text == "" {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+text+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		// Only programs of the test may be newuidmap and newgidmap.
		for _, name := range []string{"echo", "sh", "cat", "id"} {
			finder := &applet.Invocation{FS: vfs.OS(), Dir: "/", Env: applet.Environ{"PATH=" + path}}
			p, err := finder.LookPath(name)
			if err != nil {
				t.Skip(err)
			}
			if err := os.Symlink(p, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", dir)
		st, out := realRun(t, Unshare, append([]string{"unshare"}, test.args...)...)
		if st != test.status || out != test.want {
			t.Errorf("%s: got %d, %q; want %d, %q", test.name, st, out, test.status, test.want)
		}
	}
}

// TestHelperHangs ends a run whose newuidmap hangs, and makes sure that no
// process stays: newuidmap holds a lock file open, as a FIFO, whose reader
// sees the end when the last process that holds it ends.
func TestHelperHangs(t *testing.T) {
	userNS(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "newuidmap"), []byte("#!/bin/sh\necho up\nexec sleep 1000\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inv := &applet.Invocation{
		Args: []string{"unshare", "--map-users=1:2:3", "echo", "ran"}, Stdin: strings.NewReader(""), Stdout: w, Stderr: w,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C", "PATH=" + dir + ":" + os.Getenv("PATH")},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan applet.Result, 1)
	go func() {
		done <- Unshare.Run(ctx, inv)
		_ = w.Close()
	}()
	// The read ends when newuidmap runs, or fails at the deadline.
	_ = r.SetReadDeadline(time.Now().Add(60 * time.Second))
	buf := make([]byte, 100)
	n, err := r.Read(buf)
	cancel(&applet.SignalCause{Signal: 2})
	if err != nil || string(buf[:n]) != "up\n" {
		t.Fatalf("newuidmap did not start: %q %v", buf[:n], err)
	}
	select {
	case res := <-done:
		if res.Signal != 2 {
			t.Errorf("got %+v, want the end by the signal 2", res)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the run did not end")
	}
	// Each process of the run holds the pipe.
	if n, err := r.Read(buf); n != 0 || err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a process stayed: read %q, %v", buf[:n], err)
	}
}

// TestSubIDMaps takes the ranges of the user on this host, when it has
// them, through newuidmap and newgidmap of the host, and compares the maps
// and the answers with those of unshare of util-linux where it is on PATH.
func TestSubIDMaps(t *testing.T) {
	userNS(t)
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/", Env: applet.Environ{"PATH=" + os.Getenv("PATH")}, Host: applet.SystemHost()}
	var users, groups idRanges
	if err := errors.Join(users.add(inv, "auto", false), groups.add(inv, "auto", true)); err != nil {
		t.Skipf("the user has no ranges: %v", err)
	}
	if users.ranges[0].count < 100 || groups.ranges[0].count < 100 {
		t.Skip("the ranges of the user are too small")
	}
	const show = `id -u; id -g; awk '{print $1, $2, $3}' /proc/self/uid_map /proc/self/gid_map; cat /proc/self/setgroups; grep '^Cap[IPEA]' /proc/self/status`
	if st, out := realRun(t, Unshare, "unshare", "--map-auto", "-r", "true"); st != 0 {
		t.Skipf("newuidmap and newgidmap do not work on this host: %d %q", st, out)
	}
	one := func(rs idRanges, outer int) string {
		var s strings.Builder
		for _, r := range rs.idMap([]proc.IDMap{{Inner: 0, Outer: outer, Count: 1}}) {
			fmt.Fprintf(&s, "%d %d %d\n", r.Inner, r.Outer, r.Count)
		}
		return s.String()
	}
	st, out := realRun(t, Unshare, "unshare", "-fpm", "--map-auto", "-r", "-S", "0", "-G", "0", "sh", "-c", show)
	want := "0\n0\n" + one(users, os.Geteuid()) + one(groups, os.Getegid()) + "allow\n"
	if st != 0 || !strings.HasPrefix(out, want) {
		t.Errorf("--map-auto -r: got %d, %q, want %q", st, out, want)
	}
	if _, err := inv.LookPath("unshare"); err != nil {
		return
	}
	if st, _ := realRun(t, nil, "unshare", "--map-auto", "-r", "true"); st != 0 {
		t.Skip("unshare on PATH has no --map-auto")
	}
	for _, args := range [][]string{
		{"--map-auto", "sh", "-c", show},
		{"--map-auto", "--keep-caps", "sh", "-c", show},
		{"--map-auto", "-c", "sh", "-c", show},
		{"--map-subids", "-r", "sh", "-c", show},
		{"--map-users=auto", "-r", "sh", "-c", show},
		{"--map-groups=subids", "sh", "-c", show},
		{"--map-users=auto", "--setgroups=deny", "sh", "-c", show},
		{"--map-auto", "-S", "5", "-G", "6", "sh", "-c", show},
		{"--map-auto", "-r", "-S", "5", "-G", "6", "--keep-caps", "sh", "-c", show},
		{"--map-auto", "-r", "-S", "4000000000", "true"},
		{"--map-auto", "-r", "-G", "4000000000", "true"},
		{"--map-auto", "-c", "-p", "-T", "--boottime=9", "sh", "-c", "sh -c 'echo $$; true'; cat /proc/self/timens_offsets"},
		{"--map-auto", "-c", "-m", "--propagation=shared", "sh", "-c", "awk '$5 == \"/\"' /proc/self/mountinfo | grep -c shared:"},
		{"--map-auto", "-c", "-fp", "--mount-proc", "sh", "-c", "echo $$ /proc/[0-9]*"},
		{"--map-auto", "-r", "--root=/", "--wd=/usr", "pwd"},
		{"--map-auto", "-r", "sh", "-c", "exit 5"},
		{"--map-auto", "-rf", "sh", "-c", "kill -TERM $$"},
		{"--map-auto", "-r", "no-such-program"},
	} {
		args = slices.Concat([]string{"unshare"}, args)
		st, out := realRun(t, Unshare, args...)
		rst, rout := realRun(t, nil, args...)
		if st != rst || !reflect.DeepEqual(out, rout) {
			t.Errorf("%q: got %d, %q; unshare of util-linux gave %d, %q", args[1:], st, out, rst, rout)
		}
	}
}
