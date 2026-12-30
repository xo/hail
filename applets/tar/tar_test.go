package tar

import (
	stdtar "archive/tar"
	"bytes"
	"context"
	"io"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/lzo"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of tar and compares the answers with GNU tar.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tar)
}

// tarRun runs tar in the folder /w of mem, with TZ=UTC0, and returns its
// output and its status.
func tarRun(mem *vfs.Mem, args ...string) (string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"tar"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ([]string{"TZ=UTC0"}),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: "tar",
	}
	inv.Host.Users = applettest.Users()
	res := Tar.Run(context.Background(), inv)
	return stdout.String() + stderr.String(), res.Status
}

// newTree returns a memory file system with the folder w, which holds
// d/a, a hard link h to d/a, and a symbolic link l to d/a, each with the
// time old. The YAML cases cannot hold hard links or times.
func newTree(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{{Path: "d", Dir: true}, {Path: "d/a", Data: "a\n"}, {Path: "l", Link: "d/a"}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	if err := mem.Link("w/d/a", "w/h"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"w/d/a", "w/d"} {
		if err := mem.Chtimes(p, old(), old(), true); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// old is the time of the files of newTree.
func old() time.Time {
	return time.Date(2000, 1, 2, 3, 4, 5, 0, time.UTC)
}

// TestLinks checks that tar stores a second name of a file as a hard
// link, and extracts it as one, with the times of the archive.
func TestLinks(t *testing.T) {
	mem := newTree(t)
	if out, status := tarRun(mem, "-cf", "a.tar", "--owner=0", "--group=0", "d", "h", "l"); out != "" || status != 0 {
		t.Fatalf("-c: %q, %d", out, status)
	}
	want := "drwxr-xr-x root/root         0 2000-01-02 03:04 d/\n" +
		"-rw-r--r-- root/root         2 2000-01-02 03:04 d/a\n" +
		"hrw-r--r-- root/root         0 2000-01-02 03:04 h link to d/a\n"
	if out, status := tarRun(mem, "-tvf", "a.tar", "d", "h"); out != want || status != 0 {
		t.Errorf("-tv: %q, %d, want %q", out, status, want)
	}
	if err := mem.Mkdir("w/x", 0o755); err != nil {
		t.Fatal(err)
	}
	if out, status := tarRun(mem, "-xf", "a.tar", "-C", "x"); out != "" || status != 0 {
		t.Fatalf("-x: %q, %d", out, status)
	}
	a, _ := fs.Stat(mem, "w/x/d/a")
	h, _ := fs.Stat(mem, "w/x/h")
	sa, ok1 := vfs.StatOf(a)
	sh, ok2 := vfs.StatOf(h)
	if !ok1 || !ok2 || sa.Ino != sh.Ino {
		t.Error("x/d/a and x/h are not one file")
	}
	d, _ := fs.Stat(mem, "w/x/d")
	if !a.ModTime().Equal(old()) || !d.ModTime().Equal(old()) {
		t.Errorf("times: x/d/a %v, x/d %v", a.ModTime(), d.ModTime())
	}
	if target, err := fs.ReadLink(mem, "w/x/l"); err != nil || target != "d/a" {
		t.Errorf("x/l: %q, %v", target, err)
	}
}

// TestGzip checks that an archive that tar compressed with gzip lists
// with -z and without it.
func TestGzip(t *testing.T) {
	mem := newTree(t)
	if out, status := tarRun(mem, "-czf", "a.tgz", "d"); out != "" || status != 0 {
		t.Fatalf("-cz: %q, %d", out, status)
	}
	for _, flag := range []string{"-tzf", "-tf", "-taf"} {
		if out, status := tarRun(mem, flag, "a.tgz"); out != "d/\nd/a\n" || status != 0 {
			t.Errorf("%s: %q, %d", flag, out, status)
		}
	}
	if out, status := tarRun(mem, "-caf", "a.tar.gz", "d"); out != "" || status != 0 {
		t.Fatalf("-ca: %q, %d", out, status)
	}
	b, _ := fs.ReadFile(mem, "w/a.tar.gz")
	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		t.Errorf("-ca wrote no gzip file: % x", b[:min(len(b), 4)])
	}
}

// TestLzop checks that an archive that tar compressed with lzop lists with
// --lzop and without it, and which command lines tar refuses.
func TestLzop(t *testing.T) {
	mem := newTree(t)
	for _, args := range [][]string{{"--lzop", "-cf", "a.x", "d"}, {"-caf", "a.tar.lzo", "d"}, {"-cf", "b", "d"}} {
		if out, status := tarRun(mem, args...); out != "" || status != 0 {
			t.Fatalf("%q: %q, %d", args, out, status)
		}
	}
	for _, name := range []string{"a.x", "a.tar.lzo"} {
		if b, _ := fs.ReadFile(mem, "w/"+name); !bytes.HasPrefix(b, []byte(lzo.Magic)) {
			t.Errorf("%s is no lzop file: %q", name, b[:min(len(b), 9)])
		}
	}
	for _, test := range []struct {
		args, want string
		status     int
	}{
		{"--lzop -tf a.x", "d/\nd/a\n", 0},
		{"-tf a.x", "d/\nd/a\n", 0},
		{"-taf a.tar.lzo", "d/\nd/a\n", 0},
		{"--lzop -tf b", "lzop: <stdin>: not a lzop file\ntar: Child returned status 1\ntar: Error is not recoverable: exiting now\n", 2},
		{"-rf a.x d", "tar: Cannot update compressed archives\ntar: Error is not recoverable: exiting now\n", 2},
		{"--lzop -rf b d", "tar: Cannot update compressed archives\n", 2},
		{"--lzop -ztf a.x", "tar: Conflicting compression options\n", 2},
	} {
		if out, status := tarRun(mem, strings.Fields(test.args)...); !strings.HasPrefix(out, test.want) || status != test.status {
			t.Errorf("%s: %q, %d, want %q, %d", test.args, out, status, test.want, test.status)
		}
	}
}

// TestArchiveEnd checks a member whose size is below zero or past the end of
// the file. The size must not move the position back, or out of the file.
func TestArchiveEnd(t *testing.T) {
	for _, size := range []string{"\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff", "\x80\x00\x00\x00\x7f\xff\xff\xff\xff\xff\xff\xff", "\x80\x00\x00\x00\x80\x00\x00\x00\x00\x00\x00\x00", "77777777777"} {
		b := bytes.Repeat([]byte("x"), 3*blockSize)
		copy(b[124:136], size)
		if got := archiveEnd(b); !bytes.Equal(got, b) {
			t.Errorf("size %q: %d bytes, want %d", size, len(got), len(b))
		}
	}
}

// TestUpdate checks that -u appends only the files that are newer than
// their copy in the archive.
func TestUpdate(t *testing.T) {
	mem := newTree(t)
	if out, status := tarRun(mem, "-cf", "a.tar", "d/a"); out != "" || status != 0 {
		t.Fatalf("-c: %q, %d", out, status)
	}
	if out, status := tarRun(mem, "-uvf", "a.tar", "d/a"); out != "" || status != 0 {
		t.Errorf("-u of the same file: %q, %d", out, status)
	}
	newer := old().Add(time.Hour)
	if err := mem.Chtimes("w/d/a", newer, newer, true); err != nil {
		t.Fatal(err)
	}
	if out, status := tarRun(mem, "-uvf", "a.tar", "d/a"); out != "d/a\n" || status != 0 {
		t.Errorf("-u of a newer file: %q, %d", out, status)
	}
	if out, status := tarRun(mem, "-tf", "a.tar"); out != "d/a\nd/a\n" || status != 0 {
		t.Errorf("-t: %q, %d", out, status)
	}
}

// TestTouch checks that -m gives the files the time of the extraction.
func TestTouch(t *testing.T) {
	mem := newTree(t)
	if out, status := tarRun(mem, "-cf", "a.tar", "d"); out != "" || status != 0 {
		t.Fatalf("-c: %q, %d", out, status)
	}
	if err := mem.Mkdir("w/x", 0o755); err != nil {
		t.Fatal(err)
	}
	if out, status := tarRun(mem, "-xmf", "a.tar", "-C", "x"); out != "" || status != 0 {
		t.Fatalf("-xm: %q, %d", out, status)
	}
	if a, _ := fs.Stat(mem, "w/x/d/a"); a.ModTime().Equal(old()) {
		t.Error("-m kept the time of the archive")
	}
}

// TestUnknownOwner checks that a name of --owner or --group that names no
// user or group goes into the archive with the ID of the file, as GNU tar
// does. The ID of the file differs between hosts, so no YAML case can
// hold it.
func TestUnknownOwner(t *testing.T) {
	mem := vfs.NewMemAs(1000, 1001, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "a", Data: "a\n"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	args := []string{"-cf", "a.tar", "--owner=nosuchuser", "--group=nosuchgroup", "--mtime=@0", "a"}
	if out, status := tarRun(mem, args...); out != "" || status != 0 {
		t.Fatalf("-c: %q, %d", out, status)
	}
	b, err := fs.ReadFile(mem, "w/a.tar")
	if err != nil || len(b) < 512 {
		t.Fatalf("a.tar: %d bytes, %v", len(b), err)
	}
	for _, f := range []struct {
		name   string
		off, n int
		want   string
	}{
		{"uid", 108, 8, "0001750"},
		{"gid", 116, 8, "0001751"},
		{"uname", 265, 32, "nosuchuser"},
		{"gname", 297, 32, "nosuchgroup"},
	} {
		if got := strings.TrimRight(string(b[f.off:f.off+f.n]), "\x00"); got != f.want {
			t.Errorf("%s = %q, want %q", f.name, got, f.want)
		}
	}
}

// rootUsers is the database of the tests with root as the user who runs
// the applet.
type rootUsers struct {
	applet.Users
}

func (rootUsers) IDs() (applet.IDs, error) {
	return applet.IDs{}, nil
}

// TestExtractAsRoot extracts files with the bits setuid, setgid and sticky
// as root and as another user. GNU tar 1.35 gave the same modes on
// 2026-12-25, with the umask 022. debootstrap found that the applet left
// /tmp without its sticky bit.
func TestExtractAsRoot(t *testing.T) {
	var buf bytes.Buffer
	tw := stdtar.NewWriter(&buf)
	for _, h := range []*stdtar.Header{
		{Name: "tmp/", Typeflag: stdtar.TypeDir, Mode: 0o1777, Uid: 7, Gid: 8},
		{Name: "shared/", Typeflag: stdtar.TypeDir, Mode: 0o2775},
		{Name: "su", Typeflag: stdtar.TypeReg, Mode: 0o4775, Uid: 7, Gid: 8},
		{Name: "link", Typeflag: stdtar.TypeSymlink, Linkname: "su", Mode: 0o777, Uid: 7, Gid: 8},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args              string
		root              bool
		tmp, shared, file uint32
		uid               int
	}{
		{"-xf", true, 0o1777, 0o2775, 0o4775, 7},
		{"--no-same-permissions -xf", true, 0o755, 0o755, 0o755, 7},
		{"--no-same-owner -xf", true, 0o1777, 0o2775, 0o4775, 0},
		{"-xf", false, 0o755, 0o755, 0o755, 0},
		{"-xpf", false, 0o1777, 0o2775, 0o4775, 0},
	} {
		mem := vfs.NewMemAs(0, 0, nil)
		if err := mem.Mkdir("w", 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := vfs.OpenFile(mem, "w/a.tar", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(buf.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		inv := &applet.Invocation{
			Args:  append(append([]string{"tar"}, strings.Fields(test.args)...), "a.tar"),
			Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
			FS: mem, Dir: "/w", Umask: 0o022, Host: applet.SystemHost(), Applet: "tar",
		}
		inv.Host.Users = applettest.Users()
		if test.root {
			inv.Host.Users = rootUsers{inv.Host.Users}
		} else if ids, err := inv.Host.Users.IDs(); err == nil && ids.EUID == 0 {
			continue
		}
		if res := Tar.Run(context.Background(), inv); res.Status != 0 {
			t.Errorf("%s, root %t: status %d", test.args, test.root, res.Status)
		}
		for name, want := range map[string]uint32{"tmp": test.tmp, "shared": test.shared, "su": test.file} {
			fi, err := fs.Lstat(mem, "w/"+name)
			if err != nil {
				t.Fatal(err)
			}
			if got := mode.FromFileMode(fi.Mode()); got != want {
				t.Errorf("%s, root %t: %s has the mode %o, want %o", test.args, test.root, name, got, want)
			}
		}
		for _, name := range []string{"tmp", "su", "link"} {
			fi, err := fs.Lstat(mem, "w/"+name)
			if err != nil {
				t.Fatal(err)
			}
			if st, ok := vfs.StatOf(fi); test.uid != 0 && (!ok || st.UID != 7 || st.GID != 8) {
				t.Errorf("%s, root %t: %s belongs to %+v, want 7 and 8", test.args, test.root, name, st)
			}
		}
	}
}

// TestExtractInside extracts archives whose members take each other's place,
// and checks that a symbolic link never leads tar out of the folder. A tar
// before v0.2.1 gave the mode of a folder to the file that a link of the
// same name points to. GNU tar 1.35 leaves the same files, except where a
// comment says so.
func TestExtractInside(t *testing.T) {
	type entry struct {
		name string
		typ  byte
		mode int64
		link string
	}
	const (
		file    = stdtar.TypeReg
		dir     = stdtar.TypeDir
		symlink = stdtar.TypeSymlink
		hard    = stdtar.TypeLink
	)
	for _, test := range []struct {
		name    string
		entries []entry
		// old is a symbolic link w/x that is there before.
		old  string
		want string
	}{
		{"link, folder", []entry{{"x", symlink, 0o777, "../secret"}, {"x/", dir, 0o777, ""}}, "", "x drwxrwxrwx"},
		{"folder, link", []entry{{"x/", dir, 0o777, ""}, {"x", symlink, 0o777, "../secret"}}, "", "x -> ../secret"},
		{"file, folder", []entry{{"x", file, 0o644, ""}, {"x/", dir, 0o755, ""}}, "", "x drwxr-xr-x"},
		{"link, folder without a slash", []entry{{"x", symlink, 0o777, "../secret"}, {"./x", dir, 0o777, ""}}, "", "x drwxrwxrwx"},
		{"link, file", []entry{{"x", symlink, 0o777, "../secret"}, {"x", file, 0o644, ""}}, "", "x -rw-r--r--"},
		{"two links", []entry{{"x", symlink, 0o777, "../out"}, {"x", symlink, 0o777, "../secret"}}, "", "x -> ../out"},
		{"hard link to a link", []entry{{"x", symlink, 0o777, "../secret"}, {"y", hard, 0, "x"}}, "", "x -> ../secret, y -> ../secret"},
		{"old link to a file", []entry{{"x/", dir, 0o777, ""}}, "../secret", "x drwxrwxrwx"},
		{"old link to a folder", []entry{{"x/", dir, 0o777, ""}}, "../out", "x drwxrwxrwx"},
		{"closed folder", []entry{{"x/", dir, 0o555, ""}, {"x/f", file, 0o644, ""}}, "", "x dr-xr-xr-x, x/f -rw-r--r--"},
	} {
		for _, root := range []bool{false, true} {
			var buf bytes.Buffer
			tw := stdtar.NewWriter(&buf)
			for _, e := range test.entries {
				if err := tw.WriteHeader(&stdtar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link}); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			mem := vfs.NewMemAs(1000, 1000, nil)
			if root {
				mem = vfs.NewMemAs(0, 0, nil)
			}
			for _, err := range []error{mem.Mkdir("w", 0o755), mem.Mkdir("out", 0o700)} {
				if err != nil {
					t.Fatal(err)
				}
			}
			f, err := vfs.OpenFile(mem, "secret", vfs.O_WRONLY|vfs.O_CREATE, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if test.old != "" {
				if err := vfs.Symlink(mem, test.old, "w/x"); err != nil {
					t.Fatal(err)
				}
			}
			var stderr bytes.Buffer
			inv := &applet.Invocation{
				Args: []string{"tar", "-xpf", "-"}, Stdin: &buf, Stdout: io.Discard, Stderr: &stderr,
				FS: mem, Dir: "/w", Umask: 0o022, Host: applet.SystemHost(), Applet: "tar",
			}
			inv.Host.Users = applettest.Users()
			if root {
				inv.Host.Users = rootUsers{inv.Host.Users}
			}
			if res := Tar.Run(context.Background(), inv); res.Status != 0 {
				t.Errorf("%s, root %t: status %d, %s", test.name, root, res.Status, stderr.String())
			}
			var got []string
			if err := fs.WalkDir(mem, "w", func(name string, d fs.DirEntry, err error) error {
				if err != nil || name == "w" {
					return err
				}
				fi, err := d.Info()
				if err != nil {
					return err
				}
				s := strings.TrimPrefix(name, "w/") + " " + fi.Mode().String()
				if fi.Mode()&fs.ModeSymlink != 0 {
					to, err := fs.ReadLink(mem, name)
					if err != nil {
						return err
					}
					s = strings.TrimPrefix(name, "w/") + " -> " + to
				}
				got = append(got, s)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if s := strings.Join(got, ", "); s != test.want {
				t.Errorf("%s, root %t: %s, want %s", test.name, root, s, test.want)
			}
			for name, want := range map[string]fs.FileMode{"secret": 0o600, "out": 0o700} {
				if fi, err := fs.Stat(mem, name); err != nil || fi.Mode().Perm() != want {
					t.Errorf("%s, root %t: %s has the mode %v, %v", test.name, root, name, fi.Mode(), err)
				}
			}
		}
	}
}

// TestExtractOptionsInside extracts archives that try to leave the folder with
// each option for a file that is there before, and checks that nothing outside
// changes.
func TestExtractOptionsInside(t *testing.T) {
	const (
		file    = stdtar.TypeReg
		dir     = stdtar.TypeDir
		symlink = stdtar.TypeSymlink
		hard    = stdtar.TypeLink
	)
	archives := map[string][]stdtar.Header{
		"through a link to a folder": {{Name: "x", Typeflag: symlink, Linkname: "../out"}, {Name: "x/new", Typeflag: file, Size: 4}},
		"through a link to a file":   {{Name: "x", Typeflag: symlink, Linkname: "../secret"}, {Name: "x", Typeflag: file, Size: 4}},
		"through the first link":     {{Name: "x", Typeflag: symlink, Linkname: "../out"}, {Name: "x", Typeflag: symlink, Linkname: "../secret"}, {Name: "x/new", Typeflag: file, Size: 4}},
		"through a hard link":        {{Name: "x", Typeflag: symlink, Linkname: "../secret"}, {Name: "y", Typeflag: hard, Linkname: "x"}, {Name: "y", Typeflag: file, Size: 4}},
		"through a folder":           {{Name: "x", Typeflag: symlink, Linkname: "../out"}, {Name: "x/", Typeflag: dir, Mode: 0o777}, {Name: "x/new", Typeflag: file, Size: 4}},
		"with ..":                    {{Name: "../secret", Typeflag: file, Size: 4}},
		"over an old link":           {{Name: "old", Typeflag: file, Size: 4}},
	}
	for name, headers := range archives {
		for _, option := range []string{"--overwrite", "--unlink-first", "--keep-old-files", "--skip-old-files"} {
			for _, uid := range []int{0, 1000} {
				var buf bytes.Buffer
				tw := stdtar.NewWriter(&buf)
				for _, h := range headers {
					h.Mode |= 0o644
					if err := tw.WriteHeader(&h); err != nil {
						t.Fatal(err)
					}
					if h.Size > 0 {
						if _, err := tw.Write([]byte("evil")); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := tw.Close(); err != nil {
					t.Fatal(err)
				}
				mem := vfs.NewMemAs(uid, uid, nil)
				for _, err := range []error{mem.Mkdir("w", 0o755), mem.Mkdir("out", 0o700), vfs.Symlink(mem, "../secret", "w/old")} {
					if err != nil {
						t.Fatal(err)
					}
				}
				f, err := vfs.OpenFile(mem, "secret", vfs.O_WRONLY|vfs.O_CREATE, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.Write([]byte("good")); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				inv := &applet.Invocation{
					Args: []string{"tar", "-xf", "-", option}, Stdin: &buf, Stdout: io.Discard, Stderr: io.Discard,
					FS: mem, Dir: "/w", Umask: 0o022, Host: applet.SystemHost(), Applet: "tar",
				}
				Tar.Run(context.Background(), inv)
				secret, err := fs.ReadFile(mem, "secret")
				if err != nil || string(secret) != "good" {
					t.Errorf("%s, %s, user %d: the file outside holds %q, %v", name, option, uid, secret, err)
				}
				if list, err := fs.ReadDir(mem, "out"); err != nil || len(list) > 0 {
					t.Errorf("%s, %s, user %d: the folder outside holds %v, %v", name, option, uid, list, err)
				}
			}
		}
	}
}
