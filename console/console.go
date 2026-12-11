package console

import (
	"bytes"
	"context"
	"io"
	"slices"
	"sync"
	"unicode/utf8"
)

// The control bytes that the line discipline acts on, as stty shows them
// by default.
const (
	ctrlC     = 0x03 // intr
	ctrlD     = 0x04 // eof
	ctrlU     = 0x15 // kill
	backspace = 0x08 // erase, as some terminals send it
	del       = 0x7f // erase
)

// Console is a terminal that a host gives hail, such as xterm.js in a web
// page. The host gives it the bytes that the user types, through Input, and
// the size of the terminal, through Resize. It shows what the Console
// writes to the writer of New.
//
// A Console has two modes, as a terminal of Unix has. In raw mode, the
// line editor reads each key through Read. rline turns raw mode on and off
// through SetRaw, while it reads a line. In the other mode, the Console
// keeps a line of its own: it echoes each key, takes Backspace and Ctrl-U,
// and gives the line to Stdin after Enter. Ctrl-C then calls the function
// of SetInterrupt, as a terminal sends SIGINT. Ctrl-D at the start of a
// line ends the input of one read.
//
// A Console satisfies rline.Terminal, with Resized and SetRaw. Its methods
// can be called from any goroutine.
type Console struct {
	// out takes what the terminal shows. wmu keeps two writes apart, and
	// keeps the echo of a line before what a reader of the line writes.
	// wmu is taken before mu.
	out io.Writer
	wmu sync.Mutex

	mu   sync.Mutex
	cond *sync.Cond
	// raw is true while the line editor reads keys.
	raw bool
	// keys holds the bytes of raw mode that Read did not take yet.
	keys []byte
	// line is the line that the user types in the other mode, and lines
	// holds the lines after Enter that Stdin did not take yet.
	line, lines []byte
	// eofs counts the Ctrl-D at the start of a line that Stdin did not
	// report yet. intrs counts the Ctrl-C of the other mode, so that a
	// read of Stdin that waits when one comes returns.
	eofs, intrs int
	// closed is true after Close.
	closed bool
	// cols and rows are the size. resized gets a value when the size
	// changes.
	cols, rows int
	resized    chan struct{}
	// interrupt is called after Ctrl-C in the other mode.
	interrupt func()
	// claims holds the claims of the programs of the foreground that hold
	// the input, through Claim, the newest last. Only the newest reads the
	// keys, and Read waits while one holds the input.
	claims []*Claim
}

// New returns a Console that writes what the terminal shows to out, with a
// size of cols columns and rows rows.
func New(out io.Writer, cols, rows int) *Console {
	c := &Console{out: out, cols: cols, rows: rows, resized: make(chan struct{}, 1)}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// SetInterrupt sets the function that the Console calls when the user types
// Ctrl-C and the line editor does not read keys. The shell cancels the
// command that runs, as it does for SIGINT.
func (c *Console) SetInterrupt(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.interrupt = f
}

// Input gives the Console the bytes that the user typed. It holds c.wmu
// until the echo is written, so that a reader that takes a line writes
// after the echo of that line, as on a terminal.
func (c *Console) Input(p []byte) {
	c.wmu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.wmu.Unlock()
		return
	}
	if c.raw {
		c.keys = append(c.keys, p...)
		c.cond.Broadcast()
		c.mu.Unlock()
		c.wmu.Unlock()
		return
	}
	echo, interrupted := c.cook(p)
	f := c.interrupt
	c.mu.Unlock()
	if len(echo) > 0 {
		_, _ = c.write(echo)
	}
	c.wmu.Unlock()
	if interrupted && f != nil {
		f()
	}
}

