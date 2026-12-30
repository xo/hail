// Package ttyset puts a terminal back into a sane state for the applets tput,
// tset and reset, as the programs of ncurses 6.6 do: it changes the modes of
// the terminal, and writes the strings of its terminfo entry that start it. It
// follows progs/reset_cmd.c and progs/tty_settings.c of ncurses, whose license
// is in LICENSE.ncurses. Much of that code was in tset of 4.4BSD first, whose
// license is in LICENSE.bsd.
package ttyset

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// Terminal is the terminal whose modes an applet changes.
type Terminal struct {
	inv *applet.Invocation
	// file is the terminal, or nil when there is none.
	file any
	// Mode holds the modes of the terminal, when HasMode is true. A console
	// of Windows is a terminal without them.
	Mode    applet.Termios
	HasMode bool
}

// Open finds the terminal of inv: the first of the standard error, the standard
// output and the standard input that is one. Without one, it opens /dev/tty when
// need is true, and else returns a Terminal of no file. close closes what Open
// opened.
func Open(inv *applet.Invocation, need bool) (t *Terminal, closer func(), err error) {
	t = &Terminal{inv: inv}
	closer = func() {}
	for _, fd := range []int{2, 1, 0} {
		if f, ok := inv.Descriptor(fd); ok && t.use(f) == nil {
			return t, closer, nil
		}
	}
	if !need {
		return t, closer, nil
	}
	f, err := inv.OpenFile("/dev/tty", vfs.O_RDWR, 0)
	if err != nil {
		return nil, closer, err //nolint:wrapcheck // the message names no file, as that of ncurses
	}
	if err := t.use(f); err != nil {
		f.Close()
		return nil, closer, err
	}
	return t, func() { f.Close() }, nil
}

// use makes f the terminal t, or fails when f is not a terminal.
func (t *Terminal) use(f any) error {
	mode, err := t.inv.TerminalAttr(f)
	switch {
	case err == nil:
		t.file, t.Mode, t.HasMode = f, mode, true
		return nil
	case errors.Is(err, errors.ErrUnsupported) && isTerminal(t.inv, f):
		t.file = f
		return nil
	}
	return err //nolint:wrapcheck // as in Open
}

// isTerminal reports whether f is a terminal, on a system that gives no modes.
func isTerminal(inv *applet.Invocation, f any) bool {
	for fd := range 3 {
		if g, ok := inv.Descriptor(fd); ok && g == f {
			return inv.IsTerminal(fd)
		}
	}
	return false
}

// Found reports whether there is a terminal.
func (t *Terminal) Found() bool {
	return t.file != nil
}

// Baud returns the speed of the terminal in bits per second, or 0.
func (t *Terminal) Baud() int {
	return int(t.Mode.Ospeed)
}

// Size returns the size of the terminal, for tinfo.Setup.
func (t *Terminal) Size() tinfo.Size {
	if t.file == nil {
		return tinfo.Size{}
	}
	ws, err := t.inv.Host.Terms.Size(t.file)
	return tinfo.Size{Window: ws, Terminal: err == nil}
}

// SetSize gives a terminal without a size the size in the entry ti. When the
// terminal has a size, the entry takes that.
func (t *Terminal) SetSize(ti *terminfo.Terminfo) {
	if t.file == nil {
		return
	}
	ws, err := t.inv.Host.Terms.Size(t.file)
	rows, cols := ti.Nums[terminfo.Lines], ti.Nums[terminfo.Columns]
	switch {
	case (err != nil || ws.Rows == 0 && ws.Cols == 0) && rows > 0 && cols > 0:
		_ = t.inv.Host.Terms.SetSize(t.file, applet.WinSize{Rows: uint16(rows), Cols: uint16(cols)})
	case err == nil && ws.Rows > 0 && ws.Cols > 0:
		ti.Nums[terminfo.Lines], ti.Nums[terminfo.Columns] = int(ws.Rows), int(ws.Cols)
	}
}

