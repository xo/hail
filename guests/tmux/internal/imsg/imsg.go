// Package imsg reads and writes the frames of imsg, which a client and a
// server of tmux exchange over a Unix socket (D103).
//
// A frame is a header of four numbers of 32 bits in the byte order of the
// host, and then the data. On Unix, a frame can carry an open file.
package imsg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"
)

const (
	// HeaderSize is the size of the header of a frame.
	HeaderSize = 16
	// MaxSize is the largest size of a frame, with its header.
	MaxSize = 16384
	// MaxData is the most data that one frame holds.
	MaxData = MaxSize - HeaderSize

	// fileMark is the bit of the length that marks a frame with a file.
	fileMark = 1 << 31

	// readSize is how much one read takes, as IBUF_READ_SIZE of imsg.
	readSize = 65535
)

var (
	// ErrSize is the error of a frame whose length is not possible.
	ErrSize = errors.New("the size of the frame is out of range")
	// ErrNoFiles is the error of a system that cannot send an open file.
	ErrNoFiles = errors.New("this system cannot send an open file")
)

// Message is one frame.
type Message struct {
	Type uint32
	ID   uint32
	PID  uint32
	Data []byte

	// File is the open file that came with the frame, or nil. The receiver
	// closes it.
	File *os.File
}

// Conn is a connection that carries frames. One goroutine can read while
// others write.
type Conn struct {
	conn *net.UnixConn

	// State of the reader.
	buf   []byte
	rest  []byte
	frame *partial
	file  *os.File

	wmu sync.Mutex
}

// partial is a frame whose header arrived.
type partial struct {
	msg  Message
	size int
}

// NewConn returns a Conn that uses c.
func NewConn(c *net.UnixConn) *Conn {
	return &Conn{conn: c, buf: make([]byte, readSize)}
}

// Read returns the next frame. It returns io.EOF when the other side closed
// the connection, also inside a frame, because tmux treats both the same.
func (c *Conn) Read() (Message, error) {
	for {
		m, ok, err := c.next()
		if err != nil {
			return Message{}, err
		}
		if ok {
			return m, nil
		}
		// The file of a read belongs to a frame whose header starts in that
		// read. Without such a frame, nobody asks for it.
		if len(c.rest) == 0 {
			c.dropFile()
		}
		n, f, err := c.receive(c.buf)
		if f != nil {
			c.dropFile()
			c.file = f
		}
		if err != nil {
			c.dropFile()
			return Message{}, err
		}
		c.rest = append(c.rest, c.buf[:n]...)
	}
}

// next takes a frame from the bytes that arrived. It returns false when it
// needs more bytes.
func (c *Conn) next() (Message, bool, error) {
	if c.frame == nil {
		if len(c.rest) < HeaderSize {
			return Message{}, false, nil
		}
		order := binary.NativeEndian
		length := order.Uint32(c.rest[4:])
		size := int(length &^ fileMark)
		if size < HeaderSize || size > MaxSize {
			return Message{}, false, fmt.Errorf("reading a frame of %d bytes: %w", size, ErrSize)
		}
		c.frame = &partial{size: size - HeaderSize, msg: Message{
			Type: order.Uint32(c.rest),
			ID:   order.Uint32(c.rest[8:]),
			PID:  order.Uint32(c.rest[12:]),
		}}
		if length&fileMark != 0 {
			c.frame.msg.File, c.file = c.file, nil
		}
		c.rest = c.rest[HeaderSize:]
	}
	if len(c.rest) < c.frame.size {
		return Message{}, false, nil
	}
	m := c.frame.msg
	m.Data = append([]byte(nil), c.rest[:c.frame.size]...)
	c.rest = c.rest[c.frame.size:]
	c.frame = nil
	return m, true, nil
}

// dropFile closes a file that no frame took.
func (c *Conn) dropFile() {
	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
}

// Write sends the frame m. It does not close m.File.
func (c *Conn) Write(m Message) error {
	if len(m.Data) > MaxData {
		return fmt.Errorf("writing a frame with %d bytes of data: %w", len(m.Data), ErrSize)
	}
	length := uint32(HeaderSize + len(m.Data))
	if m.File != nil {
		length |= fileMark
	}
	order := binary.NativeEndian
	b := make([]byte, 0, HeaderSize+len(m.Data))
	b = order.AppendUint32(b, m.Type)
	b = order.AppendUint32(b, length)
	b = order.AppendUint32(b, m.ID)
	b = order.AppendUint32(b, m.PID)
	b = append(b, m.Data...)

	c.wmu.Lock()
	defer c.wmu.Unlock()
	if m.File != nil {
		n, err := c.sendFile(b, m.File)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	if len(b) == 0 {
		return nil
	}
	if _, err := c.conn.Write(b); err != nil {
		return fmt.Errorf("writing a frame: %w", err)
	}
	return nil
}

// SyscallConn gives access to the socket, for a caller that asks the system who
// is at the other end.
func (c *Conn) SyscallConn() (syscall.RawConn, error) {
	return c.conn.SyscallConn() //nolint:wrapcheck // the caller asks package net
}

// Close closes the connection. A Read that waits then returns an error.
func (c *Conn) Close() error {
	if err := c.conn.Close(); err != nil {
		return fmt.Errorf("closing the connection: %w", err)
	}
	return nil
}
