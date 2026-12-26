package client

import (
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/term"
)

// console is the terminal of a client that keeps it, because its system cannot
// pass an open one to the server (D103).
type console interface {
	// Size returns the size.
	Size() (term.Size, error)
	// Start gives the console the raw modes, and Stop gives back the old ones.
	// Stop ends a Read with an error.
	Start() error
	Stop() error
	// Read waits for input or for a new size.
	Read() (data []byte, resized bool, err error)
	Write(b []byte) (int, error)
	Close() error
}

// consoleState is what the client knows about its console.
type consoleState struct {
	console
	size term.Size
	// stop ends the goroutine that reads, and done says that it ended. Both are
	// nil when none runs.
	stop, done chan struct{}
}

// consoleRead is the event of a read of the console.
type consoleRead struct {
	data    []byte
	resized bool
}

// useConsole tells the server that the client keeps its terminal.
func (c *client) useConsole(d console) {
	size, err := d.Size()
	if err != nil {
		c.Log.Printf("%v", err) // the server takes a size of its own
	}
	c.console = &consoleState{console: d, size: size}
	c.send(proto.TypeIdentifyConsole, proto.ConsoleSize(size).Append(nil))
}

// handleConsole handles a message of the server for the console.
func (c *client) handleConsole(m proto.Message) error {
	if c.console == nil {
		return proto.ErrData
	}
	switch m.Type {
	case proto.TypeConsoleStart:
		c.startConsole()
	case proto.TypeConsoleStop:
		c.stopConsole()
	case proto.TypeConsoleOutput:
		if len(m.Data) == 0 {
			return proto.ErrData
		}
		if _, err := c.console.Write(m.Data); err != nil {
			c.Log.Printf("%v", err)
		}
		// Output that got lost must not stop the server either.
		c.send(proto.TypeConsoleWritten, proto.Int(int32(len(m.Data)))) //nolint:gosec // a message is small
	default:
		return proto.ErrData
	}
	return nil
}

func (c *client) startConsole() {
	s := c.console
	if s.stop != nil {
		return
	}
	if err := s.Start(); err != nil {
		c.Log.Printf("%v", err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	s.stop, s.done = stop, done
	go func() {
		defer close(done)
		for {
			data, resized, err := s.Read()
			if err != nil {
				return
			}
			select {
			case c.events <- consoleRead{data, resized}:
			case <-stop:
				return
			}
		}
	}()
	c.checkConsoleSize() // it can have changed before the start
}

// stopConsole gives the console back. After it, no goroutine takes the input
// from the next program.
func (c *client) stopConsole() {
	s := c.console
	if s == nil || s.stop == nil {
		return
	}
	close(s.stop)
	if err := s.Stop(); err != nil {
		c.Log.Printf("%v", err)
	}
	<-s.done
	s.stop, s.done = nil, nil
}

func (c *client) closeConsole() {
	if c.console == nil {
		return
	}
	c.stopConsole()
	if err := c.console.Close(); err != nil {
		c.Log.Printf("%v", err)
	}
	c.console = nil
}

// consoleRead gives the input to the server.
func (c *client) consoleRead(ev consoleRead) {
	if c.console == nil || c.console.stop == nil {
		return // it is from before the stop
	}
	for b := ev.data; len(b) > 0; {
		n := min(len(b), imsg.MaxData)
		c.send(proto.TypeConsoleInput, b[:n])
		b = b[n:]
	}
	if ev.resized {
		c.checkConsoleSize()
	}
}

func (c *client) checkConsoleSize() {
	s := c.console
	size, err := s.Size()
	if err != nil || size == s.size {
		return
	}
	s.size = size
	c.send(proto.TypeConsoleSize, proto.ConsoleSize(size).Append(nil))
	c.send(proto.TypeResize, nil)
}
