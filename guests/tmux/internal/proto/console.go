package proto

import "fmt"

// The types of the messages of a client that keeps its terminal, because its
// system cannot pass a file through a socket (D103). C tmux has none of them, and
// neither side sends one on Unix. The numbers are apart from those of C.
const (
	// TypeIdentifyConsole takes the place of the two files. Its data is a
	// ConsoleSize.
	TypeIdentifyConsole Type = iota + 900
	// TypeConsoleSize tells of a new size, with the same data.
	TypeConsoleSize
	// TypeConsoleInput holds bytes that the user typed.
	TypeConsoleInput
	// TypeConsoleWritten holds the number of bytes of the output that the
	// client wrote since the last one. It is an answer to TypeConsoleOutput.
	TypeConsoleWritten
	// TypeConsoleStart asks the client to read its console in the raw mode, and
	// TypeConsoleStop to give it back. Both have no data.
	TypeConsoleStart
	TypeConsoleStop
	// TypeConsoleOutput holds bytes for the console.
	TypeConsoleOutput
)

// IsConsole reports whether t is one of these types.
func (t Type) IsConsole() bool { return t >= TypeIdentifyConsole && t <= TypeConsoleOutput }

// ConsoleWindow is the most bytes of output that a client got and did not write
// yet.
const ConsoleWindow = 64 << 10

// ConsoleSize is the size of a console. XPixel and YPixel are the size of the
// whole console in pixels, or 0.
type ConsoleSize struct{ Cols, Rows, XPixel, YPixel int }

// Append appends the data to b.
func (s ConsoleSize) Append(b []byte) []byte {
	for _, n := range []int{s.Cols, s.Rows, s.XPixel, s.YPixel} {
		b = append(b, Int(int32(n))...) //nolint:gosec // the peer looks at the number
	}
	return b
}

// ParseConsoleSize reads the data of TypeIdentifyConsole and TypeConsoleSize.
func ParseConsoleSize(b []byte) (ConsoleSize, error) {
	const most = 1<<16 - 1 // as in the struct winsize of Unix
	var n [4]int
	if len(b) != 4*len(n) {
		return ConsoleSize{}, fmt.Errorf("reading a size of %d bytes: %w", len(b), ErrData)
	}
	for i := range n {
		n[i] = int(int32(order.Uint32(b[4*i:]))) //nolint:gosec // the next line looks at it
		if n[i] < 0 || n[i] > most {
			return ConsoleSize{}, fmt.Errorf("reading the size %d: %w", n[i], ErrData)
		}
	}
	return ConsoleSize{n[0], n[1], n[2], n[3]}, nil
}
