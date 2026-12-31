//go:build !tinygo && !js && !wasip1

package rsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// The binary of the tests is also the applet, and the program that takes the
// place of ssh. Its name tells which one.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "rsync":
		applet.Main(Rsync)
	case "remote":
		os.Exit(remote())
	case "picky":
		os.Exit(picky())
	case "evil":
		applet.Main(&applet.Command{Name: "evil", Run: evil})
	}
	os.Exit(m.Run())
}

// remote runs the command line of the other side on this host, and returns its
// status.
func remote() int {
	args := os.Args[1:]
	if len(args) > 2 && args[0] == "-l" {
		args = args[2:]
	}
	line := strings.Join(args[1:], " ")
	argv := []string{"sh", "-c", line}
	if runtime.GOOS == "windows" {
		var err error
		if argv, err = sshrun.Split(line); err != nil {
			fmt.Fprintln(os.Stderr, "remote:", err)
			return 255
		}
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	if c.ProcessState == nil {
		fmt.Fprintln(os.Stderr, "remote:", err)
		return 127
	}
	return max(c.ProcessState.ExitCode(), 0)
}

// picky does the same, sends one more message after the end of the transfer, and
// then ends as the openrsync of macOS does: with the status 14 when the end of
// its input is there.
func picky() int {
	status := remote()
	time.Sleep(50 * time.Millisecond)
	text := "one more message\n"
	_, _ = os.Stdout.Write(append([]byte{byte(len(text)), 0, 0, msgInfo + msgBase}, text...))
	end := make(chan struct{})
	go func() {
		_, _ = os.Stdin.Read(make([]byte, 1))
		close(end)
	}()
	select {
	case <-end:
		return exitIPC
	case <-time.After(200 * time.Millisecond):
		return status
	}
}

// lab is the place of one test.
type lab struct {
	t   *testing.T
	dir string
	// hail and reference are the two programs, and shell is the one that
	// takes the place of ssh. reference is "" when the host has none.
	// evil takes the place of ssh too, and plays an attacker, and picky is a
	// shell for a side that looks at the end of its input.
	hail, reference, shell, evil, picky string
}

func newLab(t *testing.T) *lab {
	t.Helper()
	dir := t.TempDir()
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		dir = p
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := &lab{t: t, dir: dir}
	place := func(name string) string {
		p := filepath.Join(dir, "bin", name)
		if runtime.GOOS == "windows" {
			p += ".exe"
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(self, p); err != nil {
			b, err := os.ReadFile(self)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, b, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	l.hail, l.shell, l.evil, l.picky = place("rsync"), place("remote"), place("evil"), place("picky")
	if p, err := exec.LookPath("rsync"); err == nil && runtime.GOOS != "windows" {
		if out, err := exec.Command(p, "--version").Output(); err == nil && bytes.HasPrefix(out, []byte("rsync  version 3.")) {
			l.reference = p
		}
	}
	return l
}

// path returns the path of name in the place, as an argument. A path of
// Windows has no colon in it, because rsync takes the text before one as a
// host.
func (l *lab) path(name string) string { return filepath.ToSlash(filepath.Join(l.dir, name)) }

// answer is what a run gave.
type answer struct {
	out, err string
	status   int
}

// run runs program in the place.
func (l *lab) run(program string, args ...string) answer {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(l.t.Context(), 2*time.Minute)
	defer cancel()
	c := l.command(ctx, program, args...)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	if c.ProcessState == nil {
		l.t.Fatal(err)
	}
	if ctx.Err() != nil {
		l.t.Fatalf("%s %q did not end: %s%s", program, args, stdout.String(), stderr.String())
	}
	return answer{stdout.String(), stderr.String(), c.ProcessState.ExitCode()}
}

func (l *lab) command(ctx context.Context, program string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, program, args...)
	c.Dir = l.dir
	c.WaitDelay = 10 * time.Second
	c.Env = []string{"LC_ALL=C", "TZ=UTC0", "HOME=" + l.dir, "PATH=" + os.Getenv("PATH")}
	for _, name := range []string{"SystemRoot", "TMPDIR", "TMP", "TEMP"} {
		if v := os.Getenv(name); v != "" {
			c.Env = append(c.Env, name+"="+v)
		}
	}
	return c
}

// pair is a way to copy: the program that the user starts, the other one, and
// the direction.
type pair struct {
	name          string
	client, other string
	// way is "local", "push" or "pull".
	way string
}

// pairs returns every way of the host. Those with the reference on both sides
// are not there.
func (l *lab) pairs() []pair {
	out := []pair{{"local", l.hail, l.hail, "local"}}
	for _, way := range []string{"push", "pull"} {
		out = append(out, pair{"hail and hail, " + way, l.hail, l.hail, way})
		if l.reference != "" {
			out = append(out, pair{"hail and the reference, " + way, l.hail, l.reference, way},
				pair{"the reference and hail, " + way, l.reference, l.hail, way})
		}
	}
	return out
}

// args returns the command line of p for a copy from the directory src to dst.
func (l *lab) args(p pair, options []string, src, dst string) []string {
	out := slices.Clone(options)
	if p.way != "local" {
		out = append(out, "-e", l.shell, "--rsync-path="+filepath.ToSlash(p.other))
		if p.way == "push" {
			dst = "host:" + l.path(dst)
		} else {
			src = "host:" + l.path(strings.TrimSuffix(src, "/")) + src[len(strings.TrimSuffix(src, "/")):]
		}
	}
	return append(out, src, dst)
}

// copy copies src to dst with p, and wants the status 0.
func (l *lab) copy(p pair, options []string, src, dst string) string {
	l.t.Helper()
	args := l.args(p, options, src, dst)
	a := l.run(p.client, args...)
	if a.status != 0 {
		l.t.Fatalf("%s: %q = %d\n%s%s", p.name, args, a.status, a.out, a.err)
	}
	return a.out
}

// shot tells everything about a file that a copy keeps.
type shot struct {
	mode   fs.FileMode
	data   string
	mtime  time.Time
	links  uint64
	owner  string
	xattrs string
}

// snapshot reads the tree dir of the place.
func (l *lab) snapshot(dir string) map[string]shot {
	l.t.Helper()
	out := map[string]shot{}
	root := filepath.Join(l.dir, dir)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fsys, name, err := vfs.OS().Resolve(p)
		if err != nil {
			return err
		}
		fi, err := fs.Lstat(fsys, name)
		if err != nil {
			return err
		}
		s := shot{mode: fi.Mode(), mtime: fi.ModTime()}
		switch {
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			s.data = string(b)
		case fi.Mode()&fs.ModeSymlink != 0:
			if s.data, err = os.Readlink(p); err != nil {
				return err
			}
			if runtime.GOOS != "linux" {
				s.mode, s.mtime = fs.ModeSymlink, time.Time{}
			}
		}
		if st, ok := vfs.StatOf(fi); ok {
			if !d.IsDir() {
				s.links = st.Nlink
			}
			s.owner = fmt.Sprint(st.UID, ":", st.GID)
		}
		if x, ok := vfs.XattrsOf(fsys); ok && fi.Mode()&fs.ModeSymlink == 0 {
			names, _ := x.Listxattr(name, false)
			slices.Sort(names)
			for _, n := range names {
				if v, err := x.Getxattr(name, n, false); err == nil && !strings.HasPrefix(n, "security.") && !strings.HasPrefix(n, "com.apple.") {
					s.xattrs += fmt.Sprintf("%s=%d:%.40q ", n, len(v), v)
				}
			}
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = s
		return nil
	})
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

// same compares two trees. keep changes a file of the source to what the copy
// gives, and can be nil.
func same(t *testing.T, want, got map[string]shot, keep func(p string, s *shot)) {
	t.Helper()
	names := map[string]bool{}
	for p := range want {
		names[p] = true
	}
	for p := range got {
		names[p] = true
	}
	n := 0
	for p := range names {
		w, okW := want[p]
		g, okG := got[p]
		if keep != nil {
			keep(p, &w)
			keep(p, &g)
		}
		if okW == okG && w == g {
			continue
		}
		if n++; n > 10 {
			t.Error("and more")
			return
		}
		switch {
		case !okG:
			t.Errorf("%s is not in the copy", p)
		case !okW:
			t.Errorf("%s is only in the copy", p)
		case w.data != g.data:
			t.Errorf("%s has %d bytes that differ from the %d bytes of the source", p, len(g.data), len(w.data))
		default:
			w.data, g.data = "", ""
			t.Errorf("%s is\n%v, and the source is\n%v", p, g, w)
		}
	}
}

// setXattr sets the extended attribute attr of the file p of the host.
func setXattr(p, attr string, value []byte) error {
	fsys, name, err := vfs.OS().Resolve(p)
	if err != nil {
		return err
	}
	x, ok := vfs.XattrsOf(fsys)
	if !ok {
		return errors.ErrUnsupported
	}
	return x.Setxattr(name, attr, value, false)
}

// forest makes random trees.
type forest struct {
	*rand.Rand
	l *lab
	// unixy is true when the names, the modes and the links are those of
	// Unix.
	unixy bool
	// attrs is true when the trees hold extended attributes, and links when
	// they hold hard links.
	attrs, links bool
}

func (l *lab) forest(seed uint64) *forest {
	f := &forest{Rand: rand.New(rand.NewPCG(seed, 334)), l: l, unixy: runtime.GOOS != "windows"}
	f.links = true
	probe := filepath.Join(l.dir, "probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		l.t.Fatal(err)
	}
	f.attrs = setXattr(probe, "user.probe", []byte("1")) == nil
	return f
}

var words = []string{"a", "b", "a.b", "a-b", "a b", "zz", "x.o", ".dot", "A", "naïve", "it's", "$HOME", "long-name-of-a-file", "~", "-r", "st*r"}

func (f *forest) name() string {
	n := words[f.IntN(len(words))]
	if f.IntN(3) == 0 {
		n += fmt.Sprint(f.IntN(30))
	}
	if !f.unixy {
		n = strings.ToLower(strings.ReplaceAll(n, "*", "_"))
	} else if runtime.GOOS == "darwin" {
		n = strings.ToLower(n)
	}
	return n
}

func (f *forest) data() []byte {
	n := []int{0, 1, 10, 699, 700, 701, 5000, 33000, 140000}[f.IntN(9)]
	b := make([]byte, n)
	switch f.IntN(3) {
	case 0:
		for i := range b {
			b[i] = byte(f.Uint32())
		}
	case 1:
		for i := range b {
			b[i] = "abcd \n"[f.IntN(6)]
		}
	case 2:
		// Mostly zeros, for --sparse.
		for i := 0; i < len(b); i += 1 + f.IntN(20000) {
			b[i] = 'x'
		}
	}
	return b
}

func (f *forest) when() time.Time {
	return time.Unix(1_500_000_000+f.Int64N(1_000_000), int64(f.IntN(2))*123_456_700)
}

// check ends the test after an error.
func (f *forest) check(err error) {
	if err != nil {
		f.l.t.Helper()
		f.l.t.Fatal(err)
	}
}

// grow makes a tree in dir, which is there.
func (f *forest) grow(dir string, depth int) {
	for range 1 + f.IntN(9) {
		p := filepath.Join(dir, f.name())
		if _, err := os.Lstat(p); err == nil {
			continue
		}
		f.plant(p, depth)
	}
}

// plant makes the file p.
func (f *forest) plant(p string, depth int) {
	switch k := f.IntN(12); {
	case k < 3 && depth > 0:
		f.check(os.Mkdir(p, 0o755))
		f.grow(p, depth-1)
	case k == 3 && f.unixy:
		f.check(os.Symlink([]string{"a", "../b", "/nowhere", "no/such/file"}[f.IntN(4)], p))
		return
	case k == 4 && f.links:
		if old := f.some(filepath.Join(f.l.dir, "src")); old != "" {
			f.check(os.Link(old, p))
			return
		}
		fallthrough
	default:
		f.check(os.WriteFile(p, f.data(), 0o644))
	}
	f.dress(p)
}

// some returns a regular file of the tree dir, or "".
func (f *forest) some(dir string) string {
	var all []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			all = append(all, p)
		}
		return nil
	})
	if len(all) == 0 {
		return ""
	}
	return all[f.IntN(len(all))]
}

