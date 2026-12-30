//go:build windows

package applet

// This file holds the session of the terminal on Windows, where the
// terminal is a console (W128). The session turns on the VT mode of the
// console, so that the keys and the screen use the sequences of a terminal
// of Unix, and waits for the console and for an event of its own, which
// the end of the context sets.

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/vfs"
)

// The kinds of the records of the input of a console.
const (
	keyEvent              = 0x1
	windowBufferSizeEvent = 0x4
)

// inputRecord is an INPUT_RECORD of Windows: the kind of the event and its
// union.
type inputRecord struct {
	eventType uint16
	_         uint16
	data      [16]byte
}

// procReadConsoleInput is ReadConsoleInputW, which golang.org/x/sys/windows
// does not wrap. The wide version gives a character above ASCII whole.
var procReadConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

// readConsoleInput reads up to len(recs) records of the console h, and
// returns the count that it read.
func readConsoleInput(h windows.Handle, recs []inputRecord) (int, error) {
	var n uint32
	r, _, err := procReadConsoleInput.Call(uintptr(h), uintptr(unsafe.Pointer(&recs[0])), uintptr(len(recs)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return 0, fmt.Errorf("reading the console: %w", err)
	}
	return int(n), nil
}

// isKeys reports whether the console h holds the keys, and not the screen.
// The bits of the two modes have other meanings, so that the mode of one can
// turn on the echo of the other.
func isKeys(h windows.Handle) bool {
	var n uint32
	return windows.GetNumberOfConsoleInputEvents(h, &n) == nil
}

// openKeys opens the keys of the console of the process.
func openKeys() (vfs.File, error) {
	fsys, name, err := vfs.OS().Resolve("/dev/tty")
	if err != nil {
		return nil, fmt.Errorf("opening the terminal: %w", err)
	}
	return vfs.OpenFile(fsys, name, vfs.O_RDONLY, 0) //nolint:wrapcheck // the error names the file
}

// setFiles finds the keys and the screen of the session in the files in and
// out. A terminal of Unix is one file, so that an applet can read its keys
// from the standard error, or set the echo through the standard input. A
// console has two files:
//
//   - When in is the screen, as the standard error is, the session opens the
//     keys itself.
//   - When in is nil and out is the keys, the session sets the mode of the
//     keys, and the applet reads them through its own file.
func (s *winSession) setFiles(in, out any) {
	var mode uint32
	if h, ok := consoleHandle(in); ok && windows.GetConsoleMode(h, &mode) == nil {
		if !isKeys(h) {
			if f, err := openKeys(); err == nil {
				if h, ok = consoleHandle(f); ok && windows.GetConsoleMode(h, &mode) == nil {
					s.keys = f
				} else {
					ok = false
					_ = f.Close()
				}
			} else {
				ok = false
			}
		}
		if ok {
			s.in, s.inOrig, s.hasIn = h, mode, true
		}
	}
	if h, ok := screenHandle(out); ok && windows.GetConsoleMode(h, &mode) == nil {
		switch {
		case !isKeys(h):
			s.out, s.outOrig, s.hasOut = h, mode, true
		case in == nil:
			s.in, s.inOrig, s.hasIn = h, mode, true
		}
	}
}

// OpenSession opens a session on the console of the files in and out. It
// turns on the VT mode of the output at once, and of the input, so that
// the keys come as the sequences of a terminal.
func (systemTerminals) OpenSession(in, out any, opts SessionOptions) (TerminalSession, error) {
	s := &winSession{opts: opts}
	s.setFiles(in, out)
	if !s.hasIn && !s.hasOut {
		return nil, fmt.Errorf("terminal session: %w", syscall.ENOTTY)
	}
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		if s.keys != nil {
			_ = s.keys.Close()
		}
		return nil, fmt.Errorf("terminal session: %w", err)
	}
	s.wakeEv = ev
	if s.hasOut {
		_ = windows.SetConsoleMode(s.out, s.outOrig|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT)
	}
	if s.hasIn {
		_ = windows.SetConsoleMode(s.in, s.inOrig|windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_WINDOW_INPUT)
	}
	if opts.Cancel != nil {
		s.sigs = make(chan os.Signal, 4)
		signal.Notify(s.sigs, os.Interrupt, syscall.SIGTERM)
		s.done = make(chan struct{})
		s.watcher = Go(s.watch)
	}
	return s, nil
}

