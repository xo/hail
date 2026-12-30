package hardlink

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of hardlink and compares the answers with hardlink of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Hardlink)
}

// call runs hardlink with the arguments args in the file system fsys.
func call(t *testing.T, ns vfs.Namespace, dir string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errs bytes.Buffer
	res := Hardlink.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"hardlink"}, args...), Applet: "hardlink",
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: ns, Dir: vfs.HostMSYS().Shell(dir), Env: append(applet.Environ{"LC_ALL=C"}, applettest.NumericEnv(ns)...), Umask: 0o22, Host: applet.SystemHost(),
	})
	return out.String(), errs.String(), res.Status
}

// folder makes the files of tree, a list of a name and its data, in a new folder
// of the system. Each file has another time of its last change, and the first one
// is the oldest.
func folder(t *testing.T, tree ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(tree); i += 2 {
		p := filepath.Join(dir, tree[i])
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(tree[i+1]), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2020, 1, 1, 0, 0, i, 0, time.UTC)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.ToSlash(dir)
}

// groups returns the names under dir that are names of one file, such as
// "a=b c", and checks that no temporary name is left.
func groups(t *testing.T, dir string) string {
	t.Helper()
	type entry struct {
		name string
		info fs.FileInfo
	}
	var list []entry
	err := filepath.Walk(dir, func(p string, info fs.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if strings.Contains(rel, ".hardlink-") {
			t.Errorf("the temporary name %s is left", rel)
		}
		list = append(list, entry{filepath.ToSlash(rel), info})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i, e := range list {
		if e.info == nil {
			continue
		}
		text := e.name
		for j := i + 1; j < len(list); j++ {
			if list[j].info != nil && os.SameFile(e.info, list[j].info) {
				text += "=" + list[j].name
				list[j].info = nil
			}
		}
		out = append(out, text)
	}
	return strings.Join(out, " ")
}

// TestLinks links files of the system.
func TestLinks(t *testing.T) {
	tree := []string{"a/x", "same", "a/y", "same", "b/x", "same", "b/w", "diff", "b/v", "same2", "e1", "", "e2", ""}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"times", []string{"-q", "-o", "."}, "a/x a/y b/v b/w b/x e1 e2"},
		{"data", []string{"-q", "-c", "."}, "a/x=a/y=b/x b/v b/w e1 e2"},
		{"empty files", []string{"-q", "-c", "-s", "0", "."}, "a/x=a/y=b/x b/v b/w e1=e2"},
		{"names", []string{"-q", "-o", "-t", "-f", "."}, "a/x=b/x a/y b/v b/w e1 e2"},
		{"names and only the data", []string{"-q", "-c", "-f", "."}, "a/x=b/x a/y b/v b/w e1 e2"},
		{"folders", []string{"-q", "-c", "-d", "a", "b"}, "a/x=a/y=b/x b/v b/w e1 e2"},
		{"the folders below the top", []string{"-q", "-c", "-d", "."}, "a/x=a/y b/v b/w b/x e1 e2"},
		{"a pattern", []string{"-q", "-c", "-x", "/y$", "."}, "a/x=b/x a/y b/v b/w e1 e2"},
		{"a folder to leave out", []string{"-q", "-c", "--exclude-subtree", "/b$", "."}, "a/x=a/y b/v b/w b/x e1 e2"},
		{"a dry run", []string{"-q", "-c", "-n", "."}, "a/x a/y b/v b/w b/x e1 e2"},
		{"a list", []string{"-c", "-l", "."}, "a/x a/y b/v b/w b/x e1 e2"},
		{"memcmp", []string{"-q", "-c", "-y", "memcmp", "."}, "a/x=a/y=b/x b/v b/w e1 e2"},
		{"small reads", []string{"-q", "-c", "-b", "3", "."}, "a/x=a/y=b/x b/v b/w e1 e2"},
		{"a tree twice", []string{"-q", "-c", "a", "a", "a/x"}, "a/x=a/y b/v b/w b/x e1 e2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := folder(t, tree...)
			if _, stderr, status := call(t, vfs.OS(), dir, tt.args...); stderr != "" || status != 0 {
				t.Errorf("%q = %d, %q", tt.args, status, stderr)
			}
			if got := groups(t, dir); got != tt.want {
				t.Errorf("%q gave %q, want %q", tt.args, got, tt.want)
			}
			for i := 0; i < len(tree); i += 2 {
				if got, err := os.ReadFile(filepath.Join(dir, tree[i])); err != nil || string(got) != tree[i+1] {
					t.Errorf("%s holds %q, %v after hardlink", tree[i], got, err)
				}
			}
		})
	}
}