// dress gives p attributes.
func (f *forest) dress(p string) {
	fi, err := os.Lstat(p)
	f.check(err)
	if f.unixy {
		modes := []fs.FileMode{0o644, 0o600, 0o755, 0o640, 0o664}
		if fi.IsDir() {
			modes = []fs.FileMode{0o755, 0o700, 0o775}
		}
		f.check(os.Chmod(p, modes[f.IntN(len(modes))]))
	}
	if f.attrs && f.IntN(4) == 0 {
		f.check(setXattr(p, "user."+words[f.IntN(4)][:1], bytes.Repeat([]byte{byte('a' + f.IntN(3))}, []int{1, 20, 32, 33, 500}[f.IntN(5)])))
	}
	when := f.when()
	f.check(os.Chtimes(p, when, when))
}

// change changes some files of the tree dir.
func (f *forest) change(dir string) {
	var all []string
	f.check(filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir {
			all = append(all, p)
		}
		return err
	}))
	for _, p := range all {
		fi, err := os.Lstat(p)
		if err != nil || f.IntN(3) > 0 {
			continue
		}
		switch k := f.IntN(6); {
		case k == 0:
			f.check(os.RemoveAll(p))
			continue
		case k == 1:
			// Another file, which can be of another kind.
			f.check(os.RemoveAll(p))
			f.plant(p, 1)
			continue
		case fi.Mode()&fs.ModeSymlink != 0:
			continue
		case fi.IsDir():
			f.grow(p, 1)
		case k < 5:
			// A part of the data changes and moves.
			b, err := os.ReadFile(p)
			f.check(err)
			if len(b) > 0 {
				at := f.IntN(len(b))
				b = slices.Concat(b[:at], []byte("CHANGE"), b[min(at+f.IntN(9), len(b)):])
			}
			f.check(os.WriteFile(p, b, 0o600))
		}
		f.dress(p)
	}
}

// unlink gives each file of the tree dir with more than one name a copy of the
// data for each name.
func (f *forest) unlink(dir string) {
	f.check(filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st, ok := vfs.StatOf(fi); !ok || st.Nlink < 2 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.Remove(p); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return err
		}
		return errors.Join(os.Chmod(p, fi.Mode()), os.Chtimes(p, fi.ModTime(), fi.ModTime()))
	}))
}

// settleTimes gives every directory of the tree a fixed time, because each
// change in one gave it the time of now.
func (f *forest) settleTimes(dir string) {
	f.check(filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			when := f.when()
			err = os.Chtimes(p, when, when)
		}
		return err
	}))
}
