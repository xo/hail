//go:build unix

package sftp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// realServer is the server of OpenSSH.
const realServer = "/usr/lib/ssh/sftp-server"

// startReal starts the server of OpenSSH in the directory dir, and skips
// the test when the machine lacks it.
func startReal(t *testing.T, dir string, args ...string) (io.Reader, io.WriteCloser) {
	t.Helper()
	if _, err := os.Stat(realServer); err != nil {
		t.Skip("no " + realServer)
	}
	cmd := exec.Command(realServer, append([]string{"-e", "-l", "QUIET", "-u", "022"}, args...)...)
	cmd.Dir = dir
	w, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	r, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = w.Close()
		_ = cmd.Wait()
	})
	return r, w
}

// fill makes the files that both servers serve.
func fill(t *testing.T, dir string) {
	t.Helper()
	at := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, d := range []string{"d", "d/sub"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{"f": "hello\n", "d/one": "1", "d/two": bytesOf(300000), "ro": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("d/one", filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop", filepath.Join(dir, "loop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "ro"), 0o444); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"f", "d/one", "d/two", "ro", "d/sub", "d"} {
		if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// ownServer returns a server of dir with the user of the process.
func ownServer(t *testing.T, dir string) *Server {
	t.Helper()
	host := applet.SystemHost()
	u, err := host.Users.LookupUser("", os.Getuid(), true)
	if err != nil {
		t.Skip("the user has no name")
	}
	return &Server{
		Files: Files{FS: vfs.OS(), Dir: dir, Umask: 0o022, ForceUmask: true},
		User:  u, Users: host.Users, Now: time.Now, Zone: time.Local,
	}
}

// TestServerReplies sends the same requests to the server of OpenSSH and to
// this one, and compares each reply byte by byte.
func TestServerReplies(t *testing.T) {
	parent := t.TempDir()
	dirs := []string{filepath.Join(parent, "real"), filepath.Join(parent, "hail")}
	for _, d := range dirs {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
		fill(t, d)
	}
	realR, realW := startReal(t, dirs[0])
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := ownServer(t, dirs[1])
	task := applet.Go(func() {
		s.Serve(context.Background(), inR, outW)
		_ = outW.Close()
		_ = inR.Close()
	})
	defer func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = task.Wait()
	}()

	h := func(n byte) string { return "\x00\x00\x00" + string(rune(n)) }
	mt := Attr{Flags: AttrTimes, Atime: 1000000000, Mtime: 1100000000}
	perm := func(p uint32) Attr { return Attr{Flags: AttrPerm, Perm: p} }
	home := fmt.Sprintf("~%s", s.User.Name)
	type req struct {
		typ  byte
		args []any
	}
	ext := func(args ...any) req { return req{typeExtended, args} }
	reqs := []req{
		{typeRealpath, []any{"."}},
		{typeRealpath, []any{""}},
		{typeRealpath, []any{"l"}},
		{typeRealpath, []any{"d/../nope"}},
		{typeRealpath, []any{"nope/x"}},
		{typeRealpath, []any{"loop"}},
		{typeRealpath, []any{"/"}},
		{typeRealpath, []any{"f/"}},
		{typeRealpath, []any{"f/x"}},
		{typeLstat, []any{"l/"}},
		{typeOpen, []any{"f/", openRead, Attr{}}},
		{typeOpen, []any{"nope/", openWrite | openCreate, perm(0o666)}},
		{typeStat, []any{"f"}},
		{typeStat, []any{"f/"}},
		{typeStat, []any{"l"}},
		{typeStat, []any{"loop"}},
		{typeStat, []any{"nope"}},
		{typeStat, []any{""}},
		{typeLstat, []any{"d"}},
		{typeLstat, []any{"nope"}},
		{typeOpen, []any{"nope", openRead, Attr{}}},
		{typeOpen, []any{"f", openRead, Attr{}}},
		{typeOpen, []any{"new", openWrite | openCreate, perm(0o666)}},
		{typeOpen, []any{"new", openWrite | openCreate | openExcl, perm(0o666)}},
		{typeOpen, []any{"d", openWrite, Attr{}}},
		{typeOpen, []any{"d", openRead, Attr{}}},
		{typeClose, []any{h(2)}},
		{typeClose, []any{h(2)}},
		{typeClose, []any{"xyz"}},
		{typeRead, []any{h(0), uint64(0), 100}},
		{typeRead, []any{h(0), uint64(2), 2}},
		{typeRead, []any{h(0), uint64(6), 2}},
		{typeRead, []any{h(0), uint64(1) << 63, 2}},
		{typeRead, []any{h(0), uint64(0), 0}},
		{typeRead, []any{h(1), uint64(0), 5}},
		{typeRead, []any{h(9), uint64(0), 5}},
		{typeWrite, []any{h(1), uint64(4), "data"}},
		{typeWrite, []any{h(1), uint64(0), ""}},
		{typeWrite, []any{h(0), uint64(0), "no"}},
		{typeWrite, []any{h(7), uint64(0), "no"}},
		{typeFsetstat, []any{h(1), mt}},
		{typeFstat, []any{h(1)}},
		{typeFsetstat, []any{h(1), Attr{Flags: AttrSize | AttrPerm, Size: 3, Perm: 0o4640}}},
		{typeFsetstat, []any{h(1), mt}},
		{typeFstat, []any{h(1)}},
		{typeFstat, []any{h(8)}},
		{typeFsetstat, []any{h(8), mt}},
		ext(extFsync, h(1)),
		ext(extFsync, h(9)),
		ext(extCopyData, h(0), uint64(0), uint64(0), h(1), uint64(1)),
		ext(extCopyData, h(0), uint64(0), uint64(100), h(1), uint64(1)),
		ext(extCopyData, h(0), uint64(0), uint64(0), h(0), uint64(1)),
		ext(extCopyData, h(1), uint64(0), uint64(0), h(0), uint64(1)),
		{typeFsetstat, []any{h(1), mt}},
		{typeStat, []any{"new"}},
		{typeClose, []any{h(1)}},
		{typeClose, []any{h(0)}},
		{typeOpen, []any{"f", openWrite | openAppend, Attr{}}},
		{typeWrite, []any{h(0), uint64(0), "end"}},
		{typeClose, []any{h(0)}},
		{typeOpen, []any{"f", openRead, Attr{}}},
		{typeRead, []any{h(0), uint64(0), 100}},
		{typeClose, []any{h(0)}},
		{typeOpen, []any{"d/two", openRead, Attr{}}},
		{typeRead, []any{h(0), uint64(0), 1 << 20}},
		{typeClose, []any{h(0)}},
		{typeSetstat, []any{"ro", perm(0o600)}},
		{typeSetstat, []any{"ro", mt}},
		{typeSetstat, []any{"ro", Attr{}}},
		{typeSetstat, []any{"nope", mt}},
		{typeStat, []any{"ro"}},
		ext(extLsetstat, "l", mt),
		ext(extLsetstat, "l", Attr{Flags: AttrSize}),
		ext(extLsetstat, "nope", mt),
		{typeLstat, []any{"l"}},
		{typeMkdir, []any{"m", perm(0o777)}},
		{typeMkdir, []any{"m", perm(0o777)}},
		{typeMkdir, []any{"no/m", perm(0o777)}},
		{typeSetstat, []any{"m", mt}},
		{typeStat, []any{"m"}},
		{typeOpendir, []any{"nope"}},
		{typeOpendir, []any{"f"}},
		{typeOpendir, []any{"d"}},
		{typeReaddir, []any{h(0)}},
		{typeReaddir, []any{h(0)}},
		{typeRead, []any{h(0), uint64(0), 5}},
		{typeWrite, []any{h(0), uint64(0), "x"}},
		{typeFstat, []any{h(0)}},
		{typeClose, []any{h(0)}},
		{typeReaddir, []any{h(0)}},
		{typeRemove, []any{"m"}},
		{typeRemove, []any{"nope"}},
		{typeRmdir, []any{"m"}},
		{typeRmdir, []any{"m"}},
		{typeRmdir, []any{"f"}},
		{typeRmdir, []any{"d"}},
		{typeRename, []any{"f", "new"}},
		{typeRename, []any{"f", "f2"}},
		{typeRename, []any{"f", "f2"}},
		{typeRename, []any{"d/sub", "sub"}},
		{typeRename, []any{"sub", "d"}},
		ext(extPosixRename, "f2", "new"),
		ext(extPosixRename, "f2", "new"),
		ext(extPosixRename, "new", "d"),
		ext(extHardlink, "new", "hard"),
		ext(extHardlink, "new", "hard"),
		ext(extHardlink, "nope", "hard2"),
		{typeSymlink, []any{"any where", "s"}},
		{typeSymlink, []any{"any where", "s"}},
		{typeReadlink, []any{"s"}},
		{typeReadlink, []any{"new"}},
		{typeReadlink, []any{"nope"}},
		ext(extExpandPath, "~"),
		ext(extExpandPath, "~/d"),
		ext(extExpandPath, home),
		ext(extExpandPath, home+"/nope"),
		ext(extExpandPath, "~no-such-user/x"),
		ext(extExpandPath, "d/../l"),
		ext(extExpandPath, ""),
		ext(extHome, s.User.Name),
		ext(extHome, ""),
		ext(extHome, "no-such-user"),
		ext(extUsersGroups, "\x00\x00\x00\x00\x7f\x01\x02\x03", "\x00\x00\x00\x00"),
		ext(extStatvfs, "nope"),
		ext("nope@example.com"),
		ext("open"),
		{typeRemove, []any{"hard"}},
		{typeRemove, []any{"s"}},
	}
	ask := func(b []byte) (got [2]string) {
		for i, side := range []struct {
			r io.Reader
			w io.Writer
		}{{realR, realW}, {outR, inW}} {
			if _, err := side.w.Write(b); err != nil {
				t.Fatalf("%s: %v", filepath.Base(dirs[i]), err)
			}
			p, err := readPacket(side.r, nil)
			if err != nil {
				t.Fatalf("%s: %v", filepath.Base(dirs[i]), err)
			}
			got[i] = strings.ReplaceAll(string(p), dirs[i], "DIR")
			// both names of the directories have the same length
			if len(dirs[0]) != len(dirs[1]) {
				t.Fatal("the lengths differ")
			}
		}
		return got
	}
	p := newPacket(typeInit, 4)
	p.u32(3)
	if got := ask(p.finish()); got[0] != got[1] {
		t.Errorf("version:\nreal %q\nhail %q", got[0], got[1])
	}
	for i, q := range reqs {
		p := newPacket(q.typ, 64)
		p.u32(uint32(i))
		for _, a := range q.args {
			switch a := a.(type) {
			case string:
				p.str(a)
			case int:
				p.u32(uint32(a))
			case uint64:
				p.u64(a)
			case Attr:
				p.attr(a)
			}
		}
		got := ask(p.finish())
		if q.typ == typeReaddir {
			got[0], got[1] = sorted(t, got[0]), sorted(t, got[1])
		}
		if got[0] != got[1] {
			t.Errorf("request %d, type %d %.80q:\nreal %.300q\nhail %.300q", i, q.typ, fmt.Sprint(q.args), got[0], got[1])
		}
	}
	a, b := Files{FS: vfs.OS(), Dir: "/"}, Files{FS: vfs.OS(), Dir: "/"}
	if x, y := tree(t, &a, dirs[0]), tree(t, &b, dirs[1]); !equal(x, y) {
		t.Errorf("the files differ:\nreal %v\nhail %v", slices.Sorted(keys(x)), slices.Sorted(keys(y)))
	}
}

// sorted returns the entries of the reply p to a readdir in their order.
// It drops what a listing or another test changes: the times of access, and
// the line of the parent.
func sorted(t *testing.T, p string) string {
	r := &parser{b: []byte(p)}
	if r.u8() != typeName {
		return p
	}
	r.u32()
	var list []string
	for n := r.u32(); n > 0; n-- {
		name, long, a := r.str(), r.str(), r.attr()
		a.Atime = 0
		if name == ".." {
			long, a = "", Attr{Flags: a.Flags, Perm: a.Perm}
		}
		list = append(list, fmt.Sprintf("%q %q %+v", name, long, a))
	}
	if r.err != nil {
		t.Error(r.err)
	}
	slices.Sort(list)
	return strings.Join(list, "\n")
}

// TestClientReal runs the client with the server of OpenSSH.
func TestClientReal(t *testing.T) {
	dir, here := t.TempDir(), t.TempDir()
	fill(t, dir)
	r, w := startReal(t, dir)
	local := Files{FS: vfs.OS(), Dir: here, Umask: 0o022}
	log := new(bytes.Buffer)
	c, err := NewClient(context.Background(), r, w, Options{Files: local, Log: &Log{W: log, Level: LevelInfo}})
	defer func() {
		_ = w.Close()
		c.Close()
	}()
	must(t, log, err)
	data := bytesOf(3 << 20)
	if err := os.WriteFile(filepath.Join(here, "big"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	must(t, log, c.Upload("big", "big", CopyFlags{Preserve: true, Fsync: true}))
	must(t, log, c.Download("big", "back", nil, CopyFlags{Preserve: true}))
	must(t, log, c.Copy("big", "big2"))
	must(t, log, c.Download("big2", "back2", nil, CopyFlags{InPlace: true}))
	for _, name := range []string{"back", "back2"} {
		if b, err := os.ReadFile(filepath.Join(here, name)); err != nil || string(b) != data {
			t.Errorf("%s has other bytes: %v", name, err)
		}
	}
	must(t, log, c.DownloadDir("d", "d", nil, CopyFlags{Preserve: true}))
	must(t, log, c.UploadDir("d", "d2", CopyFlags{Preserve: true}))
	at := Files{FS: vfs.OS(), Dir: dir}
	if x, y := tree(t, &at, "d"), tree(t, &at, "d2"); !equal(x, y) {
		t.Error("the trees differ")
	}
	must(t, log, c.Rename("big2", "big3", false))
	must(t, log, c.Hardlink("big3", "big4"))
	must(t, log, c.Symlink("big3", "s"))
	must(t, log, c.Lsetstat("s", Attr{Flags: AttrTimes, Mtime: 1}))
	if got, err := c.Readlink("s"); err != nil || got != "big3" {
		t.Errorf("readlink gave %q, %v", got, err)
	}
	if got, err := c.Expand("~/d"); err != nil || got == "" {
		t.Errorf("expand gave %q, %v", got, err)
	}
	st, err := c.Statvfs(".")
	must(t, log, err)
	if st.Blocks == 0 || st.Namemax == 0 {
		t.Errorf("statvfs gave %+v", st)
	}
	users, _, err := c.NameIDs([]uint32{0}, []uint32{0})
	must(t, log, err)
	if !slices.Equal(users, []string{"root"}) {
		t.Errorf("users %q", users)
	}
	if log.Len() > 0 {
		t.Errorf("messages: %s", log)
	}
}
