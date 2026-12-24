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

// TestExtractInside extracts archives whose members take each other's place,
// and makes sure that a symbolic link never leads tar out of the folder. A
// tar before v0.2.1 gave the mode of a folder to the file that a link of the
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
	)
	for _, test := range []struct {
		name    string
		entries []entry
		// old is a symbolic link w/x that is there before.
		old  string
		want string
	}{
		{"link, folder", []entry{{"x", symlink, 0o777, "../secret"}, {"x/", dir, 0o777, ""}}, "", "x drwxrwxrwx"},
		{"file, folder", []entry{{"x", file, 0o644, ""}, {"x/", dir, 0o755, ""}}, "", "x drwxr-xr-x"},
		{"link, folder without a slash", []entry{{"x", symlink, 0o777, "../secret"}, {"./x", dir, 0o777, ""}}, "", "x drwxrwxrwx"},
		{"link, file", []entry{{"x", symlink, 0o777, "../secret"}, {"x", file, 0o644, ""}}, "", "x -rw-r--r--"},
		// GNU tar keeps the first of two links.
		{"two links", []entry{{"x", symlink, 0o777, "../out"}, {"x", symlink, 0o777, "../secret"}}, "", "x -> ../secret"},
		{"old link to a file", []entry{{"x/", dir, 0o777, ""}}, "../secret", "x drwxrwxrwx"},
		{"old link to a folder", []entry{{"x/", dir, 0o777, ""}}, "../out", "x drwxrwxrwx"},
	} {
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
		if res := Tar.Run(context.Background(), inv); res.Status != 0 {
			t.Errorf("%s: status %d, %s", test.name, res.Status, stderr.String())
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
			t.Errorf("%s: %s, want %s", test.name, s, test.want)
		}
		for name, want := range map[string]fs.FileMode{"secret": 0o600, "out": 0o700} {
			if fi, err := fs.Stat(mem, name); err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: %s has the mode %v, %v", test.name, name, fi.Mode(), err)
			}
		}
	}
}
