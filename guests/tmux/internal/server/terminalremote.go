package server

import (
	"fmt"

	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/term"
)

// maxRemoteInput is the most input of a client that can wait for a read.
const maxRemoteInput = 1 << 20

// remoteTerminal is a terminal that the client keeps, because its system cannot
// pass an open one through a socket (D103). The client sends the input and the
// size, and it writes the output.
type remoteTerminal struct {
	client             *client
	shape              term.Size
	readable, writable func()

	// input waits for a read. The client sends none before the start.
	input            []byte
	reading, writing bool
	// waiting is the number of bytes that the client did not write yet.
	waiting int
	closed  bool
}

func (t *remoteTerminal) size() (term.Size, error)       { return t.shape, nil }
func (t *remoteTerminal) canSuspend() bool               { return false }
func (t *remoteTerminal) close()                         { t.closed = true }
func (t *remoteTerminal) original() (*term.Modes, error) { return nil, nil } //nolint:nilnil // there are none
func (t *remoteTerminal) erase() byte                    { return 0 }

func (t *remoteTerminal) setRaw() error {
	t.input = nil
	t.client.send(proto.TypeConsoleStart, nil)
	return nil
}

// restore does nothing. The console must still know the sequences in the last
// output.
func (t *remoteTerminal) restore() error { return nil }

func (t *remoteTerminal) release() error {
	t.reading = false
	t.client.send(proto.TypeConsoleStop, nil)
	return nil
}

func (t *remoteTerminal) waitReadable() {
	if t.reading {
		return
	}
	t.reading = true
	if len(t.input) > 0 {
		t.client.srv.post(t.giveInput)
	}
}

func (t *remoteTerminal) giveInput() {
	if t.reading && !t.closed && len(t.input) > 0 {
		t.reading = false
		t.readable()
	}
}

func (t *remoteTerminal) waitWritable() {
	if t.waiting < proto.ConsoleWindow {
		t.client.srv.post(func() { t.writing = true; t.takeOutput() })
		return
	}
	t.writing = true
}

func (t *remoteTerminal) takeOutput() {
	if t.writing && !t.closed && t.waiting < proto.ConsoleWindow {
		t.writing = false
		t.writable()
	}
}

func (t *remoteTerminal) read(b []byte) (n int, again bool, err error) {
	n = copy(b, t.input)
	t.input = t.input[n:]
	return n, n == 0, nil
}

func (t *remoteTerminal) write(b []byte) (n int, again bool, err error) {
	n = min(len(b), proto.ConsoleWindow-t.waiting)
	if n <= 0 {
		return 0, len(b) > 0, nil
	}
	t.writeNow(b[:n])
	return n, false, nil
}

func (t *remoteTerminal) writeNow(b []byte) {
	t.waiting += len(b)
	for len(b) > 0 {
		n := min(len(b), imsg.MaxData)
		t.client.send(proto.TypeConsoleOutput, append([]byte(nil), b[:n]...))
		b = b[n:]
	}
}

// receive handles a message of the client.
func (t *remoteTerminal) receive(m proto.Message) error {
	switch m.Type {
	case proto.TypeConsoleSize:
		size, err := proto.ParseConsoleSize(m.Data)
		if err != nil {
			return fmt.Errorf("reading the size: %w", err)
		}
		t.shape = term.Size(size)
	case proto.TypeConsoleInput:
		if len(t.input)+len(m.Data) > maxRemoteInput {
			return fmt.Errorf("%d bytes of input wait: %w", len(t.input), proto.ErrData)
		}
		// Input that nobody waits for is from before the last stop.
		if t.reading {
			t.input = append(t.input, m.Data...)
			t.giveInput()
		} else if t.client.tty.isStarted() {
			t.input = append(t.input, m.Data...)
		}
	case proto.TypeConsoleWritten:
		n, err := proto.ParseInt(m.Data)
		if err != nil {
			return fmt.Errorf("reading a number: %w", err)
		}
		if n <= 0 || int(n) > t.waiting {
			return fmt.Errorf("%d bytes written of %d: %w", n, t.waiting, proto.ErrData)
		}
		t.waiting -= int(n)
		t.takeOutput()
	default:
		return proto.ErrData
	}
	return nil
}
