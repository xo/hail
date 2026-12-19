package nc

import (
	"bytes"
	"context"
	"io"
	"sync/atomic"
	"time"

	"github.com/xo/hail/applet"
)

// The events of a copy, which the tasks of pump send.
const (
	evStdinEnd = iota // the standard input ended
	evNetEnd          // the socket ended, or a read of it failed
	evNetWrite        // a write to the socket failed
	evStdout          // a write to the standard output failed
	evPipe            // a write to the standard output found no reader
	evLimit           // the reads reached the limit of -W
)

// pump copies the standard input to c and c to the standard output, as
// readwrite of netcat does, until both sides end. It returns 0, or -1
// when a write to the standard output found no reader.
//
// After the end of the input, -N shuts the socket down for writes, and -q
// ends the copy after its delay. The end of the socket ends the copy in
// listen mode, and when the input ended too. -w ends a copy that moved no
// data for its time.
func (n *nc) pump(c io.ReadWriter) int {
	o := &n.o
	done := make(chan struct{})
	events := make(chan int, 8)
	// last holds the time of the last move of data, for -w.
	var last atomic.Int64
	last.Store(n.inv.Now().UnixNano())
	touch := func() {
		last.Store(n.inv.Now().UnixNano())
	}
	var in *applet.Task
	if !o.noStdin {
		in = applet.Go(func() {
			buf := make([]byte, 16*1024)
			for {
				m, stopped, err := n.inv.ReadInput(buf, done)
				if stopped {
					return
				}
				if m > 0 {
					data := buf[:m]
					if o.crlf {
						data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
					}
					if _, werr := c.Write(data); werr != nil {
						events <- evNetWrite
						return
					}
					touch()
				}
				if err != nil {
					events <- evStdinEnd
					return
				}
			}
		})
	}
	out := applet.Go(func() {
		buf := make([]byte, 16*1024)
		reads := 0
		for {
			m, err := c.Read(buf)
			if m > 0 {
				if _, werr := n.inv.Stdout.Write(buf[:m]); werr != nil {
					if applet.IsPipe(werr) && !n.inv.PipeIgnored {
						events <- evPipe
					} else {
						events <- evStdout
					}
					return
				}
				touch()
				reads++
				if o.recvLimit > 0 && reads >= o.recvLimit {
					events <- evLimit
					return
				}
			}
			if err != nil {
				events <- evNetEnd
				return
			}
		}
	})
	stdinOpen, netOpen := !o.noStdin, true
	// The timers of -w and -q are tasks that sleep on the clock of the
	// invocation, and close their channel at the end of their time.
	timers, stopTimers := context.WithCancel(n.ctx)
	var idle, quit, grace <-chan struct{}
	var tasks []*applet.Task
	if o.timeoutSet && o.timeout > 0 {
		ch := make(chan struct{})
		idle = ch
		tasks = append(tasks, applet.Go(func() {
			wait := o.timeout
			for {
				if n.inv.Sleep(timers, wait) != nil {
					return
				}
				since := time.Duration(n.inv.Now().UnixNano() - last.Load())
				if since >= o.timeout {
					close(ch)
					return
				}
				wait = o.timeout - since
			}
		}))
	}
	startQuit := func() {
		ch := make(chan struct{})
		quit = ch
		tasks = append(tasks, applet.Go(func() {
			if n.inv.Sleep(timers, o.quit) == nil {
				close(ch)
			}
		}))
	}
	status := 0
loop:
	for {
		select {
		case <-n.ctx.Done():
			break loop
		case <-idle:
			break loop
		case <-quit:
			break loop
		case <-grace:
			break loop
		case ev := <-events:
			switch ev {
			case evStdinEnd, evNetWrite:
				stdinOpen = false
				if ev == evStdinEnd && o.shutdown {
					if cw, ok := c.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
				}
				if ev == evStdinEnd && o.quitSet {
					if o.quit == 0 {
						break loop
					}
					startQuit()
				}
			case evNetEnd:
				netOpen = false
			case evPipe:
				status = -1
				break loop
			case evStdout, evLimit:
				break loop
			}
			switch {
			case !netOpen && !stdinOpen:
				break loop
			case !netOpen && o.listen && grace == nil:
				// netcat sends the input that waits when the client
				// leaves, because it reads both in one poll. The applet
				// gives the task of the input a moment to send it.
				ch := make(chan struct{})
				grace = ch
				tasks = append(tasks, applet.Go(func() {
					if n.inv.Sleep(timers, 50*time.Millisecond) == nil {
						close(ch)
					}
				}))
			}
		}
	}
	close(done)
	if cl, ok := c.(io.Closer); ok {
		_ = cl.Close()
	}
	stopTimers()
	for _, t := range tasks {
		_ = t.Wait()
	}
	if in != nil {
		_ = in.Wait()
	}
	_ = out.Wait()
	return status
}