// TestKept checks which file stays, by the time of its last change.
func TestKept(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{nil, "b/x"},
		{[]string{"-O"}, "a/x"},
		{[]string{"-m"}, "a/y"},
		{[]string{"-M"}, "b/x"},
		{[]string{"-M", "-O"}, "a/x"},
		// The manual of the reference says this. The reference itself
		// keeps the file of the last tree.
		{[]string{"-F"}, "a/y"},
		{[]string{"-F", "-O"}, "a/x"},
	}
	for _, tt := range tests {
		dir := folder(t, "a/x", "same", "a/y", "same", "b/x", "same")
		if err := os.Link(filepath.Join(dir, "a/y"), filepath.Join(dir, "a/z")); err != nil {
			t.Skipf("making a link: %v", err)
		}
		want, err := os.Stat(filepath.Join(dir, tt.want))
		if err != nil {
			t.Fatal(err)
		}
		args := append(tt.args, "-q", "-c", "a", "b")
		if _, stderr, status := call(t, vfs.OS(), dir, args...); stderr != "" || status != 0 {
			t.Errorf("%q = %d, %q", args, status, stderr)
		}
		for _, name := range []string{"a/x", "a/y", "a/z", "b/x"} {
			if got, err := os.Stat(filepath.Join(dir, name)); err != nil || !os.SameFile(got, want) {
				t.Errorf("%q: %s is not the file that was %s: %v", args, name, tt.want, err)
			}
		}
	}
}

// TestOutput checks the texts of -v, of -l and of the summary.
func TestOutput(t *testing.T) {
	dir := folder(t, "a", "same", "b", "same", "c", "other")
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	clean := func(s string) string {
		// On Windows, dir can hold a short name, such as RUNNER~1. The folder
		// /tmp then stands for that name, and not for the one of root.
		s = strings.ReplaceAll(s, vfs.HostMSYS().Shell(dir), "/top")
		s = strings.ReplaceAll(s, vfs.HostMSYS().Shell(root), "/top")
		s = strings.ReplaceAll(s, filepath.ToSlash(root), "/top")
		return regexp.MustCompile(`[0-9.]+ seconds`).ReplaceAllString(s, "N seconds")
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-l", "-c", "."}, "0000000000000001\t/top/b\n0000000000000001\t/top/a\n"},
		{[]string{"-l", "-c", "-z", "."}, "0000000000000001\t/top/b\x000000000000000001\t/top/a\x00"},
		{[]string{"-n", "-v", "-c", "."}, "[DryRun] Linking /top/b to /top/a (-4 B)\n" + summaryText("dry-run")},
		{[]string{"-v", "-c", "."}, "Linking /top/b to /top/a (-4 B)\n" + summaryText("real")},
	} {
		stdout, stderr, status := call(t, vfs.OS(), dir, tt.args...)
		if got := clean(stdout); got != tt.want || stderr != "" || status != 0 {
			t.Errorf("%q = %d, %q, %q\nwant %q", tt.args, status, got, stderr, tt.want)
		}
	}
}

// summaryText returns the summary of TestOutput.
func summaryText(mode string) string {
	return "Mode:                     " + mode + `
Method:                   sha256
Files:                    3
Linked:                   1 files
Compared:                 0 xattrs
Compared:                 1 files
Saved:                    4 B
Duration:                 N seconds
`
}

