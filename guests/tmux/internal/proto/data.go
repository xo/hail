package proto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/xo/hail/guests/tmux/internal/imsg"
)

// ErrData is the error of a message whose data has a wrong form.
var ErrData = errors.New("the data of the message has a wrong form")

// maxArgs is the most arguments that a command can have.
const maxArgs = 1000

// order is the byte order of the numbers. Both ends run on one host.
var order = binary.NativeEndian

// String returns the data of a message that holds one text.
func String(s string) []byte { return append([]byte(s), 0) }

// ParseString reads the data of a message that holds one text.
func ParseString(b []byte) (string, error) {
	if len(b) == 0 || b[len(b)-1] != 0 {
		return "", fmt.Errorf("reading a text with no end: %w", ErrData)
	}
	s, _, _ := bytes.Cut(b, []byte{0})
	return string(s), nil
}

// Int returns the data of a message that holds one number of 32 bits.
func Int(n int32) []byte { return order.AppendUint32(nil, uint32(n)) }

// ParseInt reads the data of a message that holds one number of 32 bits.
func ParseInt(b []byte) (int32, error) {
	if len(b) != 4 {
		return 0, fmt.Errorf("reading a number of %d bytes: %w", len(b), ErrData)
	}
	return int32(order.Uint32(b)), nil
}

// Flags returns the data of TypeIdentifyLongFlags and TypeFlags.
func Flags(f uint64) []byte { return order.AppendUint64(nil, f) }

// ParseFlags reads the data of TypeIdentifyLongFlags and TypeFlags.
func ParseFlags(b []byte) (uint64, error) {
	if len(b) != 8 {
		return 0, fmt.Errorf("reading flags of %d bytes: %w", len(b), ErrData)
	}
	return order.Uint64(b), nil
}

// Command returns the data of TypeCommand for the arguments args.
func Command(args []string) ([]byte, error) {
	if len(args) > maxArgs {
		return nil, fmt.Errorf("sending %d arguments: %w", len(args), ErrData)
	}
	b := Int(int32(len(args)))
	for _, a := range args {
		if bytes.IndexByte([]byte(a), 0) >= 0 {
			return nil, fmt.Errorf("sending the argument %q: %w", a, ErrData)
		}
		b = append(append(b, a...), 0)
	}
	if len(b) > imsg.MaxData {
		return nil, fmt.Errorf("sending a command of %d bytes: %w", len(b), imsg.ErrSize)
	}
	return b, nil
}

// ParseCommand reads the data of TypeCommand. As tmux does, it takes the last
// byte as the end of the last argument, and ignores what follows the last
// one.
func ParseCommand(b []byte) ([]string, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("reading a command of %d bytes: %w", len(b), ErrData)
	}
	n := int32(order.Uint32(b))
	b = b[4:]
	switch {
	case n == 0:
		return nil, nil
	case n < 0 || n > maxArgs || len(b) == 0:
		return nil, fmt.Errorf("reading a command of %d arguments: %w", n, ErrData)
	}
	b = b[:len(b)-1]
	args := make([]string, 0, n)
	for more := true; len(args) < int(n); {
		if !more {
			return nil, fmt.Errorf("reading argument %d of %d: %w", len(args)+1, n, ErrData)
		}
		var a []byte
		a, b, more = bytes.Cut(b, []byte{0})
		args = append(args, string(a))
	}
	return args, nil
}

// Exit is the data of TypeExit and TypeShutdown.
type Exit struct {
	Status  int32
	Message string
}

// Append appends the data to b.
func (e Exit) Append(b []byte) []byte {
	b = append(b, Int(e.Status)...)
	if e.Message != "" {
		b = append(b, String(e.Message)...)
	}
	return b
}

// ParseExit reads the data of TypeExit and TypeShutdown. No data means the
// status 0.
func ParseExit(b []byte) (Exit, error) {
	switch {
	case len(b) == 0:
		return Exit{}, nil
	case len(b) < 4:
		return Exit{}, fmt.Errorf("reading an exit of %d bytes: %w", len(b), ErrData)
	}
	e := Exit{Status: int32(order.Uint32(b))}
	if b = b[4:]; len(b) != 0 {
		s, _, _ := bytes.Cut(b[:len(b)-1], []byte{0})
		e.Message = string(s)
	}
	return e, nil
}

// Open is the data of TypeReadOpen and TypeWriteOpen. The client opens Path,
// or uses its descriptor FD when FD is not negative.
type Open struct {
	Stream int32
	FD     int32
	// Flags are the flags of open(2) of this system. Only TypeWriteOpen has
	// them.
	Flags int32
	Path  string
}

// AppendRead appends the data of TypeReadOpen to b.
func (o Open) AppendRead(b []byte) []byte {
	b = append(append(b, Int(o.Stream)...), Int(o.FD)...)
	return append(b, String(o.Path)...)
}

// AppendWrite appends the data of TypeWriteOpen to b.
func (o Open) AppendWrite(b []byte) []byte {
	b = append(append(append(b, Int(o.Stream)...), Int(o.FD)...), Int(o.Flags)...)
	return append(b, String(o.Path)...)
}

// ParseReadOpen reads the data of TypeReadOpen.
func ParseReadOpen(b []byte) (Open, error) {
	n, b, err := ints(b, 2)
	if err != nil {
		return Open{}, err
	}
	o := Open{Stream: n[0], FD: n[1]}
	o.Path, err = path(b)
	return o, err
}

// ParseWriteOpen reads the data of TypeWriteOpen.
func ParseWriteOpen(b []byte) (Open, error) {
	n, b, err := ints(b, 3)
	if err != nil {
		return Open{}, err
	}
	o := Open{Stream: n[0], FD: n[1], Flags: n[2]}
	o.Path, err = path(b)
	return o, err
}

// Stream returns the data of TypeRead and TypeWrite, which hold data of the
// stream. With no data it is the data of TypeReadCancel and TypeWriteClose.
func Stream(stream int32, data []byte) []byte { return append(Int(stream), data...) }

// ParseStream reads what Stream returns.
func ParseStream(b []byte) (stream int32, data []byte, err error) {
	n, b, err := ints(b, 1)
	if err != nil {
		return 0, nil, err
	}
	return n[0], b, nil
}

// StreamError returns the data of TypeReadDone and TypeWriteReady. The number
// errno is an error of this system, or 0.
func StreamError(stream, errno int32) []byte { return append(Int(stream), Int(errno)...) }

// ParseStreamError reads what StreamError returns.
func ParseStreamError(b []byte) (stream, errno int32, err error) {
	n, b, err := ints(b, 2)
	if err != nil {
		return 0, 0, err
	}
	if len(b) != 0 {
		return 0, 0, fmt.Errorf("reading an error with %d more bytes: %w", len(b), ErrData)
	}
	return n[0], n[1], nil
}

// ints reads count numbers of 32 bits and returns the rest.
func ints(b []byte, count int) ([]int32, []byte, error) {
	if len(b) < 4*count {
		return nil, nil, fmt.Errorf("reading %d numbers from %d bytes: %w", count, len(b), ErrData)
	}
	n := make([]int32, count)
	for i := range n {
		n[i] = int32(order.Uint32(b[4*i:]))
	}
	return n, b[4*count:], nil
}

// path reads the path at the end of a message. A message with a descriptor
// can leave it out.
func path(b []byte) (string, error) {
	if len(b) == 0 {
		return "", nil
	}
	return ParseString(b)
}
