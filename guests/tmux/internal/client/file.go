package client

import (
	"errors"
	"io"
	"os"
	"sync"
	"syscall"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/proto"
)

// maxRead is how much data of a file goes into one message.
const maxRead = imsg.MaxData - 4

// file is a file that the server reads or writes through the client.
type file struct {
	stream int32
	f      *os.File
	// own is set when the client opened f, or gives it to one stream only.
	own bool

	// left is how many bytes wait for the disk or the pipe.
	left   int
	closed bool
	err    error
	out    *writer
}

// fileRead is the event of data, or of the end, of a file that the server
// reads.
type fileRead struct {
	file *file
	data []byte
	err  error
}

// fileWritten is the event of data that a file took.
type fileWritten struct {
	file *file
	n    int
	err  error
}

// writer writes to a file in a goroutine of its own, so that a full pipe does
// not stop the client.
type writer struct {
	mu   sync.Mutex
	cond *sync.Cond
	data []byte
	end  bool
}

func newWriter() *writer {
	w := &writer{}
	w.cond = sync.NewCond(&w.mu)
	return w
}

func (w *writer) add(b []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.data = append(w.data, b...)
	w.cond.Signal()
}

func (w *writer) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.end = true
	w.cond.Signal()
}

// next waits for data. It returns nothing at the end.
func (w *writer) next() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	for len(w.data) == 0 && !w.end {
		w.cond.Wait()
	}
	b := w.data
	w.data = nil
	return b
}

// use returns the standard stream want for a file of the server. The server
// can use a stream one time only, except in control mode.
func (c *client) use(fd int32) (*file, error) {
	control := c.Flags&flags.Control != 0
	var f *os.File
	switch fd {
	case 0:
		if c.stdinUsed {
			return nil, syscall.EBADF
		}
		c.stdinUsed = !control
		f = c.Stdin
	case 1:
		f = c.Stdout
	case 2:
		f = c.Stderr
	default:
		return nil, syscall.EBADF
	}
	return &file{f: f, own: !control}, nil
}

func (f *file) close() error {
	if !f.own || f.f == nil {
		return nil
	}
	err := f.f.Close()
	f.f = nil
	if errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err //nolint:wrapcheck // only its number goes to the server
}

func (c *client) readOpen(data []byte) error {
	o, err := proto.ParseReadOpen(data)
	if err != nil {
		return err
	}
	f, err := c.open(o, syscall.O_RDONLY, 0)
	if err != nil {
		c.send(proto.TypeReadDone, proto.StreamError(o.Stream, int32(cerr.Number(err))))
		return nil
	}
	go func(src *os.File) {
		for {
			b := make([]byte, maxRead)
			n, err := src.Read(b)
			if n > 0 {
				c.events <- fileRead{file: f, data: b[:n]}
			}
			if err != nil {
				c.events <- fileRead{file: f, err: err}
				return
			}
		}
	}(f.f)
	return nil
}

// open opens the file of o and remembers it. A stream that is in use is an
// error, as in tmux.
func (c *client) open(o proto.Open, mode int, stream0 int32) (*file, error) {
	if c.files[o.Stream] != nil {
		return nil, syscall.EBADF
	}
	var f *file
	if o.FD == -1 {
		opened, err := os.OpenFile(o.Path, mode|nonblock, 0o644)
		if err != nil {
			return nil, err //nolint:wrapcheck // only its number goes to the server
		}
		f = &file{f: opened, own: true}
	} else {
		// A read takes the standard input, and a write one of the others.
		if (o.FD == 0) != (stream0 == 0) {
			return nil, syscall.EBADF
		}
		var err error
		if f, err = c.use(o.FD); err != nil {
			return nil, err
		}
	}
	f.stream = o.Stream
	c.files[o.Stream] = f
	return f, nil
}

func (c *client) fileRead(ev fileRead) {
	if c.files[ev.file.stream] != ev.file {
		return // canceled
	}
	if ev.err == nil {
		c.send(proto.TypeRead, proto.Stream(ev.file.stream, ev.data))
		return
	}
	var number syscall.Errno
	if !errors.Is(ev.err, io.EOF) {
		number = syscall.EIO
	}
	c.readDone(ev.file, number)
}

func (c *client) readDone(f *file, number syscall.Errno) {
	c.send(proto.TypeReadDone, proto.StreamError(f.stream, int32(number)))
	delete(c.files, f.stream)
	_ = f.close()
}

// find returns the file of a stream that the server names.
func (c *client) find(stream int32) (*file, error) {
	if f := c.files[stream]; f != nil {
		return f, nil
	}
	return nil, errStream
}

var errStream = errors.New("unknown stream number")

func (c *client) readCancel(data []byte) error {
	stream, _, err := proto.ParseStream(data)
	if err != nil {
		return err
	}
	f, err := c.find(stream)
	if err != nil {
		return err
	}
	c.readDone(f, 0)
	return nil
}

func (c *client) writeOpen(data []byte) error {
	o, err := proto.ParseWriteOpen(data)
	if err != nil {
		return err
	}
	f, err := c.open(o, int(o.Flags)|os.O_WRONLY|os.O_CREATE, 1)
	c.send(proto.TypeWriteReady, proto.StreamError(o.Stream, int32(cerr.Number(err))))
	if err != nil {
		return nil //nolint:nilerr // the server has the error
	}
	f.out = newWriter()
	go func(dst *os.File) {
		for {
			b := f.out.next()
			if len(b) == 0 {
				return
			}
			_, err := dst.Write(b)
			c.events <- fileWritten{f, len(b), err}
			if err != nil {
				return
			}
		}
	}(f.f)
	return nil
}

func (c *client) write(data []byte) error {
	stream, b, err := proto.ParseStream(data)
	if err != nil {
		return err
	}
	f, err := c.find(stream)
	if err != nil {
		return err
	}
	if f.out != nil && f.err == nil && len(b) > 0 {
		f.left += len(b)
		f.out.add(b)
	}
	return nil
}

func (c *client) writeClose(data []byte) error {
	stream, _, err := proto.ParseStream(data)
	if err != nil {
		return err
	}
	f, err := c.find(stream)
	if err != nil {
		return err
	}
	f.closed = true
	if f.left == 0 {
		c.writeDone(f)
	}
	return nil
}

func (c *client) writeDone(f *file) {
	if f.out != nil {
		f.out.stop()
	}
	if err := f.close(); err != nil && f.err == nil {
		f.err = err
	}
	c.send(proto.TypeWriteDone, proto.StreamError(f.stream, int32(cerr.Number(f.err))))
	delete(c.files, f.stream)
	if c.exiting {
		c.finish()
	}
}

func (c *client) fileWritten(ev fileWritten) {
	f := ev.file
	f.left -= ev.n
	if ev.err != nil {
		f.err, f.left = ev.err, 0
		_ = f.close()
	}
	switch {
	case f.closed && f.left == 0:
		c.writeDone(f)
	case ev.err != nil && f.stream == 1 && !c.attached && c.Flags&flags.Control == 0:
		// Nobody reads the output of the command, so the client ends.
		if !errors.Is(ev.err, syscall.EPIPE) {
			c.status = 1
		}
		c.exiting, c.done = true, true
	case c.exiting:
		c.finish()
	}
}