// winSession is a session of a console of Windows.
type winSession struct {
	opts SessionOptions
	// in and out are the consoles of the keys and of the screen, with
	// the modes that the session found.
	in, out         windows.Handle
	inOrig, outOrig uint32
	hasIn, hasOut   bool
	// keys is the file of in when the session opened it, or nil.
	keys vfs.File
	// wakeEv is the event that ends a wait.
	wakeEv windows.Handle
	// sigs gets Ctrl-C and the end of the console in a whole process.
	sigs    chan os.Signal
	done    chan struct{}
	watcher *Task
	recs    [64]inputRecord
	buf     []byte
	// surrogate holds the first half of a character above U+FFFF.
	surrogate uint16
	// line is the line that the user types while the mode keeps Lines.
	line lineInput

	mu     sync.Mutex
	mode   *Mode
	queue  []Event
	hungup bool
	closed bool
}

// watch ends the context of the applet on Ctrl-C and on the end of the
// console, until Close.
func (s *winSession) watch() {
	for {
		select {
		case <-s.done:
			return
		case sig := <-s.sigs:
			n := syscall.SIGTERM
			if sig == os.Interrupt {
				n = syscall.SIGINT
			}
			s.opts.Cancel(&SignalCause{Signal: n})
		}
	}
}

// Next waits for the next event of the console.
func (s *winSession) Next(ctx context.Context) (Event, error) {
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			ev := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			return ev, nil
		}
		hungup := s.hungup
		s.mu.Unlock()
		if hungup {
			return Event{Kind: EventHangup}, nil
		}
		if err := ctx.Err(); err != nil {
			return Event{}, err
		}
		handles := []windows.Handle{s.wakeEv}
		if s.hasIn {
			handles = append(handles, s.in)
		}
		stop := context.AfterFunc(ctx, func() { _ = windows.SetEvent(s.wakeEv) })
		res, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		stop()
		if err != nil {
			return Event{}, fmt.Errorf("waiting for the console: %w", err)
		}
		if res != windows.WAIT_OBJECT_0+1 {
			continue
		}
		if ev, ok, err := s.read(); err != nil || ok {
			return ev, err
		}
	}
}

// read reads the records that wait in the console, and returns the keys
// as one event. A resize goes to the queue.
func (s *winSession) read() (Event, bool, error) {
	var count uint32
	if err := windows.GetNumberOfConsoleInputEvents(s.in, &count); err != nil {
		s.mu.Lock()
		s.hungup = true
		s.mu.Unlock()
		return Event{}, false, nil
	}
	if count == 0 {
		return Event{}, false, nil
	}
	most := min(int(count), len(s.recs))
	if lines, _ := s.lines(); lines {
		// The keys after the end of the line stay in the console, for the
		// next program that reads it, as on Unix.
		most = 1
	}
	n, err := readConsoleInput(s.in, s.recs[:most])
	if err != nil {
		return Event{}, false, err
	}
	s.buf = s.buf[:0]
	for _, r := range s.recs[:n] {
		switch r.eventType {
		case keyEvent:
			s.key(r.data[:])
		case windowBufferSizeEvent:
			if ws, err := (systemTerminals{}).Size(s.screen()); err == nil {
				s.push(Event{Kind: EventResize, Size: ws})
			}
		}
	}
	if len(s.buf) == 0 {
		s.mu.Lock()
		ok := len(s.queue) > 0
		var ev Event
		if ok {
			ev = s.queue[0]
			s.queue = s.queue[1:]
		}
		s.mu.Unlock()
		return ev, ok, nil
	}
	return s.input()
}

// lines reports whether the session gives whole lines, and whether it echoes
// the keys. The console must have had each part of the mode before.
func (s *winSession) lines() (lines, echoes bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines = s.mode != nil && s.mode.Lines && s.inOrig&windows.ENABLE_LINE_INPUT != 0
	return lines, lines && s.mode.Echo && s.inOrig&windows.ENABLE_ECHO_INPUT != 0
}