// kindOf reports whether the terminal is a pseudo-terminal, and whether it is a
// device. On a system that does not give the name of a terminal, both are false.
func (t *Terminal) kindOf() (pseudo, device bool) {
	if t.file == nil {
		return false, false
	}
	name, err := t.inv.Host.Terms.Name(t.file)
	if err != nil {
		return false, false
	}
	pseudo = strings.HasPrefix(name, "/dev/pts/")
	return pseudo, !pseudo
}

// Set gives the terminal the modes m.
func (t *Terminal) Set(m applet.Termios) error {
	if !t.HasMode {
		return nil
	}
	return t.inv.SetTerminalAttr(t.file, applet.SetDrain, m) //nolint:wrapcheck // the caller names what failed
}

// Status returns the status with which the programs of ncurses end after the
// error err of a call of the system: 4 and the number of the error.
func Status(err error) int {
	var no syscall.Errno
	switch {
	case errors.Is(err, fs.ErrNotExist):
		no = 2
	case errors.Is(err, errors.ErrUnsupported) || !errors.As(err, &no):
		no = 25
	}
	return 4 + int(no&0x7f)
}

// ctrl returns the control character of c.
func ctrl(c byte) uint8 { return c & 0x1f }

// The control characters that a terminal starts with.
const (
	defaultErase = 0x7f
	defaultIntr  = 'C' & 0x1f
	defaultKill  = 'U' & 0x1f
)

// Sane returns the modes m with the flags of a terminal that a person can use.
// A control character that is off gets its default value.
func (t *Terminal) Sane(m applet.Termios) applet.Termios {
	for _, c := range []struct {
		index int
		value uint8
	}{
		{vdiscard, ctrl('O')}, {veof, ctrl('D')}, {verase, defaultErase}, {vintr, defaultIntr}, {vkill, defaultKill},
		{vlnext, ctrl('V')}, {vquit, ctrl('\\')}, {vreprint, ctrl('R')}, {vstart, ctrl('Q')}, {vstop, ctrl('S')},
		{vsusp, ctrl('Z')}, {vwerase, ctrl('W')},
	} {
		if m.Cc[c.index] == 0 {
			m.Cc[c.index] = c.value
		}
	}
	m.Iflag &^= ignbrk | parmrk | inpck | istrip | inlcr | igncr | iuclc | ixany | ixoff
	m.Iflag |= brkint | ignpar | icrnl | ixon | imaxbel
	m.Oflag &^= olcuc | ocrnl | onocr | onlret | ofill | ofdel | nldly | crdly | tabdly | bsdly | vtdly | ffdly
	m.Oflag |= opost | onlcr
	m.Cflag &^= csize | cstopb | parenb | parodd
	// ncurses asks the driver whether the line has a modem, and leaves clocal
	// alone when it has. hail knows only that a pseudo-terminal has none.
	if pseudo, _ := t.kindOf(); pseudo {
		m.Cflag &^= clocal
	}
	m.Cflag |= cs8 | cread
	m.Lflag &^= echonl | noflsh | tostop | echoprt | xcase
	m.Lflag |= isig | icanon | echo | echoe | echok | echoctl | echoke
	return m
}

// Chars holds the control characters that the user asks for, or -1.
type Chars struct {
	Erase, Intr, Kill int
}

// NoChars asks for no control character.
var NoChars = Chars{Erase: -1, Intr: -1, Kill: -1}

// SetChars returns the modes m with the characters c, and with the default
// value for each of the three that is off.
func SetChars(m applet.Termios, ti *terminfo.Terminfo, c Chars) applet.Termios {
	erase := defaultErase
	if s := ti.Strings[terminfo.KeyBackspace]; ti.Bools[terminfo.OverStrike] && len(s) == 1 {
		erase = int(s[0])
	}
	for _, x := range []struct{ index, value, def int }{
		{verase, c.Erase, erase}, {vintr, c.Intr, defaultIntr}, {vkill, c.Kill, defaultKill},
	} {
		switch {
		case x.value >= 0:
			m.Cc[x.index] = uint8(x.value)
		case m.Cc[x.index] == 0:
			m.Cc[x.index] = uint8(x.def)
		}
	}
	return m
}

