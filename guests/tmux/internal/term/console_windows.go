package term

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrStopped is the error of a read that Stop ended.
var ErrStopped = errors.New("the console stopped")

// Console is the console of a client that the server uses through the client.
type Console struct {
	in, out       *os.File
	oldIn, oldOut *Modes
	stop          windows.Handle
	started       bool
	keys          keyReader
}

// OpenConsole returns the console of this process. in is its input.
func OpenConsole(in *os.File) (*Console, error) {
	// The output of the program can go to a file, and that of the server must
	// not.
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the console: %w", err)
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = out.Close()
		return nil, fmt.Errorf("making an event: %w", err)
	}
	return &Console{in: in, out: out, stop: stop}, nil
}

// Close gives the console back and closes it.
func (c *Console) Close() error {
	return errors.Join(c.Stop(), windows.CloseHandle(c.stop), c.out.Close())
}

// Size returns the size of the part of the console that shows.
func (c *Console) Size() (Size, error) {
	var info windows.ConsoleScreenBufferInfo
	err := control(c.out, func(fd uintptr) error {
		return windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info) //nolint:wrapcheck // the next lines do it
	})
	if err != nil {
		return Size{}, fmt.Errorf("reading the size: %w", err)
	}
	w := info.Window
	return Size{Cols: int(w.Right) - int(w.Left) + 1, Rows: int(w.Bottom) - int(w.Top) + 1}, nil
}

// Start gives the console the modes of an attached client.
func (c *Console) Start() error {
	if c.started {
		return nil
	}
	in, err := Get(c.in)
	if err != nil {
		return err
	}
	out, err := Get(c.out)
	if err != nil {
		return err
	}
	if err := windows.ResetEvent(c.stop); err != nil {
		return fmt.Errorf("starting the console: %w", err)
	}
	c.started, c.oldIn, c.oldOut, c.keys = true, in, out, keyReader{}
	// Without the quick edit mode, the mouse goes to the server.
	raw := Modes{mode: windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_WINDOW_INPUT | windows.ENABLE_EXTENDED_FLAGS}
	screen := Modes{mode: windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_WRAP_AT_EOL_OUTPUT |
		windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.DISABLE_NEWLINE_AUTO_RETURN}
	return errors.Join(raw.SetAfterFlush(c.in), screen.Set(c.out))
}

// Stop gives back the modes from before. It ends a read that waits.
func (c *Console) Stop() error {
	if !c.started {
		return nil
	}
	c.started = false
	var err error
	if serr := windows.SetEvent(c.stop); serr != nil {
		err = fmt.Errorf("stopping the console: %w", serr)
	}
	return errors.Join(err, c.oldIn.Set(c.in), c.oldOut.Set(c.out))
}

// Write writes output of the server, in UTF-8.
func (c *Console) Write(b []byte) (int, error) {
	n, err := c.out.Write(b)
	if err != nil {
		return n, fmt.Errorf("writing to the console: %w", err)
	}
	return n, nil
}

// inputRecord is INPUT_RECORD, with the words of its union.
type inputRecord struct {
	kind uint16
	_    uint16
	data [8]uint16
}

// The kinds of a record that Read looks at. The others are the mouse, which
// comes as keys here, the menu and the focus.
const (
	keyEvent    = 0x1
	resizeEvent = 0x4
)

// Read waits for input and returns it as the bytes that a terminal of Unix
// sends. resized says that the size changed.
func (c *Console) Read() (data []byte, resized bool, err error) {
	read := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")
	var records [128]inputRecord
	for len(data) == 0 && !resized {
		n := uint32(0)
		err := control(c.in, func(fd uintptr) error {
			i, err := windows.WaitForMultipleObjects([]windows.Handle{c.stop, windows.Handle(fd)}, false, windows.INFINITE)
			switch {
			case err != nil:
				return fmt.Errorf("waiting for the console: %w", err)
			case i == windows.WAIT_OBJECT_0:
				return ErrStopped
			}
			ok, _, err := read.Call(fd, uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n)))
			if ok == 0 {
				return fmt.Errorf("reading the console: %w", err)
			}
			return nil
		})
		if err != nil {
			return nil, false, err
		}
		for _, r := range records[:min(int(n), len(records))] {
			switch r.kind {
			case keyEvent:
				d := r.data
				data = c.keys.add(data, keyRecord{
					down: d[0] != 0 || d[1] != 0, repeat: d[2], virtual: d[3], unit: d[5],
					control: uint32(d[6]) | uint32(d[7])<<16,
				})
			case resizeEvent:
				resized = true
			}
		}
	}
	return data, resized, nil
}
