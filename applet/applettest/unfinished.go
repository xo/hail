package applettest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/sigdie"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// This file tests what a signal does to the files of an applet that runs as a
// process of its own (W318). The test binary starts itself again as the
// applet. The file system of that process stops the applet for good at the
// step that the case names, so the test does not depend on the speed of the
// host.

// Step is the step of an applet at which a [SignalCase] stops it.
type Step string

const (
	// AfterWrite is after the first write to a file that the applet opened to
	// write.
	AfterWrite Step = "write"
	// AfterRename is after a rename of a file.
	AfterRename Step = "rename"
	// AfterLink is at the first look at a second name that the applet gave a
	// file. The call that makes the name keeps a signal waiting.
	AfterLink Step = "link"
	// BeforeRemove is before the applet removes a file.
	BeforeRemove Step = "remove"
	// Never lets the applet run to its end.
	Never Step = "never"
)

// blocked is the line that the applet writes to its standard error when it
// stops at the step.
const blocked = "blocked at the step"

// childVar is the variable that makes the test binary run an applet. It holds
// the name of the applet, the step and the pattern of the file.
const childVar = "HAIL_TEST_SIGNAL_CASE"

// childLimit is the time after which an applet that is stopped ends by
// itself, with the status 99.
const childLimit = time.Minute

// SignalChild runs the applet of a [SignalCase] and does not return, when
// [SignalCase.Run] started this process. It returns at once in any other
// process. TestMain calls it first, with every applet of the cases.
func SignalChild(cmds ...*applet.Command) {
	v, ok := os.LookupEnv(childVar)
	if !ok {
		return
	}
	_ = os.Unsetenv(childVar)
	parts := strings.Split(v, "|")
	i := slices.IndexFunc(cmds, func(c *applet.Command) bool { return c.Name == parts[0] })
	if len(parts) != 3 || i < 0 {
		fmt.Fprintf(os.Stderr, "no applet for %q\n", v)
		os.Exit(98)
	}
	applet.Main(&applet.Command{Name: parts[0], Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		inv.FS = &stepSpace{Namespace: inv.FS, step: Step(parts[1]), pattern: parts[2]}
		return cmds[i].Run(ctx, inv)
	}})
}

// SignalCase is a run of an applet that a signal ends.
type SignalCase struct {
	Cmd *applet.Command
	// Args are the arguments after the name of the applet.
	Args []string
	// Env are more variables, each in the form NAME=value. $DIR in one stands
	// for the folder of the run.
	Env []string
	// Stdin is the standard input, which ends after it, or stays open when
	// Open is true.
	Stdin string
	Open  bool
	// Files are the files in the folder of the run, by their names.
	Files map[string]string
	// Step is where the applet stops, and Pattern the name of the file of
	// that step, as path.Match takes it. An empty Pattern is any file.
	Step    Step
	Pattern string
	// Signals are the signals to try, or nil for SIGHUP, SIGINT and SIGTERM.
	// On Windows, the test sends Ctrl-Break in place of SIGINT, and leaves
	// out the others.
	Signals []syscall.Signal
	// Broken gives the applet a standard output without a reader. The applet
	// then ends by SIGPIPE, and the test sends no signal.
	Broken bool
	// Status is the exit status of an applet that catches the signal and then
	// ends itself, or 0 for an applet that ends by the signal.
	Status int
	// Left are the patterns of the files that are there after the signal,
	// beside Files. Each pattern names one file.
	Left []string
	// Gone are the names of Files that are not there after the signal, and
	// Changed those that hold something else.
	Gone, Changed []string
}

// Run runs the case for each of its signals.
func (c SignalCase) Run(t *testing.T) {
	sigs := c.Signals
	switch {
	case c.Broken:
		sigs = []syscall.Signal{applet.SIGPIPE}
	case sigs == nil:
		sigs = []syscall.Signal{applet.SIGHUP, applet.SIGINT, syscall.SIGTERM}
	}
	for _, sig := range sigs {
		t.Run(fmt.Sprintf("signal %d", int(sig)), func(t *testing.T) {
			if !canSignal(sig) {
				t.Skip("this system cannot send the signal")
			}
			c.run(t, sig)
		})
	}
}

// run runs the case for the signal sig.
func (c SignalCase) run(t *testing.T, sig syscall.Signal) {
	dir := t.TempDir()
	for name, text := range c.Files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := c.Start(t, dir)
	if !c.Broken {
		if text := p.Line(); text != blocked {
			t.Fatalf("%s %q did not stop at the step %q: %q", c.Cmd.Name, c.Args, c.Step, text)
		}
		if c.Step == AfterWrite && len(added(t, dir, c.Files)) == 0 {
			t.Fatalf("%s %q made no file before the signal", c.Cmd.Name, c.Args)
		}
		p.Send(t, sig)
	}
	st, rest := p.End(t)
	switch {
	case c.Status != 0:
		if st.Signal != nil || st.Code != c.Status {
			t.Errorf("%s %q ended with %v, want the status %d", c.Cmd.Name, c.Args, st, c.Status)
		}
	case st.Signal != sig:
		t.Errorf("%s %q ended with %v, want the signal %v", c.Cmd.Name, c.Args, st, sig)
	}
	if rest != "" {
		t.Errorf("%s %q wrote %q", c.Cmd.Name, c.Args, rest)
	}
	c.check(t, dir)
}