// Convert returns the modes m with the conversions of ends of lines and tabs
// that the terminal ti needs.
func Convert(m applet.Termios, ti *terminfo.Terminfo) applet.Termios {
	m.Oflag |= onlcr
	m.Iflag |= icrnl
	m.Lflag |= echo | echoe | echok
	if string(ti.Strings[terminfo.Newline]) == "\n" {
		m.Oflag &^= onlcr
		m.Iflag &^= icrnl
	}
	if hasOxtabs {
		m.Oflag |= tab3
		if ti.Strings[terminfo.SetTab] != nil && ti.Strings[terminfo.ClearAllTabs] != nil {
			m.Oflag &^= tab3
		}
	}
	return m
}

// FileError is the error of a file of an entry, such as that of rf.
type FileError struct {
	Name string
	Err  error
}

// Error returns the name and the text of the system.
func (e *FileError) Error() string {
	return e.Name + ": " + applet.ErrorText(e.Err)
}

// Unwrap returns the error of the system.
func (e *FileError) Unwrap() error {
	return e.Err
}

// settleTime is the time that a device gets to start.
const settleTime = time.Second

// maxInitFile is the most that hail reads of the file of if or rf.
const maxInitFile = 1 << 20

// Starter writes the strings that start a terminal.
type Starter struct {
	Info *terminfo.Terminfo
	// Out gets the strings.
	Out *bufio.Writer
	// Reset asks for the strings of reset, and not only for those that start
	// the terminal.
	Reset bool

	inv  *applet.Invocation
	baud int
	sent bool
	err  error
}

// put writes the string s, and notes that there was one.
func (s *Starter) put(str []byte) {
	if str == nil {
		return
	}
	if err := tinfo.Puts(s.Out, s.Info, string(str), 0, s.baud); err != nil && s.err == nil {
		s.err = err
	}
	s.sent = true
}

// pick writes the string reset for a reset when the entry has it, and else the
// string init.
func (s *Starter) pick(reset, init int) {
	if str := s.Info.Strings[reset]; s.Reset && str != nil {
		s.put(str)
		return
	}
	s.put(s.Info.Strings[init])
}

// home moves the cursor to the left edge.
func (s *Starter) home() {
	if cr := s.Info.Strings[terminfo.CarriageReturn]; cr != nil {
		s.put(cr)
	} else {
		s.Out.WriteByte('\r')
	}
	s.sent = true
}

// margins writes the strings that clear the margins, or that set them to the
// edges of the terminal.
func (s *Starter) margins() {
	str, width := s.Info.Strings, max(s.Info.Nums[terminfo.Columns], 0)
	switch {
	case str[terminfo.ClearMargins] != nil:
		s.put(str[terminfo.ClearMargins])
	case str[terminfo.SetLrMargin] != nil:
		s.put([]byte(terminfo.Printf(str[terminfo.SetLrMargin], 0, width-1)))
	case str[terminfo.SetLeftMarginParm] != nil && str[terminfo.SetRightMarginParm] != nil:
		s.put([]byte(terminfo.Printf(str[terminfo.SetLeftMarginParm], 0)))
		s.put([]byte(terminfo.Printf(str[terminfo.SetRightMarginParm], width-1)))
	case str[terminfo.SetLeftMargin] != nil && str[terminfo.SetRightMargin] != nil:
		s.home()
		s.put(str[terminfo.SetLeftMargin])
		if cuf := str[terminfo.ParmRightCursor]; cuf != nil {
			s.put([]byte(terminfo.Printf(cuf, width-1)))
		} else {
			s.Out.WriteString(strings.Repeat(" ", max(width-1, 0)))
		}
		s.put(str[terminfo.SetRightMargin])
		s.home()
	}
}

// tabs sets the tab stops of a terminal that does not start with one at each
// eighth column.
func (s *Starter) tabs() {
	step, ok := s.Info.Nums[terminfo.InitTabs]
	set, clear := s.Info.Strings[terminfo.SetTab], s.Info.Strings[terminfo.ClearAllTabs]
	if !ok || step == 8 || step < 0 || set == nil || clear == nil {
		return
	}
	s.home()
	s.put(clear)
	if step <= 1 {
		return
	}
	width := s.Info.Nums[terminfo.Columns]
	step = min(step, width)
	for c := step; step > 0 && c < width; c += step {
		s.Out.WriteString(strings.Repeat(" ", step))
		s.put(set)
	}
	s.home()
}

