package rsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// The exit statuses, with the numbers of the manual.
const (
	exitOK          = 0
	exitUsage       = 1
	exitProtocol    = 2
	exitSelect      = 3
	exitUnsupported = 4
	exitStart       = 5
	exitSocket      = 10
	exitFile        = 11
	exitStream      = 12
	exitMessage     = 13
	exitIPC         = 14
	exitSignal      = 20
	exitWait        = 21
	exitPartial     = 23
	exitVanished    = 24
	exitDelLimit    = 25
	exitTimeout     = 30
	exitConTimeout  = 35
)

// exitTexts holds what each status means, for the last line of a run that
// failed.
var exitTexts = map[int]string{
	exitUsage:       "syntax or usage error",
	exitProtocol:    "protocol incompatibility",
	exitSelect:      "errors selecting input/output files, dirs",
	exitUnsupported: "requested action not supported",
	exitStart:       "error starting client-server protocol",
	exitSocket:      "error in socket IO",
	exitFile:        "error in file IO",
	exitStream:      "error in rsync protocol data stream",
	exitMessage:     "errors with program diagnostics",
	exitIPC:         "error in IPC code",
	exitSignal:      "received SIGINT, SIGTERM, or SIGHUP",
	exitWait:        "waitpid() failed",
	exitPartial:     "some files/attrs were not transferred (see previous errors)",
	exitVanished:    "some files vanished before they could be transferred",
	exitDelLimit:    "the --max-delete limit stopped deletions",
	exitTimeout:     "timeout in data send/receive",
	exitConTimeout:  "timeout waiting for daemon connection",
}

// exitError is an error that ends the run with the status code.
type exitError struct {
	code int
	text string
	err  error
	// closed is true when the other side went away. The status of the
	// program that connects then says more.
	closed bool
	// told is true when a message was already printed.
	told bool
	// silent is true when the meaning of the status was printed too.
	silent bool
}

func (e *exitError) Error() string { return e.text }

func (e *exitError) Unwrap() error { return e.err }

// usageError returns the error of a wrong command line.
func usageError(format string, args ...any) error {
	return &exitError{code: exitUsage, text: fmt.Sprintf(format, args...)}
}

// asExit returns err as an exitError.
func asExit(err error) *exitError {
	if e, ok := errors.AsType[*exitError](err); ok {
		return e
	}
	if errors.Is(err, context.Canceled) {
		return &exitError{code: exitSignal, told: true, err: err}
	}
	return &exitError{code: exitStream, text: err.Error(), err: err}
}

// reason returns the text of a system error with its number, as rsync prints
// it.
func reason(err error) string {
	err = applet.Unwrap(err)
	text := applet.ErrorText(err)
	if n, ok := errors.AsType[syscall.Errno](err); ok && !strings.Contains(text, "(") {
		return fmt.Sprintf("%s (%d)", text, int(n))
	}
	return text
}

// isPipe reports whether err says that nobody reads the stream.
func isPipe(err error) bool {
	return applet.IsPipe(err) || errors.Is(err, fs.ErrClosed) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, syscall.ECONNRESET)
}

// notExist reports whether err says that a name is not there.
func notExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
