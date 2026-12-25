package imsg

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// receive reads once into b. A socket of Windows carries no file.
func (c *Conn) receive(b []byte) (int, *os.File, error) {
	n, err := c.conn.Read(b)
	switch {
	case errors.Is(err, io.EOF):
		return 0, nil, io.EOF
	case err != nil:
		return 0, nil, fmt.Errorf("reading a frame: %w", err)
	}
	return n, nil, nil
}

// sendFile fails, because a socket of Windows carries no file.
func (c *Conn) sendFile(_ []byte, f *os.File) (int, error) {
	return 0, fmt.Errorf("sending %s: %w", f.Name(), ErrNoFiles)
}
