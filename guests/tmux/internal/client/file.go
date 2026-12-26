package client

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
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
// not stop the client. The standard output and the standard error share one
// writer when they are the same file, so that their data keeps its order, as in
// tmux.
type writer struct {
	mu   sync.Mutex
	cond *sync.Cond
	data []chunk
	end  bool

	// files is how many open files use the writer. Only the client uses it.
	files int
}

// chunk is data that waits for its file.
type chunk struct {
	file *file
	dst  *os.File
	data []byte
}

func newWriter() *writer {
	w := &writer{}
	w.cond = sync.NewCond(&w.mu)
	return w
}

func (w *writer) add(c chunk) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.data = append(w.data, c)
	w.cond.Signal()
}

func (w *writer) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.end = true
	w.cond.Signal()
}

// next waits for data. It returns nothing at the end.
func (w *writer) next() []chunk {
	w.mu.Lock()
	defer w.mu.Unlock()
	for len(w.data) == 0 && !w.end {
		w.cond.Wait()
	}
	c := w.data
	w.data = nil
	return c
}

// run writes the data in its order until the writer stops, and sends an event
// for each part. After an error, it drops the rest of the data of that file.
func (w *writer) run(events chan<- any) {
	failed := make(map[*file]bool)
	for chunks := w.next(); len(chunks) > 0; chunks = w.next() {
		for _, c := range chunks {
			if failed[c.file] {
				continue
			}
			_, err := c.dst.Write(c.data)
			failed[c.file] = err != nil
			events <- fileWritten{c.file, len(c.data), err}
		}
	}
}

// writerFor returns the writer of a file that the client opened for fd, which
// is -1 for a file that is not a standard stream. Two streams of one file share
// a writer.
func (c *client) writerFor(fd int32) *writer {
	if fd == 2 && sameFile(c.Stdout, c.Stderr) {
		fd = 1
	}
	if fd != -1 {
		if w := c.writers[fd]; w != nil && w.files > 0 {
			w.files++
			return w
		}
	}
	w := newWriter()
	w.files = 1
	if fd != -1 {
		c.writers[fd] = w
	}
	go w.run(c.events)
	return w
}

// sameFile says whether two files are the same one. Windows gives no identity
// for a console, and a process has only one.
func sameFile(a, b *os.File) bool {
	if a == nil || b == nil {
		return false
	}
	x, err := a.Stat()
	if err != nil {
		return false
	}
	y, err := b.Stat()
	if err != nil {
		return false
	}
	console := runtime.GOOS == "windows" && x.Mode()&y.Mode()&os.ModeCharDevice != 0
	return console || os.SameFile(x, y)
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
	f.out = c.writerFor(o.FD)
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
		f.out.add(chunk{f, f.f, bytes.Clone(b)})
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
		if f.out.files--; f.out.files == 0 {
			f.out.stop()
		}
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
