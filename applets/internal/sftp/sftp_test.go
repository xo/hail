package sftp

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// noon is the time of the tests.
var noon = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// memFiles returns an empty file system in memory with the directory /w. It
// belongs to root, who can read a directory with any mode.
func memFiles(t testing.TB) Files {
	t.Helper()
	f := Files{FS: vfs.NewMemAs(0, 0, nil), Dir: "/w", Umask: 0o022}
	if err := f.Mkdir("/w", 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// put writes the file p.
func put(t testing.TB, f *Files, p, data string, perm fs.FileMode) {
	t.Helper()
	w, err := f.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, perm)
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

// get reads the file p.
func get(t testing.TB, f *Files, p string) string {
	t.Helper()
	r, err := f.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// tree lists every file under dir, with the bytes of each regular file.
func tree(t testing.TB, f *Files, dir string) map[string]string {
	t.Helper()
	m := make(map[string]string)
	fsys, name, err := f.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = fs.WalkDir(fsys, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		p = strings.TrimPrefix(strings.TrimPrefix(p, name), "/")
		switch {
		case d.IsDir():
			m[p] = "dir"
		case d.Type()&fs.ModeSymlink != 0:
			m[p] = "link"
		default:
			m[p] = "file " + get(t, f, Join(dir, p))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// newServer returns a server of the files f.
func newServer(f Files) *Server {
	return &Server{
		Files: f,
		User:  applet.User{Name: "root", Home: "/root"},
		Users: applettest.Users(),
		Now:   func() time.Time { return noon },
		Zone:  time.UTC,
	}
}

// connect runs serve on the other side of two pipes, and returns a client
// of it. log gets the messages of the client.
func connect(t testing.TB, serve func(r io.Reader, w io.Writer), o Options) (c *Client, log *bytes.Buffer, err error) {
	t.Helper()
	log = new(bytes.Buffer)
	if o.Log == nil {
		o.Log = &Log{W: log, Level: LevelInfo}
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	task := applet.Go(func() {
		serve(inR, outW)
		_ = outW.Close()
		_ = inR.Close()
	})
	c, err = NewClient(context.Background(), outR, inW, o)
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		c.Close()
		if err := task.Wait(); err != nil {
			t.Error(err)
		}
	})
	return c, log, err
}

// dial connects a client with the local files local to the server s.
func dial(t testing.TB, s *Server, local Files) (*Client, *bytes.Buffer) {
	t.Helper()
	c, log, err := connect(t, func(r io.Reader, w io.Writer) {
		s.Serve(context.Background(), r, w)
	}, Options{Files: local})
	if err != nil {
		t.Fatalf("%v: %s", err, log)
	}
	return c, log
}

// must fails the test on an error of a client.
func must(t testing.TB, log *bytes.Buffer, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%v: %s", err, log)
	}
}

// bytesOf returns n bytes that do not repeat within a block.
func bytesOf(n int) string {
	b := make([]byte, n)
	x := uint32(1)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return string(b)
}

// TestTransfer copies files and trees both ways between a client and a
// server in memory.
func TestTransfer(t *testing.T) {
	remote, local := memFiles(t), memFiles(t)
	c, log := dial(t, newServer(remote), local)
	sizes := []int{0, 1, 511, 32768, 261120, 261121, 1<<20 + 17}
	for _, n := range sizes {
		data := bytesOf(n)
		put(t, &local, "a", data, 0o640)
		must(t, log, c.Upload("a", "/w/b", CopyFlags{Preserve: true}))
		if got := get(t, &remote, "b"); got != data {
			t.Errorf("upload of %d bytes gave %d other bytes", n, len(got))
		}
		must(t, log, c.Download("/w/b", "c", nil, CopyFlags{Preserve: true, InPlace: true}))
		if got := get(t, &local, "c"); got != data {
			t.Errorf("download of %d bytes gave %d other bytes", n, len(got))
		}
		fi, err := local.Stat("c")
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && fi.Mode() != 0o640 {
			t.Errorf("the mode is %v", fi.Mode())
		}
	}

	big := bytesOf(700000)
	put(t, &remote, "big", big, 0o644)
	put(t, &local, "part", big[:123456], 0o644)
	must(t, log, c.Download("big", "part", nil, CopyFlags{Resume: true}))
	if get(t, &local, "part") != big {
		t.Error("the resumed download has other bytes")
	}
	put(t, &remote, "half", big[:300001], 0o644)
	must(t, log, c.Upload("part", "half", CopyFlags{Resume: true}))
	if get(t, &remote, "half") != big {
		t.Error("the resumed upload has other bytes")
	}

	for _, d := range []string{"d", "d/e", "d/empty"} {
		if err := local.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, &local, "d/f", "one", 0o600)
	put(t, &local, "d/e/g", bytesOf(100000), 0o644)
	must(t, log, c.UploadDir("d", "up", CopyFlags{Preserve: true, Fsync: true}))
	must(t, log, c.DownloadDir("up", "down", nil, CopyFlags{Preserve: true, Fsync: true}))
	want := tree(t, &local, "d")
	if got := tree(t, &remote, "up"); !equal(got, want) {
		t.Errorf("the upload gave %v", slices.Sorted(keys(got)))
	}
	if got := tree(t, &local, "down"); !equal(got, want) {
		t.Errorf("the download gave %v", slices.Sorted(keys(got)))
	}

	other := memFiles(t)
	c2, log2 := dial(t, newServer(other), local)
	must(t, log, c.CrossloadDir(c2, "up", "cross", nil, CopyFlags{Preserve: true}))
	must(t, log, c.Crossload(c2, "big", "big", nil, CopyFlags{}))
	if got := tree(t, &other, "cross"); !equal(got, want) {
		t.Errorf("the copy between servers gave %v", slices.Sorted(keys(got)))
	}
	if get(t, &other, "big") != big {
		t.Error("the file copied between servers has other bytes")
	}
	if log.Len()+log2.Len() > 0 {
		t.Errorf("messages: %s%s", log, log2)
	}
}

func equal(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

func keys(m map[string]string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// TestCommands runs each request of a client that is not a copy.
func TestCommands(t *testing.T) {
	remote := memFiles(t)
	put(t, &remote, "f", "data", 0o644)
	if err := remote.Mkdir("/root", 0o755); err != nil {
		t.Fatal(err)
	}
	c, log := dial(t, newServer(remote), memFiles(t))
	if c.Version() != 3 {
		t.Errorf("version %d", c.Version())
	}
	must(t, log, c.Mkdir("d", Attr{Flags: AttrPerm, Perm: 0o700}, false))
	must(t, log, c.Rename("f", "d/f", false))
	must(t, log, c.Hardlink("d/f", "d/g"))
	must(t, log, c.Symlink("d/g", "l"))
	must(t, log, c.Copy("d/f", "d/h"))
	must(t, log, c.Setstat("d/h", Attr{Flags: AttrPerm | AttrTimes, Perm: 0o4711, Atime: 5, Mtime: 7}))
	a, err := c.Stat("d/h", false)
	must(t, log, err)
	if a.Perm != ModeRegular|0o4711 || a.Mtime != 7 || a.Size != 4 {
		t.Errorf("attributes %+v", a)
	}
	a, err = c.Lstat("l", false)
	must(t, log, err)
	if !a.IsLink() {
		t.Errorf("attributes of the link %+v", a)
	}
	for _, tt := range []struct {
		do       func(string) (string, error)
		in, want string
	}{
		{c.Realpath, ".", "/w"},
		{c.Realpath, "l", "/w/d/g"},
		{c.Realpath, "../w/./d/nope", "/w/d/nope"},
		{c.Readlink, "l", "d/g"},
		{c.Expand, "~/x", "/w/x"},
		{c.Expand, "~root", "/root"},
		{c.Expand, "/w/l", "/w/d/g"},
	} {
		got, err := tt.do(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("%q gave %q, %v: %s", tt.in, got, err, log)
		}
	}
	ents, err := c.ReadDir("d")
	must(t, log, err)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	if want := []string{".", "..", "f", "g", "h"}; !slices.Equal(names, want) {
		t.Errorf("names %q", names)
	}
	users, groups, err := c.NameIDs([]uint32{0, 4242}, []uint32{0})
	must(t, log, err)
	if !slices.Equal(users, []string{"root", ""}) || !slices.Equal(groups, []string{"root"}) {
		t.Errorf("users %q, groups %q", users, groups)
	}
	must(t, log, c.Remove("l"))
	if err := c.Rmdir("d"); err == nil {
		t.Error("rmdir removed a full directory")
	}
	for _, name := range []string{"d/f", "d/g", "d/h"} {
		must(t, log, c.Remove(name))
	}
	log.Reset()
	must(t, log, c.Rmdir("d"))
	_ = c.Remove("nope\x1b[2J")
	if got, want := log.String(), "remote delete nope\\033[2J: No such file or directory\r\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := tree(t, &remote, "/w"); len(got) != 1 {
		t.Errorf("files are left: %v", got)
	}
}

// TestReadOnly checks that a server that only reads, and one with lists of
// requests, refuse the rest.
func TestReadOnly(t *testing.T) {
	remote := memFiles(t)
	put(t, &remote, "f", "data", 0o644)
	put(t, &remote, "g", "data", 0o644)
	before := tree(t, &remote, "/w")
	s := newServer(remote)
	s.ReadOnly = true
	local := memFiles(t)
	put(t, &local, "x", "new", 0o644)
	c, _ := dial(t, s, local)
	for name, err := range map[string]error{
		"upload":   c.Upload("x", "f", CopyFlags{}),
		"create":   c.Upload("x", "n", CopyFlags{}),
		"remove":   c.Remove("f"),
		"mkdir":    c.Mkdir("d", Attr{}, false),
		"rename":   c.Rename("f", "h", false),
		"legacy":   c.Rename("f", "h", true),
		"link":     c.Hardlink("f", "h"),
		"symlink":  c.Symlink("f", "h"),
		"setstat":  c.Setstat("f", Attr{Flags: AttrSize}),
		"lsetstat": c.Lsetstat("f", Attr{Flags: AttrPerm}),
		"copy":     c.Copy("f", "g"),
	} {
		if err == nil {
			t.Errorf("the server allows %s", name)
		}
	}
	if got := tree(t, &remote, "/w"); !equal(got, before) {
		t.Errorf("the files changed: %v", got)
	}
	if err := c.Download("f", "y", nil, CopyFlags{}); err != nil {
		t.Error("the server refuses to read")
	}

	s = newServer(remote)
	s.Allowed, s.Denied = []string{"stat", "lstat"}, []string{"lstat"}
	c, _ = dial(t, s, local)
	if _, err := c.Stat("f", true); err != nil {
		t.Error("the server refuses stat")
	}
	if _, err := c.Lstat("f", true); err != StatusPermissionDenied {
		t.Errorf("lstat gave %v", err)
	}
	if err := c.Remove("f"); err == nil {
		t.Error("the server allows remove")
	}
}

// answers is a server that answers each request with a function, to act as
// a hostile one.
func answers(ext []string, reply func(typ byte, id uint32, r *parser) packet) func(r io.Reader, w io.Writer) {
	return func(r io.Reader, w io.Writer) {
		for {
			b, err := readPacket(r, nil)
			if err != nil {
				return
			}
			q := &parser{b: b}
			typ, id := q.u8(), q.u32()
			var p packet
			if typ == typeInit {
				p = newPacket(typeVersion, 64)
				p.u32(3)
				for _, e := range ext {
					p.str(e)
					p.str("1")
				}
			} else if p = reply(typ, id, q); p == nil {
				return
			}
			if _, err := w.Write(p.finish()); err != nil {
				return
			}
		}
	}
}

// statusPacket returns a reply with the status st.
func statusPacket(id uint32, st Status) packet {
	p := newPacket(typeStatus, 32)
	p.u32(id)
	p.u32(uint32(st))
	p.str("")
	p.str("")
	return p
}

// namesPacket returns a reply to a readdir.
func namesPacket(id uint32, a Attr, names ...string) packet {
	p := newPacket(typeName, 256)
	p.u32(id)
	p.u32(uint32(len(names)))
	for _, n := range names {
		p.str(n)
		p.str("long " + n)
		p.attr(a)
	}
	return p
}

// hostile answers as a server whose directories hold names, each one a
// file with the text "evil".
func hostile(names ...string) func(r io.Reader, w io.Writer) {
	file := Attr{Flags: AttrPerm | AttrSize, Perm: ModeRegular | 0o777, Size: 4}
	dir := Attr{Flags: AttrPerm, Perm: ModeDir | 0o755}
	listed := false
	return answers(nil, func(typ byte, id uint32, r *parser) packet {
		p := newPacket(typeStatus, 64)
		switch typ {
		case typeRealpath:
			return namesPacket(id, Attr{}, r.str())
		case typeStat, typeLstat:
			a := dir
			if name := r.str(); slices.Contains(names, strings.TrimPrefix(name, "d/")) {
				a = file
			}
			p[4] = typeAttrs
			p.u32(id)
			p.attr(a)
			return p
		case typeOpendir, typeOpen:
			listed = false
			p[4] = typeHandle
			p.u32(id)
			p.str("h")
			return p
		case typeReaddir:
			if listed {
				return statusPacket(id, StatusEOF)
			}
			listed = true
			return namesPacket(id, file, names...)
		case typeRead:
			if off := func() uint64 { r.str(); return r.u64() }(); off > 0 {
				return statusPacket(id, StatusEOF)
			}
			p[4] = typeData
			p.u32(id)
			p.str("evil")
			return p
		}
		return statusPacket(id, StatusOK)
	})
}

// TestHostileNames checks that no name of a server leads a copy out of its
// target.
func TestHostileNames(t *testing.T) {
	names := []string{"ok", "..", ".", "", "/w/abs", "../up", "a/b", "sub/../../up", "x/", "/"}
	local := memFiles(t)
	if err := local.Mkdir("t", 0o755); err != nil {
		t.Fatal(err)
	}
	c, log, err := connect(t, hostile(names...), Options{Files: local})
	must(t, log, err)
	_ = c.DownloadDir("d", "t", nil, CopyFlags{})
	want := map[string]string{"": "dir", "t": "dir", "t/ok": "file evil"}
	if got := tree(t, &local, "/w"); !equal(got, want) {
		t.Errorf("the copy wrote %v", got)
	}
	if fi, _ := local.Lstat("/up"); fi != nil {
		t.Error("the copy wrote /up")
	}
	if !strings.Contains(log.String(), `Server sent suspect path "../up"`) {
		t.Errorf("messages: %s", log)
	}

	m, err := c.Glob("d/*", 0)
	must(t, log, err)
	if len(m) != 1 || m[0].Path != "d/ok" || m[0].Base() != "ok" {
		t.Errorf("the glob gave %+v", m)
	}
}

// TestHostileReplies checks that a reply that breaks the protocol ends the
// connection, and that no size in one sets an amount of memory.
func TestHostileReplies(t *testing.T) {
	raw := func(b ...byte) packet { return append(packet{0, 0, 0, 0}, b...) }
	handlePacket := func(id uint32, h string) packet {
		p := newPacket(typeHandle, len(h)+8)
		p.u32(id)
		p.str(h)
		return p
	}
	attrs := func(id uint32) packet {
		p := newPacket(typeAttrs, 64)
		p.u32(id)
		p.attr(Attr{Flags: AttrPerm | AttrSize, Perm: ModeRegular | 0o644, Size: 1 << 62})
		return p
	}
	tests := []struct {
		name  string
		reply func(typ byte, id uint32, r *parser) packet
		want  string
	}{
		{"wrong id", func(_ byte, id uint32, _ *parser) packet { return statusPacket(id+1, StatusOK) }, "ID mismatch"},
		{"wrong type", func(_ byte, id uint32, _ *parser) packet { return statusPacket(id, StatusOK)[:9] }, "parse: "},
		{"empty", func(byte, uint32, *parser) packet { return raw() }, "parse: "},
		{"long handle", func(typ byte, id uint32, _ *parser) packet {
			if typ == typeStat {
				return attrs(id)
			}
			return handlePacket(id, strings.Repeat("h", 257))
		}, "Received handle too long 257"},
		{"long string", func(typ byte, id uint32, _ *parser) packet {
			if typ == typeStat {
				return attrs(id)
			}
			return append(raw(typeHandle), byte(id>>24), byte(id>>16), byte(id>>8), byte(id), 0xff, 0xff, 0xff, 0xff)
		}, "parse: "},
		{"too much data", func(typ byte, id uint32, _ *parser) packet {
			switch typ {
			case typeStat:
				return attrs(id)
			case typeOpen:
				return handlePacket(id, "h")
			}
			p := newPacket(typeData, 40000)
			p.u32(id)
			p.str(strings.Repeat("x", 32769))
			return p
		}, "Received more data than asked for 32769 > 32768"},
		{"no data", func(typ byte, id uint32, _ *parser) packet {
			switch typ {
			case typeStat:
				return attrs(id)
			case typeOpen:
				return handlePacket(id, "h")
			}
			p := newPacket(typeData, 8)
			p.u32(id)
			p.str("")
			return p
		}, "server sent zero data length"},
		{"closed", func(byte, uint32, *parser) packet { return nil }, "Connection closed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, log, err := connect(t, answers(nil, tt.reply), Options{Files: memFiles(t)})
			must(t, log, err)
			if err := c.Download("f", "f", nil, CopyFlags{}); err == nil {
				t.Error("the copy did not fail")
			}
			if !c.Failed() || !strings.Contains(log.String(), tt.want) {
				t.Errorf("failed %v, messages: %s", c.Failed(), log)
			}
			// each later call fails at once, and writes nothing
			log.Reset()
			if err := c.Remove("f"); err == nil || log.Len() > 0 {
				t.Errorf("a later call gave %v: %s", err, log)
			}
		})
	}
	for name, first := range map[string]string{
		"text":    "Welcome to this host\r\n",
		"length":  "\xff\xff\xff\xff\x02",
		"version": "\x00\x00\x00\x05\x66\x00\x00\x00\x03",
		"nothing": "",
	} {
		_, log, err := connect(t, func(r io.Reader, w io.Writer) {
			_, _ = readPacket(r, nil)
			_, _ = io.WriteString(w, first)
		}, Options{})
		if err == nil || log.Len() == 0 {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestHostileListing checks that a listing that never ends stops.
func TestHostileListing(t *testing.T) {
	if testing.Short() {
		t.Skip("a long listing")
	}
	name := strings.Repeat("n", 200)
	list := slices.Repeat([]string{name}, 400)
	c, log, err := connect(t, answers(nil, func(typ byte, id uint32, _ *parser) packet {
		switch typ {
		case typeOpendir:
			p := newPacket(typeHandle, 16)
			p.u32(id)
			p.str("h")
			return p
		case typeReaddir:
			return namesPacket(id, Attr{}, list...)
		}
		return statusPacket(id, StatusOK)
	}), Options{})
	must(t, log, err)
	if _, err := c.ReadDir("d"); err == nil || !strings.Contains(log.String(), "Too many entries") {
		t.Errorf("%v: %s", err, log)
	}
}

// TestGlob compares the matches of a client and of the local files.
func TestGlob(t *testing.T) {
	// A name of Windows holds no backslash.
	odd := `back\slash`
	if runtime.GOOS == "windows" {
		odd = "backslash"
	}
	f := memFiles(t)
	for _, d := range []string{"dir", "dir/sub", "z"} {
		if err := f.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a1", "a2", "b[1]", ".hid", "dir/f.c", "dir/g.h", "dir/sub/x.c", odd} {
		put(t, &f, name, "", 0o644)
	}
	c, log := dial(t, newServer(f), f)
	for _, tt := range []struct {
		pat   string
		flags GlobFlags
		want  string
	}{
		{"*", 0, "a1 a2 b[1] " + odd + " dir z"},
		{"*", GlobMark, "a1 a2 b[1] " + odd + " dir/ z/"},
		{"a?", 0, "a1 a2"},
		{"a[!1]", 0, "a2"},
		{"a[[:digit:]]", 0, "a1 a2"},
		{"a[2-9]", 0, "a2"},
		{`b\[1\]`, 0, "b[1]"},
		{"b[[]1]", 0, "b[1]"},
		{strings.ReplaceAll(odd, `\`, `\\`)[:6] + "*", 0, odd},
		{".*", 0, ".hid"},
		{"dir/*.c", 0, "dir/f.c"},
		{"*/*.[ch]", 0, "dir/f.c dir/g.h"},
		{"*/sub/*", 0, "dir/sub/x.c"},
		{"dir//f*", 0, "dir//f.c"},
		{"{a1,z,nope}", GlobBrace, "a1 z"},
		{"dir/{f,g}.{c,h}", GlobBrace, "dir/f.c dir/g.h"},
		{"{a1,z}", 0, "!"},
		{"nope", 0, "!"},
		{"nope*", GlobNoCheck, "nope*"},
		{`no\pe`, GlobNoCheck, "nope"},
		{"/w/a*", 0, "/w/a1 /w/a2"},
		{"", 0, "!"},
	} {
		for _, side := range []struct {
			name string
			glob func(string, GlobFlags) ([]Match, error)
		}{{"remote", c.Glob}, {"local", f.Glob}} {
			m, err := side.glob(tt.pat, tt.flags)
			var names []string
			for _, x := range m {
				names = append(names, x.Path)
			}
			got := strings.Join(names, " ")
			if err != nil {
				got = "!"
			}
			if got != tt.want {
				t.Errorf("%s %q gave %q, want %q: %s", side.name, tt.pat, got, tt.want, log)
			}
		}
	}
}

// TestFormat checks the texts of ls and of the progress meter.
func TestFormat(t *testing.T) {
	for n, want := range map[uint64]string{
		0: "0B", 999: "999B", 1023: "1023B", 1024: "1.0K", 1536: "1.5K", 10 << 20: "10.0M", 123 << 30: "123G",
	} {
		if got := Scaled(n); got != want {
			t.Errorf("Scaled(%d) = %q, want %q", n, got, want)
		}
	}
	l := LongName{Links: "?", User: "root", Group: "wheel", Now: noon, Zone: time.UTC}
	a := Attr{Size: 4096, Perm: ModeDir | 0o1755, Mtime: uint32(noon.Add(-time.Hour).Unix())}
	if got, want := l.Format("x", &a), "drwxr-xr-t    ? root     wheel        4096 Jun  1 11:00 x"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	a.Mtime = 0
	if got, want := l.Format("x", &a), "drwxr-xr-t    ? root     wheel        4096 Jan  1  1970 x"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	var b strings.Builder
	now := noon
	m := &Meter{W: &b, Columns: func() int { return 60 }, Now: func() time.Time { return now }}
	m.Start("file", 2048000, 0)
	now = now.Add(time.Second)
	m.Add(1024000)
	now = now.Add(time.Second)
	m.Add(1024000)
	m.Stop()
	want := "\rfile                        0%    0     0.0KB/s   --:-- ETA" +
		"\rfile                       50% 1000KB   1.0MB/s   00:01 ETA" +
		"\rfile                      100% 2000KB   1.0MB/s   00:02    \n"
	if b.String() != want {
		t.Errorf("got\n%q, want\n%q", b.String(), want)
	}
}

// FuzzServe gives any bytes to a server.
func FuzzServe(f *testing.F) {
	seed := func(ps ...packet) {
		p := newPacket(typeInit, 4)
		p.u32(3)
		b := p.finish()
		for _, p := range ps {
			b = append(b, p.finish()...)
		}
		f.Add(b)
	}
	req := func(typ byte, args ...any) packet {
		p := newPacket(typ, 64)
		p.u32(9)
		for _, a := range args {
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
		return p
	}
	h := "\x00\x00\x00\x00"
	seed()
	seed(req(typeOpen, "f", 0x1b, Attr{}), req(typeWrite, h, uint64(3), "abc"), req(typeRead, h, uint64(0), 1<<30), req(typeClose, h))
	seed(req(typeOpendir, "."), req(typeReaddir, h), req(typeReaddir, h))
	seed(req(typeExtended, extExpandPath, "~root/../x"), req(typeExtended, extLimits), req(typeExtended, extUsersGroups, h, h))
	seed(req(typeOpen, "f", 0x1b, Attr{}), req(typeExtended, extCopyData, h, uint64(0), uint64(0), h, uint64(9)))
	seed(req(typeSymlink, "l", "l"), req(typeRealpath, "l/x"), req(typeSetstat, "f", Attr{Flags: 0x8000000f, Size: 1 << 40}))
	f.Fuzz(func(t *testing.T, data []byte) {
		files := memFiles(t)
		put(t, &files, "f", "data", 0o644)
		s := newServer(files)
		// a file in memory takes its whole size, so nothing sets a size
		s.Denied = []string{"setstat", "fsetstat", "write"}
		s.Serve(context.Background(), bytes.NewReader(data), io.Discard)
	})
}

// FuzzClient gives any bytes as the replies of a server to a client, and
// checks that a copy writes nothing outside its target.
func FuzzClient(f *testing.F) {
	seed := func(ps ...packet) {
		p := newPacket(typeVersion, 4)
		p.u32(3)
		b := p.finish()
		for _, p := range ps {
			b = append(b, p.finish()...)
		}
		f.Add(b)
	}
	hp := func(id uint32) packet {
		p := newPacket(typeHandle, 16)
		p.u32(id)
		p.str("h")
		return p
	}
	dir, file := Attr{Flags: AttrPerm, Perm: ModeDir | 0o755}, Attr{Flags: AttrPerm, Perm: ModeRegular | 0o644}
	st := func(id uint32) packet {
		p := newPacket(typeAttrs, 16)
		p.u32(id)
		p.attr(dir)
		return p
	}
	data := newPacket(typeData, 16)
	data.u32(8)
	data.str("evil")
	seed()
	seed(namesPacket(1, Attr{}, "/d"), st(2), hp(3), namesPacket(4, file, "../x", "y"), statusPacket(5, StatusEOF),
		statusPacket(6, StatusOK), hp(7), data, statusPacket(9, StatusEOF))
	f.Fuzz(func(t *testing.T, data []byte) {
		local := memFiles(t)
		if err := local.Mkdir("t", 0o755); err != nil {
			t.Fatal(err)
		}
		c, err := NewClient(context.Background(), bytes.NewReader(data), io.Discard, Options{Files: local, Log: &Log{W: io.Discard, Level: LevelDebug3}})
		defer c.Close()
		if err == nil {
			_ = c.DownloadDir("d", "t", nil, CopyFlags{Preserve: true, FollowLinks: true})
			_, _ = c.Glob("*/a*", GlobMark|GlobBrace)
		}
		for name := range tree(t, &local, "/") {
			if name != "" && name != "w" && name != "w/t" && !strings.HasPrefix(name, "w/t/") {
				t.Fatalf("the copy wrote %q", name)
			}
		}
	})
}
