package applettest

import (
	"bytes"
	"fmt"
	"io"
	"reflect"
	"sync"
	"syscall"

	"github.com/xo/hail/applet"
)

// Terminal puts the standard input, output or error of a case on one
// terminal of a size, as in
//
//	terminal: {stdout: true, rows: 24, cols: 80}
//
// The recorder runs the reference with those descriptors on a
// pseudo-terminal, with echo and onlcr off, so that a newline stays a
// newline. The harness gives the applet a [Terms] that says that those
// descriptors are a terminal. What the reference writes to the terminal is
// the standard output of the answer, or its standard error when only
// standard error is on the terminal. When both are on it, the two are mixed
// in the standard output, as on a real terminal, and the standard error of
// the answer is empty.
type Terminal struct {
	// Stdin, Stdout and Stderr put the descriptors 0, 1 and 2 on the
	// terminal. A case with Stdin gives no standard input: the
	// recorder writes the character of the end of file to the terminal,
	// so that a read gets the end of the input.
	Stdin  bool `yaml:"stdin,omitempty"`
	Stdout bool `yaml:"stdout,omitempty"`
	Stderr bool `yaml:"stderr,omitempty"`
	// Rows and Cols are the size of the terminal. The default is 24 rows
	// of 80 columns.
	Rows int `yaml:"rows,omitempty"`
	Cols int `yaml:"cols,omitempty"`
	// Ctty makes the terminal the controlling terminal of the reference,
	// so that it can open /dev/tty. Without it the reference runs in a
	// session of its own with no controlling terminal.
	Ctty bool `yaml:"ctty,omitempty"`
	// Keys holds the keys that a person types on the terminal, for a
	// program that reads its keys from the terminal, as more reads them
	// from its standard error. The recorder writes each key in one write,
	// when the output of the reference was quiet for a moment, so that one
	// read of the reference gets one key. A key such as "/abc\n" can hold
	// many bytes. After the last key, the recorder closes the terminal
	// when the reference does not end: a read then gives the end of the
	// file, and a write fails. A case with keys and Stdin gets no
	// character of the end of file.
	Keys []string `yaml:"keys,omitempty"`
}

// Size returns the size of the terminal t, with the defaults.
func (t Terminal) Size() applet.WinSize {
	ws := applet.WinSize{Rows: 24, Cols: 80}
	if t.Rows > 0 {
		ws.Rows = uint16(t.Rows)
	}
	if t.Cols > 0 {
		ws.Cols = uint16(t.Cols)
	}
	return ws
}

// check reports a terminal of a case that cannot run.
func (t *Terminal) check(c *Case) error {
	switch {
	case !t.Stdin && !t.Stdout && !t.Stderr:
		return fmt.Errorf("case %q: the terminal holds no descriptor", c.Name)
	case t.Stdin && c.Stdin != "":
		return fmt.Errorf("case %q: a terminal on the standard input takes no stdin", c.Name)
	case t.Rows < 0 || t.Rows > 0xffff || t.Cols < 0 || t.Cols > 0xffff:
		return fmt.Errorf("case %q: the size of the terminal is out of range", c.Name)
	}
	for _, k := range t.Keys {
		if k == "" {
			return fmt.Errorf("case %q: a key of the terminal is empty", c.Name)
		}
	}
	return nil
}

// ttyFile is the terminal of a case in memory. Each write goes to one
// buffer. A read gives the next key of the case, or the rest of it when p
// is too small, as a read of the pseudo-terminal of the recorder gives the
// bytes of one write. Without keys, a read gives the end of the file. A
// case with keys ends as the recorder ends it: after the last key, a read
// gives the end of the file, and each write fails with EIO, as on a
// terminal that hung up.
type ttyFile struct {
	mu     sync.Mutex
	out    bytes.Buffer
	keys   []string
	hangup bool
	closed bool
}

