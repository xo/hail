package applet

// Termios holds the settings of a terminal, as struct termios of the
// kernel of Linux holds them. The bits of the flags are those of the
// system.
type Termios struct {
	Iflag, Oflag, Cflag, Lflag uint32
	// Line is the line discipline.
	Line uint8
	// Cc holds the control characters, by their index, such as VINTR.
	Cc [19]uint8
	// Ispeed and Ospeed are the speeds of input and output in bits per
	// second, or 0 when the speed is in Cflag only.
	Ispeed, Ospeed uint32
}

// WinSize is the size of the window of a terminal.
type WinSize struct {
	Rows, Cols, XPixel, YPixel uint16
}

// When a new setting of a terminal takes effect, for SetAttr.
const (
	// SetNow changes the settings at once.
	SetNow = iota
	// SetDrain changes them after the output is written.
	SetDrain
	// SetFlush changes them after the output is written, and drops the
	// input that was not read.
	SetFlush
)

// Terminals is the part of the host that reads and changes terminals, for
// mesg, stty, clear and reset. f is a file of an invocation, such as
// inv.Stdin. A file that is not a terminal fails with ENOTTY.
type Terminals interface {
	// Name returns the path of the terminal f, as ttyname(3) does.
	Name(f any) (string, error)
	// Attr returns the settings of the terminal f.
	Attr(f any) (Termios, error)
	// SetAttr changes the settings of the terminal f, at the time when.
	SetAttr(f any, when int, t Termios) error
	// Size returns the size of the window of the terminal f.
	Size(f any) (WinSize, error)
	// SetSize changes the size of the window of the terminal f.
	SetSize(f any, ws WinSize) error
}
