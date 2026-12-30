package applet

import (
	"io"
	"os"
	"sync/atomic"
)

// OutputEnder is a writer that wants to know the end of an output. A runner
// calls OutputEnd when the program and each process that holds the output
// closed it, which can be before the program ends.
type OutputEnder interface {
	io.Writer
	OutputEnd()
}

// outputCopy copies an output of a program from its pipe to a writer.
type outputCopy struct {
	from *os.File
	to   io.Writer
	// left is true after leave.
	left atomic.Bool
}

// maxPipe is the most bytes that a pipe holds. The kernel of Linux allows no
// larger pipe to a program without privileges, and the other systems have
// smaller ones.
const maxPipe = 1 << 20

// run copies until the pipe ends, or until leave ends the copy.
func (c *outputCopy) run() {
	defer func() {
		_ = c.from.Close()
		if e, ok := c.to.(OutputEnder); ok {
			e.OutputEnd()
		}
	}()
	_, err := io.Copy(c.to, c.from)
	if !c.left.Load() || err == nil {
		return
	}
	// leave woke the read. What the program wrote is in the pipe now. The
	// limit holds for a process that goes on to write.
	buf := make([]byte, 32*1024)
	for n := 0; n < maxPipe; {
		k, err := readReady(c.from, buf)
		if k > 0 {
			if _, werr := c.to.Write(buf[:k]); werr != nil {
				return
			}
			n += k
		}
		if k <= 0 || err != nil {
			return
		}
	}
}

// leave ends the copy after what the pipe holds now.
func (c *outputCopy) leave() {
	c.left.Store(true)
	wakeRead(c.from)
}
