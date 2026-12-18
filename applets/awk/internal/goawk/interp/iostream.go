package interp

// I/O streams are interfaces which allow file redirects and command pipelines to be treated
// equivalently.

import (
	"bufio"
	"errors"
	"io"
)

const (
	notClosedExitCode = -127
)

var (
	errDoubleClose = errors.New("close: stream already closed")
)

// firstError returns the first non-nil error or nil if all errors are nil.
func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

type inputStream interface {
	io.ReadCloser
	ExitCode() int
}

type outputStream interface {
	io.WriteCloser
	Flush() error
	ExitCode() int
}

type outFileStream struct {
	*bufio.Writer
	closer   io.Closer
	exitCode int
	closed   bool
}

func newOutFileStream(wc io.WriteCloser, size int) outputStream {
	b := bufio.NewWriterSize(wc, size)
	return &outFileStream{b, wc, notClosedExitCode, false}
}

func (s *outFileStream) Close() error {
	if s.closed {
		return errDoubleClose
	}
	s.closed = true
	flushErr := s.Writer.Flush()
	closeErr := s.closer.Close()
	if err := firstError(flushErr, closeErr); err != nil {
		s.exitCode = -1
		return err
	}
	s.exitCode = 0
	return nil
}

func (s *outFileStream) ExitCode() int {
	return s.exitCode
}

// An outNullStream allows writes to not do anything while fulfilling the outputStream interface.
type outNullStream struct {
	io.Writer
	closed bool
}

func newOutNullStream() outputStream { return &outNullStream{io.Discard, false} }
func (s outNullStream) Flush() error { return nil }
func (s *outNullStream) Close() error {
	if s.closed {
		return errDoubleClose
	}
	s.closed = true
	return nil
}
func (s outNullStream) ExitCode() int { return -1 }

type inFileStream struct {
	io.ReadCloser
	exitCode int
	closed   bool
}

func newInFileStream(rc io.ReadCloser) inputStream {
	return &inFileStream{rc, notClosedExitCode, false}
}

func (s *inFileStream) Close() error {
	if s.closed {
		return errDoubleClose
	}
	s.closed = true
	if err := s.ReadCloser.Close(); err != nil {
		s.exitCode = -1
		return err
	}
	s.exitCode = 0
	return nil
}

func (s *inFileStream) ExitCode() int {
	return s.exitCode
}

// An execCmd is a command run by Config.Exec in its own goroutine, for the
// two pipe forms.
type execCmd struct {
	done     chan struct{}
	exitCode int
	err      error
	panicked any
}

// startExec calls run in a new goroutine, and closes pipe when run returns.
// hail: a panic in run is kept, and wait raises it again on the goroutine of
// the program, as applet.Go does.
func startExec(run func() (int, error), pipe io.Closer) *execCmd {
	c := &execCmd{done: make(chan struct{})}
	go func() {
		defer close(c.done)
		defer func() { _ = pipe.Close() }()
		defer func() { c.panicked = recover() }()
		c.exitCode, c.err = run()
	}()
	return c
}

// wait waits for the command to finish and returns its exit status, or -1
// and the error if it did not run.
func (c *execCmd) wait() (int, error) {
	<-c.done
	if c.panicked != nil {
		panic(c.panicked)
	}
	if c.err != nil {
		return -1, c.err
	}
	return c.exitCode, nil
}

type outExecStream struct {
	*bufio.Writer
	pw       *io.PipeWriter
	cmd      *execCmd
	exitCode int
	closed   bool
}

func newOutExecStream(run func(stdin io.Reader) (int, error)) outputStream {
	pr, pw := io.Pipe()
	// When the command returns, close the read end of the pipe so that
	// later writes fail instead of blocking.
	cmd := startExec(func() (int, error) { return run(pr) }, pr)
	return &outExecStream{bufio.NewWriterSize(pw, outputBufSize), pw, cmd, notClosedExitCode, false}
}

func (s *outExecStream) Close() error {
	if s.closed {
		return errDoubleClose
	}
	s.closed = true
	flushErr := s.Writer.Flush()
	if flushErr == io.ErrClosedPipe {
		// The command returned without reading all of its input.
		flushErr = nil
	}
	closeErr := s.pw.Close()
	var waitErr error
	s.exitCode, waitErr = s.cmd.wait()
	return firstError(waitErr, flushErr, closeErr)
}

func (s *outExecStream) ExitCode() int {
	return s.exitCode
}

type inExecStream struct {
	pr       *io.PipeReader
	cmd      *execCmd
	exitCode int
	closed   bool
}

func newInExecStream(run func(stdout io.Writer) (int, error)) inputStream {
	pr, pw := io.Pipe()
	// When the command returns, close the write end of the pipe so that
	// reads see the end of its output.
	cmd := startExec(func() (int, error) { return run(pw) }, pw)
	return &inExecStream{pr, cmd, notClosedExitCode, false}
}

func (s *inExecStream) Read(p []byte) (int, error) {
	return s.pr.Read(p)
}

func (s *inExecStream) Close() error {
	if s.closed {
		return errDoubleClose
	}
	s.closed = true
	// Close the read end first, so that a command that still writes
	// stops instead of blocking.
	closeErr := s.pr.Close()
	var waitErr error
	s.exitCode, waitErr = s.cmd.wait()
	return firstError(waitErr, closeErr)
}

func (s *inExecStream) ExitCode() int {
	return s.exitCode
}