// file writes the file that the entry names, for a terminal whose strings are
// too long for the entry.
func (s *Starter) file() error {
	name := s.Info.Strings[terminfo.ResetFile]
	if !s.Reset || name == nil {
		name = s.Info.Strings[terminfo.InitFile]
	}
	if name == nil {
		return nil
	}
	f, err := s.inv.Open(string(name))
	if err != nil {
		return &FileError{Name: string(name), Err: err}
	}
	defer f.Close()
	n, err := io.Copy(s.Out, io.LimitReader(f, maxInitFile))
	if err != nil {
		return &FileError{Name: string(name), Err: err}
	}
	s.sent = s.sent || n > 0
	return nil
}

// Start runs the program of the entry that starts the terminal, and writes the
// strings that start it. It reports whether it wrote one. old holds the modes of
// the terminal, which Start changes while it writes, so that the terminal gets
// the strings as they are. It returns the modes that it left.
func (t *Terminal) Start(ctx context.Context, s *Starter, old applet.Termios) (applet.Termios, bool, error) {
	s.inv, s.baud = t.inv, t.Baud()
	if keep := uint32(tab3 | onlcr | ocrnl | onlret); t.HasMode && old.Oflag&keep != 0 {
		old.Oflag &= keep
		_ = t.Set(old)
	}
	if prog := s.Info.Strings[terminfo.InitProg]; prog != nil && t.inv.Runner != nil {
		if err := s.Out.Flush(); err != nil {
			return old, s.sent, err //nolint:wrapcheck // the error of the output
		}
		child := *t.inv
		_, _ = t.inv.Runner.Run(ctx, &child, []string{"/bin/sh", "-c", string(prog)})
	}
	s.pick(terminfo.Reset1string, terminfo.Init1string)
	s.pick(terminfo.Reset2string, terminfo.Init2string)
	s.margins()
	s.tabs()
	if err := s.file(); err != nil {
		return old, s.sent, err
	}
	s.pick(terminfo.Reset3string, terminfo.Init3string)
	if s.err == nil {
		s.err = s.Out.Flush()
	}
	return old, s.sent, s.err
}

// Describe returns the lines that tell the user about each of the three control
// characters that changed from the modes old to the modes now, or that differ
// from their default value.
func Describe(old, now applet.Termios, ti *terminfo.Terminfo) string {
	var b strings.Builder
	for _, x := range []struct {
		name  string
		index int
		def   uint8
	}{{"Erase", verase, defaultErase}, {"Kill", vkill, defaultKill}, {"Interrupt", vintr, defaultIntr}} {
		older, newer := old.Cc[x.index], now.Cc[x.index]
		if older == newer && older == x.def {
			continue
		}
		verb := "set to"
		if older == newer {
			verb = "is"
		}
		fmt.Fprintf(&b, "%s %s %s.\n", x.name, verb, charName(newer, ti))
	}
	return b.String()
}

// charName returns the name of the control character c on the terminal ti.
func charName(c uint8, ti *terminfo.Terminfo) string {
	switch {
	case c == 0:
		return "undef"
	case c == 0x7f:
		return "delete"
	case string(ti.Strings[terminfo.KeyBackspace]) == string([]byte{c}):
		return "backspace"
	case c < ' ':
		return fmt.Sprintf("control-%c (^%c)", c^0x40, c^0x40)
	case c > 0x7f:
		// ncurses writes the byte, which can be a control character
		return fmt.Sprintf("\\%03o", c)
	}
	return string(rune(c))
}

// Settle waits for a terminal that is a device, as tset of ncurses does after
// it wrote the strings.
func (t *Terminal) Settle(ctx context.Context) {
	if _, device := t.kindOf(); device {
		_ = t.inv.Sleep(ctx, settleTime)
	}
}

// KeepCR returns the modes m of a terminal that writes a carriage return as it
// is, and not as a newline.
func KeepCR(m applet.Termios) applet.Termios {
	m.Oflag &^= ocrnl
	return m
}
