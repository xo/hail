package server

import (
	"github.com/xo/hail/guests/tmux/internal/term"
)

// terminalDevice is the terminal of a client as the server uses it. None of the
// methods waits.
type terminalDevice interface {
	terminalModes
	terminalData

	// size returns the size of the terminal.
	size() (term.Size, error)
	// canSuspend reports whether the client can give the terminal to the
	// program that started it and take it back later.
	canSuspend() bool
	// close ends the use of the terminal.
	close()
}

// terminalModes changes who has the terminal.
type terminalModes interface {
	// original returns the modes that the terminal has now, for new panes. It
	// can return nil when there are none.
	original() (*term.Modes, error)
	// erase returns the character of the backspace key, or 0.
	erase() byte
	// setRaw takes the terminal for the server.
	setRaw() error
	// restore gives back the modes from before. The server can still write the
	// last output, and release comes after it.
	restore() error
	release() error
}

// terminalData reads and writes.
type terminalData interface {
	// waitReadable calls the first function of the device once when there is
	// input, and waitWritable the second one when the terminal takes output.
	waitReadable()
	waitWritable()
	// read reads what is there. again says that there is nothing.
	read(b []byte) (n int, again bool, err error)
	// write writes as much as the terminal takes. again says that it takes
	// nothing now.
	write(b []byte) (n int, again bool, err error)
	// writeNow writes b at once (tty_raw). It can give up.
	writeNow(b []byte)
}
