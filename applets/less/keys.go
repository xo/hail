package less

import (
	"context"
	"io"
	"io/fs"
	"runtime"
	"time"

	"github.com/xo/hail/applet"
)

// keyboard reads the keys of less through a session of the terminal
// (W128). A wait for a key ends when the context of the applet ends, and
// the session gives the resizes, the stops and the resumes of the terminal
// to the same loop.
//
// less reads its keys from /dev/tty, on Windows from the console when it
// cannot open /dev/tty, and then from the standard error. It reads the
// terminal only when it waits for a key, so a key that less does not take yet
// stays in the terminal.
type keyboard struct {
	// sess is the session of the terminal, or nil when less has no keys.
	sess *applet.Session
	// file is the terminal that less opened, or nil.
	file io.Closer
	// buf holds the bytes of the last read that less did not take yet.
	buf []byte
	// raw says that the terminal is in the raw mode of less.
	raw bool
	// ended says that the keys ended, and status is then the status of
	// the end of less.
	ended  bool
	status int
}

// The status of less when its keys end: 15 when the terminal hangs up in
// the raw mode, and 1 when it cannot be read, as less ends.
const (
	statusHangup = 15
	statusNoKeys = 1
)

// The results of a wait for a key.
const (
	// keyByte is a byte of a key.
	keyByte = iota
	// keyTimeout says that the time of the wait passed.
	keyTimeout
	// keyEnded says that the keys ended.
	keyEnded
	// keyCanceled says that the context of the wait ended.
	keyCanceled
	// keyRedraw says that the screen needs to be drawn again, after a
	// resize or a resume.
	keyRedraw
)

// conIn is the console of the process on Windows.
const conIn = `\\.\CONIN$`

// openConsole opens the console of the process on Windows. It returns nil on
// another system, and when the files of inv are not those of Windows, as in a
// test.
func openConsole(inv *applet.Invocation) fs.File {
	if runtime.GOOS != "windows" {
		return nil
	}
	f, err := inv.Open(conIn)
	if err != nil {
		return nil
	}
	if c, ok := inv.Host.Terms.(applet.TerminalChecker); !ok || !c.IsTerminal(f) {
		_ = f.Close()
		return nil
	}
	return f
}

// openKeyboard opens the terminal of the keys of inv and its session.
func openKeyboard(inv *applet.Invocation) *keyboard {
	k := &keyboard{status: statusNoKeys}
	var src any
	if f, err := inv.Open("/dev/tty"); err == nil {
		src, k.file = f, f
	} else if f := openConsole(inv); f != nil {
		src, k.file = f, f
	} else if r, ok := inv.Stderr.(io.Reader); ok {
		src = r
	}
	if src == nil {
		k.ended = true
		return k
	}
	sess, err := inv.OpenSession(src, inv.Stdout)
	if err != nil {
		k.ended = true
		return k
	}
	k.sess = sess
	return k
}

// setRaw puts the terminal in the raw mode, as less does after it opened
// its first file. Before, a read of a key waits for a whole line. The keys
// of the signals reach less as keys, as less gets SIGINT, and Ctrl-Z stops
// less through the session. Ctrl-S and Ctrl-Q keep the flow control of
// the terminal, as under less.
func (k *keyboard) setRaw() {
	if k.sess == nil {
		return
	}
	if k.sess.SetMode(applet.Mode{Suspend: true, Flow: true}) == nil {
		k.raw = true
	}
}

// close ends the session, which gives the terminal back its mode.
func (k *keyboard) close() {
	if k.sess != nil {
		_ = k.sess.Close()
		k.sess = nil
	}
	if k.file != nil {
		_ = k.file.Close()
		k.file = nil
	}
}

// nextKey waits for the next byte of the keys, for at most d when d is not
// negative, until ctx ends. A resize and a resume draw the screen again
// later, and a stop leaves the screen first. With redraw, nextKey returns
// keyRedraw after a resize or a resume, so that the loop of the commands
// draws the screen at once.
func (p *pager) nextKey(ctx context.Context, d time.Duration, redraw bool) (byte, int) {
	k := p.kb
	for range 1 << 20 {
		if len(k.buf) > 0 {
			c := k.buf[0]
			k.buf = k.buf[1:]
			return c, keyByte
		}
		if k.ended || k.sess == nil {
			return 0, keyEnded
		}
		ev, err := k.sess.Next(ctx, d)
		if err != nil {
			if ctx.Err() != nil {
				return 0, keyCanceled
			}
			k.ended = true
			return 0, keyEnded
		}
		switch ev.Kind {
		case applet.EventInput:
			k.buf = append(k.buf[:0], ev.Input...)
		case applet.EventTimeout:
			return 0, keyTimeout
		case applet.EventHangup:
			k.ended = true
			if k.raw {
				k.status = statusHangup
			}
			return 0, keyEnded
		case applet.EventResize:
			p.resize(ev.Size)
			if redraw {
				return 0, keyRedraw
			}
		case applet.EventStop:
			p.leaveScreen()
		case applet.EventResume:
			p.enterScreen()
			if redraw {
				return 0, keyRedraw
			}
		}
	}
	return 0, keyEnded
}

// resize takes the size ws of the window, as less does on SIGWINCH, and
// draws the screen again before the next prompt.
func (p *pager) resize(ws applet.WinSize) {
	rows, cols := max(int(ws.Rows), 2), int(ws.Cols)
	if ws.Rows == 0 || cols == 0 || rows == p.rows && cols == p.cols {
		return
	}
	top := p.table[0]
	p.rows, p.cols = rows, cols
	p.table = make([]int64, p.rows)
	p.posClear()
	p.table[0] = top
	p.setWindow()
	p.cache.ok = false
	p.trashed = true
}

// setWindow sets the counts of rows of f, b, d and u from the size of the
// screen and -z.
func (p *pager) setWindow() {
	p.window = p.rows - 1
	if p.o.window > 0 {
		p.window = p.o.window
	} else if p.o.window < 0 {
		p.window = max(p.rows+p.o.window, 1)
	}
	p.half = (p.rows + 1) / 2
}

// leaveScreen leaves the screen before a stop, as less does on Ctrl-Z: it
// goes to the last row, leaves the mode of the keypad and the screen of
// full-screen programs, and writes it all before the stop.
func (p *pager) leaveScreen() {
	if !p.initDone {
		_ = p.out.Flush()
		return
	}
	p.lowerLeft()
	p.clearEOL()
	if p.ksSent {
		p.puts(p.tc.ke)
	}
	if p.tiSent {
		p.puts(p.tc.te)
	}
	p.crlf.on = false
	_ = p.out.Flush()
}

// enterScreen takes the screen again after a stop, and draws it again
// before the next prompt.
func (p *pager) enterScreen() {
	if !p.initDone {
		return
	}
	p.crlf.on = true
	if p.tiSent {
		p.puts(p.tc.ti)
	}
	if p.ksSent {
		p.puts(p.tc.ks)
	}
	p.trashed = true
}

// interrupt is the key of an interrupt. The raw mode turns off the
// signals of the keys, so that Ctrl-C reaches less as a key, as less gets
// SIGINT.
const interrupt = 0x03
