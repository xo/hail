package applettest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Golden runs each case of the applet cmd in memory, and compares what it
// gives with the answers of the reference. It fails when a case has no
// answer: record the answers with internal/cmd/appletgolden.
func Golden(t *testing.T, cmd *applet.Command) {
	t.Helper()
	GoldenFile(t, cmd, cmd.Name)
}

// GoldenFile is [Golden] for the cases of the file of the name name, for an
// applet whose cases share a file with another, as [ shares test.
func GoldenFile(t *testing.T, cmd *applet.Command, name string) {
	t.Helper()
	GoldenRunner(t, cmd, name, nil)
}

// GoldenRunner is [GoldenFile] for a wrapper, such as env, whose program
// runs through the runner runner, such as [Programs].
func GoldenRunner(t *testing.T, cmd *applet.Command, name string, runner applet.Runner) {
	t.Helper()
	r, err := root()
	if err != nil {
		t.Fatal(err)
	}
	cases, err := ReadCases(r, name)
	if err != nil {
		t.Fatal(err)
	}
	goldens, err := ReadGoldens(r, name)
	if err != nil {
		t.Fatalf("%v: record the answers with go run ./internal/cmd/appletgolden %s", err, name)
	}
	answers := make(map[string]Answer)
	for _, a := range goldens.Cases {
		answers[a.Name] = a
	}
	for _, c := range cases.Cases {
		t.Run(c.Name, func(t *testing.T) {
			want, ok := answers[c.Name]
			if !ok {
				t.Fatalf("no answer: record the answers with go run ./internal/cmd/appletgolden %s", name)
			}
			if c.Skip != "" {
				t.Skip(c.Skip)
			}
			if why := c.SkipOS[runtime.GOOS]; why != "" {
				t.Skip(why)
			}
			got, err := RunWith(cmd, &c, runner)
			if err != nil {
				t.Fatal(err)
			}
			Compare(t, &c, got, &want)
		})
	}
}

// Compare fails the test t where the answer got differs from the answer
// want of the case c.
func Compare(t *testing.T, c *Case, got, want *Answer) {
	t.Helper()
	for _, d := range Diff(c, got, want) {
		t.Error(d)
	}
}

// Diff returns a text for each part of the answer got that differs from
// the answer want of the case c: the standard output, the standard error,
// the status and the tree after the run. It returns nil when the two are
// the same.
func Diff(c *Case, got, want *Answer) []string {
	var diffs []string
	if got.Stdout != want.Stdout {
		diffs = append(diffs, fmt.Sprintf("%q\nstdout = %q\nwant     %q", c.Args, got.Stdout, want.Stdout))
	}
	if got.Stderr != want.Stderr {
		diffs = append(diffs, fmt.Sprintf("%q\nstderr = %q\nwant     %q", c.Args, got.Stderr, want.Stderr))
	}
	if got.Status != want.Status || got.Signal != want.Signal {
		diffs = append(diffs, fmt.Sprintf("%q\nstatus = %d (signal %d), want %d (signal %d)", c.Args, got.Status, got.Signal, want.Status, want.Signal))
	}
	if g, w := treeText(got.Files), treeText(want.Files); g != w {
		diffs = append(diffs, fmt.Sprintf("%q\nfiles after the run:\n%s\nwant:\n%s", c.Args, g, w))
	}
	return diffs
}

// treeText returns the tree files as text, one file on each line.
func treeText(files []File) string {
	var b strings.Builder
	for _, f := range files {
		switch {
		case f.Dir:
			fmt.Fprintf(&b, "%s/ %s\n", f.Path, f.Mode)
		case f.Link != "":
			fmt.Fprintf(&b, "%s -> %s\n", f.Path, f.Link)
		default:
			fmt.Fprintf(&b, "%s %s %q\n", f.Path, f.Mode, f.Data)
		}
		for _, x := range f.Xattrs {
			fmt.Fprintf(&b, "%s %q=%q\n", f.Path, x.Name, x.Value)
		}
	}
	return b.String()
}

// timeout bounds each run in memory, so that an applet that hangs fails its
// case and does not stop the test.
const timeout = 20 * time.Second

// Run runs the case c of the applet cmd in a file system in memory, and
// returns what it gave.
func Run(cmd *applet.Command, c *Case) (*Answer, error) {
	return RunWith(cmd, c, nil)
}

