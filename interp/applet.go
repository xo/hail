package interp

import (
	"context"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
)

// This file runs an applet in the process of the shell, on the state of the
// shell (D49). The shell runs an applet when the file that the search finds
// is the binary of hail, under the name of an applet (appletfile.go), and
// for a name that the search does not find when applet_fallback is on
// (D48).

// runApplet runs the applet cmd with the arguments args in the process of
// the shell, and returns its status. The applet gets the directory, the
// umask, the exported variables and the descriptors of the shell. A panic
// in the applet gives one line and the status 134, as for a program that
// SIGABRT ended (D49).
//
// The shell at the top, and a subshell on its goroutine, run the applet on
// a goroutine of its own, and hail ends at once on a signal that ends the
// shell at the top, as bash ends while it waits for a child (waitTop). The
// applet ends with the process.
func (s *Shell) runApplet(cmd *applet.Command, args []string) int {
	inv := s.appletInvocation(cmd, args)
	if t := s.onTopShell(); t == nil || t.fam.hub == nil {
		return s.runAppletHere(cmd, inv, args)
	}
	var status int
	done := make(chan struct{})
	go func() {
		defer close(done)
		status = s.runAppletHere(cmd, inv, args)
	}()
	s.waitTop(done)
	return status
}

// runAppletHere runs the applet cmd with the invocation inv, and returns
// its status.
func (s *Shell) runAppletHere(cmd *applet.Command, inv *applet.Invocation, args []string) (status int) {
	defer func() {
		if v := recover(); v != nil {
			s.errorf("%s: panic: %v", args[0], v)
			status = 134
		}
	}()
	res := cmd.Run(context.Background(), inv)
	if res.Signal != 0 {
		return 128 + int(res.Signal)
	}
	return res.Status
}

// appletInvocation returns what the applet cmd sees when the shell runs it
// with the arguments args.
func (s *Shell) appletInvocation(cmd *applet.Command, args []string) *applet.Invocation {
	env := slices.DeleteFunc(s.environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "_=")
	})
	t := s.traps[sigPIPE]
	inv := &applet.Invocation{
		Args:        args,
		Stdin:       appletReader(s.files, 0),
		Stdout:      appletWriter(s.files, 1),
		Stderr:      appletWriter(s.files, 2),
		Descriptors: appletDescriptors{t: s.files},
		FS:          appletNamespace{ns: s.ns, t: s.files},
		Dir:         s.dir,
		Env:         append(env, "_="+args[0]),
		Umask:       s.umask,
		Host:        applet.SystemHost(),
		PipeIgnored: t != nil && t.action == "",
		Applet:      cmd.Name,
		// The applet runs under its own name, as a link of its name
		// runs it.
		Direct: true,
	}
	// A wrapper, such as env or flock with a command, finds its program
	// as a file on PATH, and runs an applet in the shell when that file is
	// hail (D48).
	inv.Runner = s.wrapperRunner()
	return inv
}

// appletDescriptors gives an applet the descriptors of the shell above 2,
// such as the descriptor 9 of "exec 9>lock; flock 9 true". A descriptor
// that a child does not get, such as one of a coprocess, stays out.
type appletDescriptors struct {
	t *fdTable
}

// Descriptor returns the file of the descriptor fd of the shell.
func (d appletDescriptors) Descriptor(fd int) (any, bool) {
	if fd < 3 || d.t.private[fd] {
		return nil, false
	}
	f := d.t.get(fd)
	if f == nil {
		return nil, false
	}
	return appletFile(f), true
}

// appletReader returns the descriptor fd of the table t as the standard
// input of an applet. A descriptor that is not open to read fails each
// read with EBADF.
func appletReader(t *fdTable, fd int) io.Reader {
	f := t.get(fd)
	if f == nil || f.r == nil {
		return badReader{}
	}
	return appletFile(f)
}

// appletWriter returns the descriptor fd of the table t as the standard
// output or error of an applet. A descriptor that is not open to write
// fails each write with EBADF.
func appletWriter(t *fdTable, fd int) io.Writer {
	f := t.get(fd)
	if f == nil || f.w == nil {
		return badWriter{}
	}
	return appletFile(f)
}

// badReader is the reader of a descriptor that is not open to read.
type badReader struct{}

// Read fails with EBADF.
func (badReader) Read([]byte) (int, error) {
	return 0, errBadFd
}

// appletFile returns the open file f of the shell as a file of an applet.
// A file with a real descriptor also gives Fd and Stat, so that an applet
// can lock it, ask whether it is a terminal, or find its size. No file of
// an applet closes the descriptor of the shell.
func appletFile(f *openFile) io.ReadWriter {
	if f.f != nil {
		if fd, ok := descriptorOf(f.f); ok {
			return &appletOSFile{appletStream: appletStream{f: f}, fd: uintptr(fd)}
		}
	}
	return &appletStream{f: f}
}

// appletStream is an open file of the shell that an applet reads or
// writes.
type appletStream struct {
	f *openFile
}

// Read reads from the file, or fails with EBADF when it is not open to
// read.
func (a *appletStream) Read(p []byte) (int, error) {
	if a.f.r == nil {
		return 0, errBadFd
	}
	return a.f.r.Read(p)
}

// Write writes to the file, or fails with EBADF when it is not open to
// write.
func (a *appletStream) Write(p []byte) (int, error) {
	if a.f.w == nil {
		return 0, errBadFd
	}
	return a.f.w.Write(p)
}

// appletOSFile is an open file of the shell with a real descriptor.
type appletOSFile struct {
	appletStream
	fd uintptr
}

// Fd returns the descriptor. The file stays in the mode it has, as it does
// not for Fd of *os.File, which makes the file blocking.
func (a *appletOSFile) Fd() uintptr {
	return a.fd
}

// Stat returns the facts of the file.
func (a *appletOSFile) Stat() (fs.FileInfo, error) {
	return a.f.f.Stat()
}