// cook adds the bytes p to the line of the other mode, as the line
// discipline of a terminal does. It returns what to echo, and whether the
// user typed Ctrl-C. c.mu is held.
func (c *Console) cook(p []byte) ([]byte, bool) {
	var echo []byte
	interrupted := false
	for _, b := range p {
		switch b {
		case ctrlC:
			// A terminal drops the input that waits when it sends SIGINT.
			echo = append(echo, "^C"...)
			c.line, c.lines = c.line[:0], c.lines[:0]
			c.intrs++
			interrupted = true
		case ctrlD:
			if len(c.line) == 0 {
				c.eofs++
			} else {
				c.lines = append(c.lines, c.line...)
				c.line = c.line[:0]
			}
		case backspace, del:
			if len(c.line) > 0 {
				_, n := utf8.DecodeLastRune(c.line)
				c.line = c.line[:len(c.line)-n]
				echo = append(echo, "\b \b"...)
			}
		case ctrlU:
			for len(c.line) > 0 {
				_, n := utf8.DecodeLastRune(c.line)
				c.line = c.line[:len(c.line)-n]
				echo = append(echo, "\b \b"...)
			}
		case '\r', '\n':
			// A terminal turns the CR of Enter into a new line.
			c.lines = append(append(c.lines, c.line...), '\n')
			c.line = c.line[:0]
			echo = append(echo, '\n')
		default:
			c.line = append(c.line, b)
			if b < 0x20 {
				// A terminal echoes another control byte as ^ and a
				// letter.
				echo = append(echo, '^', b+'@')
			} else {
				echo = append(echo, b)
			}
		}
	}
	if len(c.lines) > 0 || c.eofs > 0 || interrupted {
		c.cond.Broadcast()
	}
	return echo, interrupted
}

// Resize sets the size of the terminal to cols columns and rows rows.
func (c *Console) Resize(cols, rows int) {
	c.mu.Lock()
	changed := cols != c.cols || rows != c.rows
	c.cols, c.rows = cols, rows
	c.mu.Unlock()
	if changed {
		select {
		case c.resized <- struct{}{}:
		default:
		}
	}
}

// Close ends the input. Each read after the input that waits returns
// io.EOF.
func (c *Console) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.cond.Broadcast()
}

// Read reads the keys of raw mode, for the line editor. It waits while
// the Console is not in raw mode. It returns io.EOF after Close.
func (c *Console) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.closed && (len(c.claims) > 0 || !c.raw || len(c.keys) == 0) {
		c.cond.Wait()
	}
	if c.raw && len(c.keys) > 0 && len(c.claims) == 0 {
		n := copy(p, c.keys)
		c.keys = c.keys[n:]
		return n, nil
	}
	return 0, io.EOF
}

// Claim is the hold of a program of the foreground on the input of a
// Console, such as an applet with a session of the terminal. The newest
// claim takes every key, as a terminal gives its input to the group of the
// foreground only. A program that runs another program, such as a guest
// that runs hail nano, keeps its claim, and its read waits until the newer
// claim ends.
type Claim struct {
	c    *Console
	once sync.Once
}

// Claim gives the input to a program of the foreground, which reads it
// with the Read of the claim, until the program calls Release. Until then,
// Read of the Console waits, so that the line editor of the shell, which
// keeps a read waiting, takes no key of the program. An older claim waits
// in the same way until this one ends.
func (c *Console) Claim() *Claim {
	cl := &Claim{c: c}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.claims = append(c.claims, cl)
	return cl
}

// Release gives the input back to the claim before this one, or to the
// line editor. A second call does nothing.
func (cl *Claim) Release() {
	cl.once.Do(func() {
		c := cl.c
		c.mu.Lock()
		defer c.mu.Unlock()
		if i := slices.Index(c.claims, cl); i >= 0 {
			c.claims = slices.Delete(c.claims, i, i+1)
		}
		c.cond.Broadcast()
	})
}

// newest reports whether cl is the newest claim. The caller holds mu.
func (cl *Claim) newest() bool {
	n := len(cl.c.claims)
	return n > 0 && cl.c.claims[n-1] == cl
}