// RunWith is [Run] with the runner runner in the invocation.
func RunWith(cmd *applet.Command, c *Case, runner applet.Runner) (*Answer, error) {
	umask, err := c.UmaskMode()
	if err != nil {
		return nil, err
	}
	mem := vfs.NewMem()
	if c.Root {
		mem = vfs.NewMemAs(0, 0, nil)
	}
	work := strings.TrimPrefix(Dir, "/")
	if err := mem.Mkdir(work, 0o755); err != nil {
		return nil, err
	}
	if err := MakeTree(mem, work, c.Files, umask); err != nil {
		return nil, fmt.Errorf("case %q: %w", c.Name, err)
	}
	var stdout, stderr bytes.Buffer
	var term *ttyFile
	inv := &applet.Invocation{
		Args:   c.Args,
		Stdin:  strings.NewReader(c.Stdin),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     System(mem),
		Dir:    c.WorkDir(),
		Env:    applet.Environ(c.Environ()),
		Umask:  umask,
		Host:   applet.SystemHost(),
		Applet: cmd.Name,
		Direct: path.Base(c.Args[0]) == cmd.Name,
		Runner: runner,
	}
	inv.Host.Users = Users()
	// The mounts, the devices and the parameters of the host are not those
	// of the file system in memory.
	inv.Host.Mounts, inv.Host.Blocks, inv.Host.Params = nil, nil, nil
	// The zone comes from TZ or the files of the case.
	inv.Host.Zone = nil
	// A case never changes the mounts or the loop devices of the host.
	inv.Host.Mounter, inv.Host.Loops = nil, nil
	if t := c.Terminal; t != nil {
		// Each descriptor on the terminal writes to one buffer, and only
		// those descriptors are the terminal. A read of the terminal gives
		// the keys of the case.
		term = newTTYFile(t.Keys)
		var files []any
		if t.Stdin {
			if t.Keys != nil {
				inv.Stdin = term
			}
			files = append(files, inv.Stdin)
		}
		if t.Stdout {
			inv.Stdout = term
		}
		if t.Stderr {
			inv.Stderr = term
		}
		if t.Stdout || t.Stderr {
			files = append(files, term)
		}
		inv.Host.Terms = NewTerms(t.Size(), files...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan applet.Result, 1)
	go func() {
		done <- cmd.Run(ctx, inv)
	}()
	var res applet.Result
	select {
	case res = <-done:
	case <-time.After(timeout + time.Second):
		return nil, fmt.Errorf("case %q: the applet did not end in %v", c.Name, timeout)
	}
	files, err := ReadTree(mem, work, len(c.Files) > 0)
	if err != nil {
		return nil, err
	}
	if c.NoTree {
		files = nil
	}
	out, errText := stdout.String(), stderr.String()
	switch t := c.Terminal; {
	case t != nil && t.Stdout:
		out = term.String()
	case t != nil && t.Stderr:
		errText = term.String()
	}
	return &Answer{
		Name:   c.Name,
		Stdout: out,
		Stderr: errText,
		Status: res.Status,
		Signal: int(res.Signal),
		Files:  files,
	}, nil
}

// MakeTree makes the files files under the folder dir of the file system
// fsys, with the umask umask.
func MakeTree(fsys fs.FS, dir string, files []File, umask fs.FileMode) error {
	for _, f := range files {
		name := path.Join(dir, f.Path)
		mode, err := f.FileMode(umask)
		if err != nil {
			return err
		}
		switch {
		case f.Dir:
			err = vfs.Mkdir(fsys, name, mode)
		case f.Link != "":
			err = vfs.Symlink(fsys, f.Link, name)
		default:
			var w vfs.File
			w, err = vfs.OpenFile(fsys, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, mode)
			if err == nil {
				_, err = io.WriteString(w, f.Data)
				if cerr := w.Close(); err == nil {
					err = cerr
				}
			}
		}
		if err != nil {
			return err
		}
		for _, x := range f.Xattrs {
			attrs, ok := vfs.XattrsOf(fsys)
			if !ok {
				return fmt.Errorf("%s: extended attributes: %w", f.Path, errors.ErrUnsupported)
			}
			if err := attrs.Setxattr(name, x.Name, []byte(x.Value), false); err != nil {
				return err
			}
		}
	}
	// A new file changes the time of its folder, so the times come after
	// every file, and those of a folder after those of its files.
	for _, f := range slices.Backward(files) {
		if f.Mtime == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, f.Mtime)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
		if err := vfs.Chtimes(fsys, path.Join(dir, f.Path), t, t, true); err != nil {
			return err
		}
	}
	return nil
}

// readXattrs returns the extended attributes of the namespace user of the
// file name, and those that hold its ACLs and its capabilities, sorted. It
// returns none where the file system has none.
func readXattrs(fsys fs.FS, name string) []Xattr {
	attrs, ok := vfs.XattrsOf(fsys)
	if !ok {
		return nil
	}
	names, err := attrs.Listxattr(name, false)
	if err != nil {
		return nil
	}
	slices.Sort(names)
	var out []Xattr
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, "user."), strings.HasPrefix(n, "system.posix_acl_"), n == "security.capability":
		default:
			continue
		}
		if v, err := attrs.Getxattr(name, n, false); err == nil {
			out = append(out, Xattr{Name: n, Value: string(v)})
		}
	}
	return out
}

// ReadTree returns the tree under the folder dir of the file system fsys,
// in the order of the names. It returns nil when the tree is empty and
// always is false, so that a case without files records no tree.
func ReadTree(fsys fs.FS, dir string, always bool) ([]File, error) {
	var files []File
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel := strings.TrimPrefix(p, dir+"/")
		fi, err := fs.Lstat(fsys, p)
		if err != nil {
			return err
		}
		f := File{Path: rel, Mode: ModeText(fi.Mode())}
		switch {
		case fi.IsDir():
			f.Dir = true
		case fi.Mode()&fs.ModeSymlink != 0:
			f.Mode = ""
			if f.Link, err = fs.ReadLink(fsys, p); err != nil {
				return err
			}
		case fi.Mode().IsRegular():
			buf, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			f.Data = string(buf)
		default:
			f.Data = "(" + fi.Mode().Type().String() + ")"
		}
		f.Xattrs = readXattrs(fsys, p)
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 && !always {
		return nil, nil
	}
	return files, nil
}
