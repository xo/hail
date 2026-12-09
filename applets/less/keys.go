package less

import (
	"context"
	"errors"
	"io"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// keyboard reads the keys of less on a task of its own, so that a wait for
// a key ends when the context of the applet ends.
//
// less reads its keys from /dev/tty, and from the standard error when it
// cannot open /dev/tty. keyboard puts that terminal in a raw mode in which
// a read waits at most a tenth of a second, so that the task sees the end
// of less soon and ends before Run returns.
//
// The task reads a key only when less asks for one with next, as less
// reads its terminal only when it waits for a key. A key that less does
// not take yet stays in the terminal.
type keyboard struct {
	// keys gives each key that less asked for. It closes when the reads
	// end, and status is then the status of the end of less.
	keys   chan byte
	status int
	// want holds a request for a key, and asked says that a request is
	// open.
	want  chan struct{}
	asked bool
	done  chan struct{}
	task  *applet.Task
	inv   *applet.Invocation
	src   io.Reader
	// file is the terminal that less opened, or nil.
	file io.Closer
	// mu guards raw, cooked and restore. raw says that the terminal is in
	// the raw mode, and cooked that a read started before it. restore
	// puts back the mode of the terminal, or is nil.
	mu      sync.Mutex
	raw     bool
	cooked  bool
	restore func()
}

// The status of less when its keys end: 15 when the terminal hangs up,
// and 1 when it cannot be read, as less ends.
const (
	statusHangup = 15
	statusNoKeys = 1
)

// quickReads is the count of reads in a row that give nothing at once,
// after which the terminal has hung up.
const quickReads = 20

// openKeyboard opens the terminal of the keys of inv and starts the task
// that reads it.
func openKeyboard(inv *applet.Invocation) *keyboard {
	k := &keyboard{
		keys: make(chan byte), want: make(chan struct{}, 1),
		done: make(chan struct{}), status: statusNoKeys, inv: inv,
	}
	if f, err := inv.Open("/dev/tty"); err == nil {
		k.src, k.file = f, f
	} else if r, ok := inv.Stderr.(io.Reader); ok {
		k.src = r
	}
	if k.src == nil {
		close(k.keys)
		return k
	}
	k.task = applet.Go(func() { k.run(inv) })
	return k
}

// setRaw puts the terminal in the raw mode, as less does after it opened
// its first file. Before, a read of a key waits for a whole line.
func (k *keyboard) setRaw(inv *applet.Invocation) {
	t := inv.Host.Terms
	if k.src == nil || t == nil {
		return
	}
	old, err := t.Attr(k.src)
	if err != nil || t.SetAttr(k.src, applet.SetDrain, rawMode(old)) != nil {
		return
	}
	src := k.src
	k.mu.Lock()
	k.raw = true
	k.restore = func() { _ = t.SetAttr(src, applet.SetDrain, old) }
	k.mu.Unlock()
}

// mode reports whether the terminal is in the raw mode, and whether a read
// that started before the raw mode may still wait.
func (k *keyboard) mode() (raw, cooked bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.raw, k.cooked
}

// next asks for a key, unless a request is open, and returns the channel
// that gives it. The caller calls got when it takes the key.
func (k *keyboard) next() <-chan byte {
	if !k.asked {
		k.asked = true
		select {
		case k.want <- struct{}{}:
		default:
		}
	}
	return k.keys
}

// got says that the caller took the key that it asked for.
func (k *keyboard) got() {
	k.asked = false
}

// run reads one key for each request, until the end of the input, an
// error, or the close of done.
func (k *keyboard) run(inv *applet.Invocation) {
	defer close(k.keys)
	var b [1]byte
	for {
		select {
		case <-k.done:
			return
		case <-k.want:
		}
		quick := 0
		for {
			select {
			case <-k.done:
				return
			default:
			}
			start := inv.Now()
			k.mu.Lock()
			raw := k.raw
			k.cooked = !raw
			k.mu.Unlock()
			n, err := k.src.Read(b[:])
			k.mu.Lock()
			k.cooked = false
			k.mu.Unlock()
			if n > 0 {
				select {
				case k.keys <- b[0]:
				case <-k.done:
					return
				}
				break
			}
			switch {
			case errors.Is(err, syscall.EIO):
				k.status = statusHangup
				return
			case err != nil && !errors.Is(err, io.EOF):
				return
			case !raw:
				// Without the raw mode, a read of nothing is the end of
				// the input.
				return
			}
			// In the raw mode, a read of nothing is the timeout of the
			// mode, and less reads again. Reads that give nothing at
			// once come from a terminal that hung up.
			if inv.Now().Sub(start) < 50*time.Millisecond {
				quick++
				if quick >= quickReads {
					k.status = statusHangup
					return
				}
			} else {
				quick = 0
			}
		}
	}
}

// close stops the reads and restores the terminal.
func (k *keyboard) close() {
	select {
	case <-k.done:
		return
	default:
	}
	close(k.done)
	raw, cooked := k.mode()
	if k.task != nil {
		if d, ok := k.src.(interface{ SetReadDeadline(time.Time) error }); ok {
			// A deadline in the past ends a read that waits.
			_ = d.SetReadDeadline(time.Unix(1, 0))
		}
		// A read in the raw mode ends within a tenth of a second. A read
		// that started before it can wait for a line after the end of
		// the applet, which W83 is to fix.
		if raw && !cooked {
			k.waitTask()
		}
	}
	k.mu.Lock()
	restore := k.restore
	k.mu.Unlock()
	if restore != nil {
		restore()
	}
	if k.file != nil {
		_ = k.file.Close()
	}
}

// closeWait is the longest wait for the task of the keyboard at the end.
// A read in the raw mode ends within a tenth of a second, but a terminal
// that does not keep the timeout of the mode can wait longer.
const closeWait = time.Second

// waitTask waits for the task of the keyboard, for at most closeWait.
func (k *keyboard) waitTask() {
	ctx, cancel := context.WithCancel(context.Background())
	timer := applet.Go(func() { _ = k.inv.Sleep(ctx, closeWait) })
	select {
	case <-k.task.Done():
		_ = k.task.Wait()
	case <-timer.Done():
	}
	cancel()
	_ = timer.Wait()
}

// interrupt is the key of an interrupt. The raw mode turns off the
// signals of the keys, so that Ctrl-C reaches less as a key, as less gets
// SIGINT.
const interrupt = 0x03
