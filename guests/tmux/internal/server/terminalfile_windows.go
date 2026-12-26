package server

import (
	"errors"
	"os"

	"github.com/xo/hail/guests/tmux/internal/term"
)

var errNoTerminalFile = errors.New("the server cannot hold a terminal on Windows")

// newTerminalFile fails, because a process of Windows cannot pass an open
// terminal through a socket (D103). The client keeps it, see remoteTerminal.
func newTerminalFile(*server, *os.File, *term.Modes, func(), func()) (terminalDevice, error) {
	return nil, errNoTerminalFile
}