// check compares the files in dir with those that the case expects.
func (c SignalCase) check(t *testing.T, dir string) {
	t.Helper()
	extra := added(t, dir, c.Files)
	for _, pattern := range c.Left {
		i := slices.IndexFunc(extra, func(name string) bool { return match(pattern, name) })
		if i < 0 {
			t.Errorf("no file %s after the signal", pattern)
			continue
		}
		extra = slices.Delete(extra, i, i+1)
	}
	if len(extra) > 0 {
		t.Errorf("the files %q are left after the signal", extra)
	}
	for name, text := range c.Files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		switch {
		case slices.Contains(c.Gone, name):
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s is there after the signal: %v", name, err)
			}
		case err != nil:
			t.Errorf("%s after the signal: %v", name, err)
		case slices.Contains(c.Changed, name) == (string(got) == text):
			t.Errorf("%s holds %.100q after the signal, and %.100q before it", name, got, text)
		}
	}
}

// added returns the names in dir that are not in files. A folder comes before
// the files in it, whose names have a slash.
func added(t *testing.T, dir string, files map[string]string) []string {
	t.Helper()
	var names []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, _ fs.DirEntry, err error) error {
		if _, ok := files[name]; !ok && name != "." {
			names = append(names, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// SignalProcess is the applet of a [SignalCase], which runs as a process
// of its own.
type SignalProcess struct {
	p     *proc.Process
	stdin *os.File
	lines *bufio.Reader
	once  sync.Once
	ended chan struct{}
	st    proc.Status
}

// Start starts the applet of the case in the folder dir, for a test that sends
// the signals itself. The end of the test ends the applet.
func (c SignalCase) Start(t *testing.T, dir string) *SignalProcess {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	// A signal can end the applet before it reads all of its input. SIGPIPE
	// ends a test by TinyGo then. A signal that the test catches has its
	// default action in the applet.
	catchPipe.Do(func() { signal.Notify(make(chan os.Signal, 1), applet.SIGPIPE) })
	inR, inW := pipe(t)
	outR, outW := pipe(t)
	errR, errW := pipe(t)
	pattern := c.Pattern
	if pattern == "" {
		pattern = "*"
	}
	// The spawner of a build by TinyGo passes a name that is there twice, and
	// the applet then sees the first value.
	env := os.Environ()
	for _, v := range c.Env {
		name, _, _ := strings.Cut(v, "=")
		env = slices.DeleteFunc(env, func(old string) bool { return strings.HasPrefix(old, name+"=") })
		env = append(env, strings.ReplaceAll(v, "$DIR", dir))
	}
	env = append(env, childVar+"="+strings.Join([]string{c.Cmd.Name, string(c.Step), pattern}, "|"))
	if c.Broken {
		_ = outR.Close()
	}
	p, err := proc.Start(self, append([]string{self}, c.Args...), &proc.Attr{Dir: dir, Env: env, Files: []*os.File{inR, outW, errW}, Setpgid: true})
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = io.WriteString(inW, c.Stdin)
		if !c.Open {
			_ = inW.Close()
		}
	}()
	if !c.Broken {
		go func() { _, _ = io.Copy(io.Discard, outR) }()
	}
	s := &SignalProcess{p: p, stdin: inW, lines: bufio.NewReader(io.LimitReader(errR, 1<<20)), ended: make(chan struct{})}
	go func() {
		defer close(s.ended)
		s.st, _ = p.Wait()
	}()
	t.Cleanup(s.kill)
	return s
}

// catchPipe belongs to Start.
var catchPipe sync.Once

// pipe returns a pipe that closes at the end of the test.
func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Skipf("making a pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

// CloseStdin ends the standard input of a case with Open.
func (s *SignalProcess) CloseStdin() {
	_ = s.stdin.Close()
}

// Send sends the signal sig to the applet. It skips the test when the system
// cannot, as on Windows without a console.
func (s *SignalProcess) Send(t *testing.T, sig syscall.Signal) {
	t.Helper()
	switch {
	case !canSignal(sig):
		t.Skip("this system cannot send the signal")
	case sigdie.Ignored(sig):
		t.Skip("the test started with the signal ignored")
	}
	if err := sendSignal(s.p.Pid, sig); err != nil {
		t.Skipf("sending the signal: %v", err)
	}
}

// Line returns the next line of the standard error, or "" at its end. The
// applet ends by itself after childLimit, so Line returns.
func (s *SignalProcess) Line() string {
	line, _ := s.lines.ReadString('\n')
	return strings.TrimSuffix(line, "\n")
}

// End waits for the end of the applet. It returns its status and the rest of
// its standard error.
func (s *SignalProcess) End(t *testing.T) (proc.Status, string) {
	t.Helper()
	select {
	case <-s.ended:
	case <-time.After(childLimit / 2):
		s.kill()
		t.Error("the applet runs on after the signal")
	}
	rest, _ := io.ReadAll(s.lines)
	return s.st, string(rest)
}

// kill ends the applet, if it runs, and waits for its end.
func (s *SignalProcess) kill() {
	s.once.Do(func() {
		select {
		case <-s.ended:
		default:
			_ = sendSignal(s.p.Pid, syscall.SIGKILL)
			<-s.ended
		}
	})
}

// match reports whether the file name matches pattern.
func match(pattern, name string) bool {
	ok, _ := path.Match(pattern, path.Base(name))
	return ok
}

// stepSpace is a namespace that stops the applet at a step.
type stepSpace struct {
	vfs.Namespace
	step    Step
	pattern string
	// linked is the last name that the applet gave a file.
	linked string
}

// Resolve implements [vfs.Namespace].
func (s *stepSpace) Resolve(p string) (fs.FS, string, error) {
	fsys, name, err := s.Namespace.Resolve(p)
	if err != nil {
		return nil, "", err
	}
	return stepFS{fsys, s}, name, nil
}

// at stops the applet when step is the step of s and name matches.
func (s *stepSpace) at(step Step, name string) {
	if s.step != step || !match(s.pattern, name) {
		return
	}
	stopHere()
}

// stopHere tells the test that the applet stopped, and never returns. Only
// the first call writes the line, as an applet can have many goroutines.
func stopHere() {
	stopOnce.Do(func() { fmt.Fprintln(os.Stderr, blocked) })
	time.Sleep(childLimit)
	os.Exit(99)
}

// stopOnce belongs to stopHere.
var stopOnce sync.Once

// stepFS is a file system of a stepSpace. It has the methods that the applets
// of the cases use.
type stepFS struct {
	fs.FS
	s *stepSpace
}

func (f stepFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	file, err := vfs.OpenFile(f.FS, name, flag, perm)
	if err != nil || flag&(vfs.O_WRONLY|vfs.O_RDWR) == 0 {
		return file, err
	}
	return &stepFile{File: file, name: name, s: f.s}, nil
}

func (f stepFS) Remove(name string) error {
	f.s.at(BeforeRemove, name)
	return vfs.Remove(f.FS, name)
}

func (f stepFS) Rename(oldname, newname string) error {
	if err := vfs.Rename(f.FS, oldname, newname); err != nil {
		return err
	}
	f.s.at(AfterRename, oldname)
	return nil
}

func (f stepFS) Stat(name string) (fs.FileInfo, error)      { return fs.Stat(f.FS, name) }
func (f stepFS) ReadLink(name string) (string, error)       { return fs.ReadLink(f.FS, name) }
func (f stepFS) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(f.FS, name) }
func (f stepFS) Mkdir(name string, perm fs.FileMode) error  { return vfs.Mkdir(f.FS, name, perm) }
func (f stepFS) Chmod(name string, mode fs.FileMode) error  { return vfs.Chmod(f.FS, name, mode) }
func (f stepFS) Chown(name string, uid, gid int) error      { return vfs.Chown(f.FS, name, uid, gid) }
func (f stepFS) Lchown(name string, uid, gid int) error     { return vfs.Lchown(f.FS, name, uid, gid) }
func (f stepFS) Lstat(name string) (fs.FileInfo, error) {
	if name == f.s.linked {
		f.s.at(AfterLink, name)
	}
	return fs.Lstat(f.FS, name)
}

func (f stepFS) Link(oldname, newname string) error {
	if err := vfs.Link(f.FS, oldname, newname); err != nil {
		return err
	}
	f.s.linked = newname
	return nil
}
func (f stepFS) Truncate(name string, size int64) error { return vfs.Truncate(f.FS, name, size) }
func (f stepFS) Chtimes(name string, atime, mtime time.Time, follow bool) error {
	return vfs.Chtimes(f.FS, name, atime, mtime, follow)
}

// stepFile is a file that the applet writes.
type stepFile struct {
	vfs.File
	name string
	s    *stepSpace
}

func (f *stepFile) Write(p []byte) (int, error) {
	n, err := f.File.Write(p)
	f.s.at(AfterWrite, f.name)
	return n, err
}

func (f *stepFile) WriteAt(p []byte, off int64) (int, error) {
	n, err := f.File.(io.WriterAt).WriteAt(p, off)
	f.s.at(AfterWrite, f.name)
	return n, err
}

func (f *stepFile) ReadAt(p []byte, off int64) (int, error) {
	return f.File.(io.ReaderAt).ReadAt(p, off)
}

func (f *stepFile) Seek(offset int64, whence int) (int64, error) {
	return f.File.(io.Seeker).Seek(offset, whence)
}
