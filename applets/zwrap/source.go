package zwrap

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mempipe"
	"github.com/xo/hail/vfs"
)

// source is the output of a tool that runs on a task of its own, as the
// left side of a pipe of the shell.
type source struct {
	pipe *mempipe.Pipe
	task *applet.Task
	errw io.Writer
	// errs holds what the tool wrote to its standard error, and status
	// its status. The task owns them until it ends.
	errs   bytes.Buffer
	status int
	// mu guards done, because less reads on one task and closes on
	// another.
	mu   sync.Mutex
	done bool
	// late is true when only Close writes the messages, and not the end
	// of the output.
	late bool
}

// start starts the tool t with the files of inv, but with stdin as its
// standard input and a pipe as its standard output.
// patient is the field of the pipe.
func start(ctx context.Context, inv *applet.Invocation, stdin io.Reader, t tool, patient bool) *source {
	s := &source{pipe: mempipe.New(), errw: inv.Stderr}
	s.pipe.Patient = patient
	child := *inv
	child.Stdin, child.Stdout, child.Stderr = stdin, s.pipe, &s.errs
	s.task = applet.Go(func() {
		defer s.pipe.Finish()
		s.status = t.run(ctx, &child)
	})
	return s
}

// Read reads the output of the tool. The messages of the tool go to the
// standard error at the end of the output, so that they never mix with
// those of the reader.
func (s *source) Read(p []byte) (int, error) {
	n, err := s.pipe.Read(p)
	if err != nil && !s.late {
		s.Close()
	}
	return n, err
}

// Close closes the pipe, waits for the tool to end, and returns its status.
// The tool gets SIGPIPE when it still writes.
func (s *source) Close() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return s.status
	}
	s.done = true
	s.pipe.Close()
	if err := s.task.Wait(); err != nil {
		// A panic of the tool goes on in the applet.
		panic(err)
	}
	_, _ = s.errw.Write(s.errs.Bytes())
	return s.status
}

// overlay is a namespace with some files that are not in the file system.
type overlay struct {
	vfs.Namespace
	// files opens each file by its absolute path.
	files map[string]func() io.Reader
}

// Resolve satisfies [vfs.Namespace].
func (o *overlay) Resolve(p string) (fs.FS, string, error) {
	if open, ok := o.files[path.Clean(p)]; ok {
		return streamFS{open}, path.Base(p), nil
	}
	return o.Namespace.Resolve(p)
}

// overlaid returns inv with the file name, whose contents open gives.
func overlaid(inv *applet.Invocation, name string, open func() io.Reader) *applet.Invocation {
	c := *inv
	c.FS = &overlay{Namespace: inv.FS, files: map[string]func() io.Reader{name: open}}
	return &c
}

// streamFS is a file system that holds one pipe under any name.
type streamFS struct {
	open func() io.Reader
}

// Open satisfies [fs.FS].
func (s streamFS) Open(name string) (fs.File, error) {
	return &streamFile{Reader: s.open(), name: name}, nil
}

// Stat satisfies [fs.StatFS].
func (s streamFS) Stat(name string) (fs.FileInfo, error) {
	return streamInfo(name), nil
}

// streamFile is an open file of streamFS.
type streamFile struct {
	io.Reader
	name string
}

// Stat satisfies [fs.File].
func (f *streamFile) Stat() (fs.FileInfo, error) {
	return streamInfo(f.name), nil
}

// Close satisfies [fs.File]. The wrapper closes the source of the file.
func (f *streamFile) Close() error {
	return nil
}

// streamInfo is the information of a pipe of the name.
type streamInfo string

// Name satisfies [fs.FileInfo], as do the methods after it.
func (i streamInfo) Name() string       { return string(i) }
func (i streamInfo) Size() int64        { return 0 }
func (i streamInfo) Mode() fs.FileMode  { return fs.ModeNamedPipe | 0o600 }
func (i streamInfo) ModTime() time.Time { return time.Time{} }
func (i streamInfo) IsDir() bool        { return false }
func (i streamInfo) Sys() any           { return nil }

// empty is a standard input with nothing in it, as /dev/null.
func empty() io.Reader {
	return strings.NewReader("")
}