// newTTYFile returns the terminal of a case with the keys keys.
func newTTYFile(keys []string) *ttyFile {
	return &ttyFile{keys: append([]string(nil), keys...), hangup: keys != nil}
}

// Read gives the next key.
func (t *ttyFile) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.keys) == 0 {
		t.closed = t.hangup
		return 0, io.EOF
	}
	n := copy(p, t.keys[0])
	if t.keys[0] = t.keys[0][n:]; t.keys[0] == "" {
		t.keys = t.keys[1:]
	}
	return n, nil
}

// Write adds p to the output, or fails after a hang up.
func (t *ttyFile) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return 0, syscall.EIO
	}
	return t.out.Write(p)
}

// String returns the output.
func (t *ttyFile) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.out.String()
}

// TerminalMode is the mode of the pseudo-terminal of the recorder, in the
// bits of Linux: the mode that Linux gives a new pseudo-terminal, without
// echo and onlcr.
var TerminalMode = applet.Termios{
	Iflag:  0o2400,   // ICRNL IXON
	Oflag:  0o1,      // OPOST
	Cflag:  0o277,    // B38400 CS8 CREAD
	Lflag:  0o105063, // ISIG ICANON ECHOE ECHOK ECHOCTL ECHOKE IEXTEN
	Cc:     [19]uint8{3, 28, 127, 21, 4, 0, 1, 0, 17, 19, 26, 0, 18, 15, 23, 22},
	Ispeed: 38400,
	Ospeed: 38400,
}

// Terms is a part Terms of a host with one terminal in memory, for a test.
// The files in Files are the terminal. Every other file fails with ENOTTY,
// as a pipe does.
type Terms struct {
	// Files holds the files of an invocation that are on the terminal,
	// such as inv.Stdout.
	Files []any
	// TTY is the name of the terminal.
	TTY string
	// Mode holds the settings of the terminal.
	Mode applet.Termios
	// Win is the size of the window of the terminal.
	Win applet.WinSize

	// mu guards Mode and Win while a session or a [Console] changes them.
	mu sync.Mutex
}

// NewTerms returns a terminal of the size ws, named /dev/pts/0, in the mode
// [TerminalMode], that holds the files files.
func NewTerms(ws applet.WinSize, files ...any) *Terms {
	return &Terms{Files: files, TTY: "/dev/pts/0", Mode: TerminalMode, Win: ws}
}

// IsTerminal reports whether f is on the terminal.
func (t *Terms) IsTerminal(f any) bool {
	for _, g := range t.Files {
		if same(f, g) {
			return true
		}
	}
	return false
}

// Name returns the name of the terminal.
func (t *Terms) Name(f any) (string, error) {
	if !t.IsTerminal(f) {
		return "", syscall.ENOTTY
	}
	return t.TTY, nil
}

// Attr returns the settings of the terminal.
func (t *Terms) Attr(f any) (applet.Termios, error) {
	if !t.IsTerminal(f) {
		return applet.Termios{}, syscall.ENOTTY
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Mode, nil
}

// SetAttr changes the settings of the terminal.
func (t *Terms) SetAttr(f any, _ int, m applet.Termios) error {
	if !t.IsTerminal(f) {
		return syscall.ENOTTY
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Mode = m
	return nil
}

// Size returns the size of the window of the terminal.
func (t *Terms) Size(f any) (applet.WinSize, error) {
	if !t.IsTerminal(f) {
		return applet.WinSize{}, syscall.ENOTTY
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Win, nil
}

// SetSize changes the size of the window of the terminal.
func (t *Terms) SetSize(f any, ws applet.WinSize) error {
	if !t.IsTerminal(f) {
		return syscall.ENOTTY
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Win = ws
	return nil
}

// same reports whether a and b are the same file. A file whose type cannot
// be compared, such as a struct that holds a slice, is never the same.
func same(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	t := reflect.TypeOf(a)
	return t == reflect.TypeOf(b) && t.Comparable() && a == b
}