// input returns the keys in s.buf as an event. While the mode keeps Lines,
// it gives whole lines, and echoes the keys when the mode keeps Echo.
func (s *winSession) input() (Event, bool, error) {
	lines, echoes := s.lines()
	if !lines {
		if len(s.line.line) > 0 {
			// The user typed the start of a line before the mode changed.
			s.buf = append(slices.Clone(s.line.line), s.buf...)
			s.line.reset()
		}
		return Event{Kind: EventInput, Input: s.buf}, true, nil
	}
	in, echo, ended := s.line.add(s.buf)
	clear(s.buf)
	if echoes && s.hasOut {
		s.show(echo)
	}
	if ended {
		s.mu.Lock()
		s.hungup = true
		s.mu.Unlock()
	}
	if len(in) == 0 {
		return Event{}, false, nil
	}
	return Event{Kind: EventInput, Input: in}, true, nil
}

// show writes the UTF-8 text p to the screen.
func (s *winSession) show(p []byte) {
	text := utf16.Encode([]rune(string(p)))
	for len(text) > 0 {
		var n uint32
		if windows.WriteConsole(s.out, &text[0], uint32(len(text)), &n, nil) != nil || n == 0 {
			return
		}
		text = text[n:]
	}
}

// screen returns the console of the size of the window.
func (s *winSession) screen() any {
	if s.hasOut {
		return windowsFile(s.out)
	}
	return windowsFile(s.in)
}

// windowsFile is a handle as a file with Fd, for Size.
type windowsFile windows.Handle

// Fd returns the handle.
func (f windowsFile) Fd() uintptr {
	return uintptr(f)
}

// key adds the character of the record of a key that goes down. In the VT
// mode of the input, a key such as an arrow comes as the characters of its
// sequence, one record for each.
func (s *winSession) key(data []byte) {
	down := binary.LittleEndian.Uint32(data[0:4]) != 0
	repeat := int(binary.LittleEndian.Uint16(data[4:6]))
	c := binary.LittleEndian.Uint16(data[10:12])
	if !down || c == 0 {
		return
	}
	var r rune
	switch {
	case utf16.IsSurrogate(rune(c)) && c < 0xdc00:
		s.surrogate = c
		return
	case utf16.IsSurrogate(rune(c)):
		r = utf16.DecodeRune(rune(s.surrogate), rune(c))
		s.surrogate = 0
	default:
		r = rune(c)
	}
	for range max(repeat, 1) {
		s.buf = utf8.AppendRune(s.buf, r)
	}
}

// push adds the event ev to the queue. A resize takes the place of one
// that waits.
func (s *winSession) push(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev.Kind == EventResize {
		if i := slices.IndexFunc(s.queue, func(e Event) bool { return e.Kind == EventResize }); i >= 0 {
			s.queue[i] = ev
			return
		}
	}
	s.queue = append(s.queue, ev)
}

// SetMode puts the console in the mode m. The console keeps its VT mode.
// It has no key of a stop, so Suspend does nothing.
func (s *winSession) SetMode(m Mode) error {
	s.mu.Lock()
	s.mode = &m
	s.mu.Unlock()
	if s.hasIn {
		in := s.inOrig&^(windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT) |
			windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_WINDOW_INPUT
		if m.Lines {
			in |= s.inOrig & windows.ENABLE_LINE_INPUT
			if m.Echo {
				// The console echoes only a whole line.
				in |= s.inOrig & windows.ENABLE_ECHO_INPUT
			}
		}
		if m.Signals {
			in |= s.inOrig & windows.ENABLE_PROCESSED_INPUT
		}
		if err := windows.SetConsoleMode(s.in, in); err != nil {
			return fmt.Errorf("setting the mode of the console: %w", err)
		}
	}
	if s.hasOut {
		out := s.outOrig | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.ENABLE_PROCESSED_OUTPUT
		if !m.Newline {
			out |= windows.DISABLE_NEWLINE_AUTO_RETURN
		}
		if err := windows.SetConsoleMode(s.out, out); err != nil {
			return fmt.Errorf("setting the mode of the console: %w", err)
		}
	}
	return nil
}

// Close gives the consoles back their modes, and ends the session.
func (s *winSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	var err error
	if s.watcher != nil {
		signal.Stop(s.sigs)
		close(s.done)
		err = s.watcher.Wait()
	}
	if s.hasIn {
		_ = windows.SetConsoleMode(s.in, s.inOrig)
	}
	if s.hasOut {
		_ = windows.SetConsoleMode(s.out, s.outOrig)
	}
	if s.keys != nil {
		_ = s.keys.Close()
	}
	s.line.reset()
	_ = windows.CloseHandle(s.wakeEv)
	return err
}
