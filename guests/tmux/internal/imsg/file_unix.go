//go:build unix && !wasip2

package imsg

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// receive reads once into b. It returns the file that came with the bytes, or
// nil. As imsg does, it takes one file for each read and closes any other.
func (c *Conn) receive(b []byte) (int, *os.File, error) {
	// The space for a few more files lets this code close them. A kernel
	// can otherwise leave them open in this process.
	oob := make([]byte, unix.CmsgSpace(4*8))
	n, oobn, _, _, err := c.conn.ReadMsgUnix(b, oob)
	f := firstFile(oob[:oobn])
	switch {
	case err != nil && !errors.Is(err, io.EOF):
		return 0, f, fmt.Errorf("reading a frame: %w", err)
	case err != nil || n == 0:
		return 0, f, io.EOF
	}
	return n, f, nil
}

// firstFile returns the first file of the control data oob, and closes the
// others.
func firstFile(oob []byte) *os.File {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil
	}
	var file *os.File
	for _, m := range msgs {
		fds, err := unix.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if file != nil {
				_ = unix.Close(fd)
				continue
			}
			file = os.NewFile(uintptr(fd), "received")
		}
	}
	return file
}

// sendFile sends the start of b with the file f, and returns how many bytes
// it sent.
func (c *Conn) sendFile(b []byte, f *os.File) (int, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("reading the descriptor of %s: %w", f.Name(), err)
	}
	// The method Fd of a file changes its mode to blocking, and the other
	// side shares that mode. Control does not.
	var n int
	var werr error
	err = raw.Control(func(fd uintptr) {
		n, _, werr = c.conn.WriteMsgUnix(b, unix.UnixRights(int(fd)), nil)
	})
	if err = errors.Join(err, werr); err != nil {
		return 0, fmt.Errorf("sending %s: %w", f.Name(), err)
	}
	return n, nil
}