// TestHuman writes sizes as the reference does.
func TestHuman(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0 B", 10: "10 B", 1023: "1023 B", 1024: "1 KiB", 200000: "195.31 KiB", 1100000: "1.05 MiB",
		1 << 20: "1 MiB", 1<<20 - 1: "1024 KiB", 1<<62 + 1: "4 EiB",
	} {
		if got := human(n); got != want {
			t.Errorf("human(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestXattrs leaves files with other extended attributes alone with -X.
func TestXattrs(t *testing.T) {
	for _, tt := range []struct{ value, want string }{{"1", "a=b"}, {"2", "a b"}} {
		mem := vfs.NewMem()
		for _, name := range []string{"a", "b"} {
			write(t, mem, name, "same")
		}
		if err := mem.Setxattr("a", "user.k", []byte("1"), false); err != nil {
			t.Fatal(err)
		}
		if err := mem.Setxattr("b", "user.k", []byte(tt.value), false); err != nil {
			t.Fatal(err)
		}
		if _, stderr, status := call(t, mem, "/", "-q", "-c", "-X", "/"); stderr != "" || status != 0 {
			t.Errorf("-X = %d, %q", status, stderr)
		}
		a, _ := mem.Stat("a")
		b, _ := mem.Stat("b")
		if got := vfs.SameFile(a, b); got != (tt.want == "a=b") {
			t.Errorf("the values 1 and %s: the files are one file: %v", tt.value, got)
		}
	}
}

// write writes data to the file name of fsys.
func write(t *testing.T, fsys fs.FS, name, data string) {
	t.Helper()
	f, err := vfs.OpenFile(fsys, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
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

// busy is a file system where another program changes a file at a step of
// hardlink.
type busy struct {
	*vfs.Mem
	// change runs once, before the step.
	step   string
	change func()
	// noSwap makes the file system one that cannot swap two files.
	noSwap bool
}

// Resolve implements [vfs.Namespace].
func (b *busy) Resolve(p string) (fs.FS, string, error) {
	_, name, err := b.Mem.Resolve(p)
	return b, name, err
}

// at runs the change before the step.
func (b *busy) at(step string) {
	if f := b.change; f != nil && b.step == step {
		b.change = nil
		f()
	}
}

func (b *busy) Link(oldname, newname string) error {
	b.at("before the link")
	err := b.Mem.Link(oldname, newname)
	b.at("after the link")
	return err
}

func (b *busy) Exchange(name1, name2 string) error {
	if b.noSwap {
		return &os.LinkError{Op: "exchange", Old: name1, New: name2, Err: syscall.EINVAL}
	}
	b.at("before the swap")
	err := b.Mem.Exchange(name1, name2)
	b.at("after the swap")
	return err
}

// TestBusyTree changes a file at each step of the replacement. The data that the
// other program wrote is there afterwards, and no temporary name is left.
func TestBusyTree(t *testing.T) {
	const old, fresh = "the old data", "the new data"
	changes := []struct {
		name string
		do   func(t *testing.T, mem *vfs.Mem, file string)
	}{
		{"a write", func(t *testing.T, mem *vfs.Mem, file string) { write(t, mem, file, fresh) }},
		{"a new file", func(t *testing.T, mem *vfs.Mem, file string) {
			write(t, mem, "new", fresh)
			if err := mem.Rename("new", file); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, noSwap := range []bool{false, true} {
		for _, step := range []string{"before the link", "after the link", "before the swap"} {
			if noSwap && step == "before the swap" {
				// Nothing can keep this change without the swap.
				continue
			}
			for _, c := range changes {
				for _, file := range []string{"keep", "other"} {
					if step == "before the swap" && file == "keep" {
						// The file to keep has its second name by then,
						// and a write to it is a write to both.
						continue
					}
					t.Run(fmt.Sprintf("%s to %s %s, no swap %v", c.name, file, step, noSwap), func(t *testing.T) {
						mem := vfs.NewMem()
						write(t, mem, "keep", old)
						write(t, mem, "other", old)
						at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
						// The clock of Windows gives two writes in a row one time,
						// so the old data needs a time of its own.
						for i, name := range []string{"other", "keep"} {
							when := at.Add(time.Duration(i) * time.Hour)
							if err := mem.Chtimes(name, when, when, true); err != nil {
								t.Fatal(err)
							}
						}
						b := &busy{Mem: mem, step: step, noSwap: noSwap, change: func() { c.do(t, mem, file) }}
						_, stderr, status := call(t, b, "/", "-q", "-c", "/")
						if b.change != nil {
							t.Fatalf("hardlink did not reach the step: %q", stderr)
						}
						// The file to keep can get another name after the
						// link, which holds the same old data.
						quiet := file == "keep" && step == "after the link" && c.name == "a new file"
						if strings.Contains(stderr, "changed") == quiet || status != 0 {
							t.Errorf("hardlink = %d, %q", status, stderr)
						}
						for _, name := range []string{"keep", "other"} {
							want := old
							if name == file {
								want = fresh
							}
							if got, err := mem.ReadFile(name); err != nil || string(got) != want {
								t.Errorf("%s holds %q, %v, want %q", name, got, err, want)
							}
						}
						entries, err := mem.ReadDir(".")
						if err != nil || len(entries) != 2 {
							t.Errorf("the folder holds %v, %v", entries, err)
						}
					})
				}
			}
		}
	}
}

// TestRunningTree runs hardlink again and again while another program replaces
// the files of the tree. Each file holds what that program wrote last. On a
// system that cannot swap two files, hardlink can put an older file back, and
// each file is a whole one then.
func TestRunningTree(t *testing.T) {
	const files, turns = 8, 60
	dir, temps := t.TempDir(), t.TempDir()
	name := func(i int) string { return filepath.Join(dir, fmt.Sprintf("f%d", i)) }
	last := make([]string, files)
	put := func(i int, data string) error {
		temp := filepath.Join(temps, fmt.Sprintf("temp%d", i))
		if err := os.WriteFile(temp, []byte(data), 0o644); err != nil {
			return err
		}
		return os.Rename(temp, name(i))
	}
	for i := range files {
		last[i] = strings.Repeat("a", 5000)
		if err := put(i, last[i]); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		for turn := range turns {
			for i := range files {
				// Most files have the same data at any time.
				data := strings.Repeat(string(rune('a'+(turn*files+i)/5%3)), 5000)
				switch err := put(i, data); {
				case err == nil:
					last[i] = data
				case runtime.GOOS != "windows":
					done <- err
					return
				}
			}
		}
		done <- nil
	}()
	var err error
	for running := true; running; {
		select {
		case err = <-done:
			running = false
		default:
		}
		// The run after the last change links the files that are the same.
		if _, _, status := call(t, vfs.OS(), filepath.ToSlash(dir), "-q", "-c", "."); status != 0 {
			t.Fatalf("hardlink = %d", status)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		got, err := os.ReadFile(name(i))
		if err == nil && len(got) == 5000 && runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			last[i] = strings.Repeat(string(got[:1]), 5000)
		}
		if err != nil || string(got) != last[i] {
			t.Errorf("file %d holds %.10q and %d bytes, %v, want %.10q", i, got, len(got), err, last[i])
		}
	}
	groups(t, dir)
}

// TestReflink shares the blocks of files on a file system that can do it, and
// links them on another one.
func TestReflink(t *testing.T) {
	data := strings.Repeat("0123456789abcdef", 1<<12)
	dir := folder(t, "a", data, "b", data)
	stdout, stderr, status := call(t, vfs.OS(), dir, "-c", "-v", "--reflink", ".")
	if stderr != "" || status != 0 {
		t.Fatalf("--reflink = %d, %q", status, stderr)
	}
	want := "a=b"
	if strings.Contains(stdout, "RefLinking") {
		want = "a b"
		stdout, _, _ := call(t, vfs.OS(), dir, "-c", "--reflink=always", ".")
		if !strings.Contains(stdout, "Skipped reflinks:         1 files\n") {
			t.Errorf("a second run gave %q", stdout)
		}
	}
	if got := groups(t, dir); got != want {
		t.Errorf("--reflink gave %q, want %q", got, want)
	}
	for _, name := range []string{"a", "b"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != data {
			t.Errorf("%s changed: %v", name, err)
		}
	}
}

// TestNumeric checks the sizes in a locale with a comma as the decimal sign.
// The duration has a point in every locale, as in util-linux.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	applettest.CommaLocale(t, mem)
	for _, name := range []string{"a", "b"} {
		write(t, mem, name, strings.Repeat("x", 5000))
	}
	stdout, stderr, status := call(t, mem, "/", "-n", "-v", "-s", "1,5K", "/a", "/b")
	if !strings.Contains(stdout, "(-4,88 KiB)\n") || !regexp.MustCompile(`Saved: +4,88 KiB\nDuration: +[0-9]+\.[0-9]{6} seconds\n`).MatchString(stdout) || stderr != "" || status != 0 {
		t.Errorf("hardlink = %d, %q, %q", status, stdout, stderr)
	}
	if _, stderr, status := call(t, mem, "/", "-s", "1.5K", "/a"); status != 1 || !strings.Contains(stderr, "'1.5K': Invalid argument\n") {
		t.Errorf("hardlink of a point = %d, %q", status, stderr)
	}
}