// Read reads the keys of raw mode for the program of the claim. It waits
// while the Console is not in raw mode, so that a line that the user types
// then goes to Stdin, as for the Read of the Console. It also waits while
// a newer claim holds the input. It returns the error of ctx when ctx ends
// first, so that no read stays after the program ends, and io.EOF after
// Close or Release.
func (cl *Claim) Read(ctx context.Context, p []byte) (int, error) {
	c := cl.c
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.cond.Broadcast()
	})
	defer stop()
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		switch {
		case ctx.Err() != nil:
			return 0, ctx.Err()
		case c.closed, !slices.Contains(c.claims, cl):
			return 0, io.EOF
		case cl.newest() && c.raw && len(c.keys) > 0:
			n := copy(p, c.keys)
			c.keys = c.keys[n:]
			return n, nil
		}
		c.cond.Wait()
	}
}

// Raw reports whether the Console is in raw mode.
func (c *Console) Raw() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.raw
}

// Write writes what the terminal shows. It turns each new line into a
// carriage return and a new line, as a terminal of Unix does with its
// output, in raw mode too.
func (c *Console) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.write(p)
}

// write writes p as Write does. c.wmu is held.
func (c *Console) write(p []byte) (int, error) {
	out := p
	if bytes.IndexByte(p, '\n') >= 0 {
		out = bytes.ReplaceAll(p, []byte("\n"), []byte("\r\n"))
	}
	if _, err := c.out.Write(out); err != nil {
		return 0, err //nolint:wrapcheck // the error of the host, as a terminal gives its own
	}
	return len(p), nil
}

// Size returns the width and the height of the terminal, in characters.
func (c *Console) Size() (cols, rows int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cols, c.rows
}

// Resized returns a channel that gets a value when the size changes.
func (c *Console) Resized() <-chan struct{} {
	return c.resized
}

// SetRaw turns raw mode on or off. The input that waits goes to the new
// mode: the line editor reads the lines that the user typed ahead, and a
// key that it did not read goes to the line of the other mode.
func (c *Console) SetRaw(on bool) error {
	// c.wmu is held until the echo of the keys typed ahead is written, as
	// in Input.
	c.wmu.Lock()
	c.mu.Lock()
	if c.raw == on {
		c.mu.Unlock()
		c.wmu.Unlock()
		return nil
	}
	c.raw = on
	var echo []byte
	var interrupted bool
	if on {
		c.keys = append(append(c.keys, c.lines...), c.line...)
		c.line, c.lines = c.line[:0], c.lines[:0]
	} else if len(c.keys) > 0 {
		keys := c.keys
		c.keys = nil
		echo, interrupted = c.cook(keys)
	}
	c.cond.Broadcast()
	f := c.interrupt
	c.mu.Unlock()
	if len(echo) > 0 {
		_, _ = c.write(echo)
	}
	c.wmu.Unlock()
	if interrupted && f != nil {
		f()
	}
	return nil
}

// Stdin returns the reader of the lines that the user types while the line
// editor does not read keys, for descriptor 0 of the shell. A read returns
// at most one line. It returns 0 and io.EOF once for each Ctrl-D at the
// start of a line, when Ctrl-C comes while it waits, and after Close.
func (c *Console) Stdin() io.Reader {
	return stdin{c}
}

// stdin is the reader of Stdin.
type stdin struct {
	c *Console
}

// Read satisfies io.Reader.
func (s stdin) Read(p []byte) (int, error) {
	c := s.c
	c.mu.Lock()
	defer c.mu.Unlock()
	intrs := c.intrs
	for !c.closed && len(c.lines) == 0 && c.eofs == 0 && c.intrs == intrs {
		c.cond.Wait()
	}
	if len(c.lines) > 0 {
		end := len(c.lines)
		if i := bytes.IndexByte(c.lines, '\n'); i >= 0 {
			end = i + 1
		}
		n := copy(p, c.lines[:end])
		c.lines = c.lines[n:]
		return n, nil
	}
	if c.eofs > 0 && c.intrs == intrs {
		c.eofs--
	}
	return 0, io.EOF
}
