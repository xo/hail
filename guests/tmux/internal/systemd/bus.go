//go:build linux && !wasip2

package systemd

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// This file is the part of D-Bus that one call to systemd needs. The
// specification is https://dbus.freedesktop.org/doc/dbus-specification.html.

// maxMessage is the largest message that this code reads.
const maxMessage = 1 << 20

var errBus = errors.New("the bus sent a wrong message")

// The types of a message.
const (
	typeCall   = 1
	typeReturn = 2
	typeError  = 3
	typeSignal = 4
)

// The fields of a header.
const (
	fieldPath        = 1
	fieldInterface   = 2
	fieldMember      = 3
	fieldErrorName   = 4
	fieldReply       = 5
	fieldDestination = 6
	fieldSignature   = 8
)

// encoder writes values in the little endian form of the bus.
type encoder struct{ b []byte }

func (e *encoder) align(n int) {
	for len(e.b)%n != 0 {
		e.b = append(e.b, 0)
	}
}

func (e *encoder) uint32(n uint32) {
	e.align(4)
	e.b = binary.LittleEndian.AppendUint32(e.b, n)
}

func (e *encoder) string(s string) {
	e.uint32(uint32(len(s)))
	e.b = append(append(e.b, s...), 0)
}

func (e *encoder) signature(s string) {
	e.b = append(append(append(e.b, byte(len(s))), s...), 0)
}

// array writes the length of what fill writes. The elements start at a
// multiple of align, and the length does not count the bytes before that.
func (e *encoder) array(align int, fill func()) {
	e.uint32(0)
	at := len(e.b) - 4
	e.align(align)
	start := len(e.b)
	fill()
	binary.LittleEndian.PutUint32(e.b[at:], uint32(len(e.b)-start))
}

// message is a message that arrived. Only its body can hold a value that the
// callers read.
type message struct {
	kind      byte
	reply     uint32
	member    string
	errorName string
	body      []byte
}

// decoder reads values.
type decoder struct {
	b   []byte
	pos int
	err error
}

func (d *decoder) align(n int) {
	for d.pos%n != 0 {
		d.pos++
	}
}

func (d *decoder) bytes(n int) []byte {
	if d.err != nil || n < 0 || d.pos+n > len(d.b) {
		d.err = errBus
		return make([]byte, min(max(n, 0), 8))
	}
	d.pos += n
	return d.b[d.pos-n : d.pos]
}

func (d *decoder) uint32() uint32 {
	d.align(4)
	return binary.LittleEndian.Uint32(d.bytes(4))
}

func (d *decoder) string() string {
	n := d.uint32()
	if n > maxMessage {
		d.err = errBus
		return ""
	}
	s := string(d.bytes(int(n)))
	d.bytes(1)
	return s
}

func (d *decoder) signature() string {
	s := string(d.bytes(int(d.bytes(1)[0])))
	d.bytes(1)
	return s
}

// bus is a connection to the bus of the user.
type bus struct {
	conn   net.Conn
	r      *bufio.Reader
	serial uint32
}

// address returns the path of the socket of the bus of the user.
func address(getenv func(string) string) (string, error) {
	for one := range strings.SplitSeq(getenv("DBUS_SESSION_BUS_ADDRESS"), ";") {
		options, ok := strings.CutPrefix(one, "unix:")
		if !ok {
			continue
		}
		for option := range strings.SplitSeq(options, ",") {
			if path, ok := strings.CutPrefix(option, "path="); ok {
				return path, nil
			}
			if name, ok := strings.CutPrefix(option, "abstract="); ok {
				return "@" + name, nil
			}
		}
	}
	if dir := getenv("XDG_RUNTIME_DIR"); dir != "" {
		return dir + "/bus", nil
	}
	return "", errors.New("the environment names no bus")
}

func dial(getenv func(string) string, deadline time.Time) (*bus, error) {
	path, err := address(getenv)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", path, time.Until(deadline))
	if err != nil {
		return nil, fmt.Errorf("connecting to the bus: %w", err)
	}
	b := &bus{conn: conn, r: bufio.NewReader(conn)}
	if err := b.start(deadline); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return b, nil
}

func (b *bus) start(deadline time.Time) error {
	if err := b.conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("setting the time limit of the bus: %w", err)
	}
	uid := hex.EncodeToString([]byte(strconv.Itoa(os.Getuid())))
	if _, err := io.WriteString(b.conn, "\x00AUTH EXTERNAL "+uid+"\r\n"); err != nil {
		return fmt.Errorf("signing in to the bus: %w", err)
	}
	line, err := b.r.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "OK ") {
		return fmt.Errorf("signing in to the bus, which said %q: %w", strings.TrimSpace(line), errors.Join(errBus, err))
	}
	if _, err := io.WriteString(b.conn, "BEGIN\r\n"); err != nil {
		return fmt.Errorf("signing in to the bus: %w", err)
	}
	const name = "org.freedesktop.DBus"
	if _, err := b.call(name, "/org/freedesktop/DBus", name, "Hello", "", nil, nil); err != nil {
		return err
	}
	return nil
}

// callError is the error that the other side of a call gave.
type callError struct{ name, text string }

func (e *callError) Error() string {
	if e.text != "" {
		return e.text
	}
	return e.name
}

// call calls a method and waits for the answer. Each signal that arrives
// before the answer goes to other.
func (b *bus) call(dest, path, iface, member, signature string, body []byte, other func(message)) (message, error) {
	b.serial++
	e := &encoder{b: []byte{'l', typeCall, 0, 1}}
	e.uint32(uint32(len(body)))
	e.uint32(b.serial)
	e.array(8, func() {
		for _, f := range []struct {
			code      byte
			sign, val string
		}{
			{fieldPath, "o", path},
			{fieldInterface, "s", iface},
			{fieldMember, "s", member},
			{fieldDestination, "s", dest},
			{fieldSignature, "g", signature},
		} {
			if f.val == "" {
				continue
			}
			e.align(8)
			e.b = append(e.b, f.code)
			e.signature(f.sign)
			if f.sign == "g" {
				e.signature(f.val)
			} else {
				e.string(f.val)
			}
		}
	})
	e.align(8)
	if _, err := b.conn.Write(append(e.b, body...)); err != nil {
		return message{}, fmt.Errorf("calling %s: %w", member, err)
	}
	for {
		m, err := b.read()
		if err != nil {
			return message{}, fmt.Errorf("calling %s: %w", member, err)
		}
		switch {
		case m.kind == typeReturn && m.reply == b.serial:
			return m, nil
		case m.kind == typeError && m.reply == b.serial:
			d := decoder{b: m.body}
			return message{}, fmt.Errorf("calling %s: %w", member, &callError{m.errorName, d.string()})
		case m.kind == typeSignal && other != nil:
			other(m)
		}
	}
}

func (b *bus) read() (message, error) {
	head := make([]byte, 16)
	if _, err := io.ReadFull(b.r, head); err != nil {
		return message{}, fmt.Errorf("reading the bus: %w", err)
	}
	size := binary.LittleEndian.Uint32(head[4:])
	fields := binary.LittleEndian.Uint32(head[12:])
	if head[0] != 'l' || size > maxMessage || fields > maxMessage {
		return message{}, errBus
	}
	padded := (fields + 7) &^ 7
	rest := make([]byte, padded+size)
	if _, err := io.ReadFull(b.r, rest); err != nil {
		return message{}, fmt.Errorf("reading the bus: %w", err)
	}
	m := message{kind: head[1], body: rest[padded:]}
	d := &decoder{b: rest[:fields]}
	for d.pos < len(d.b) && d.err == nil {
		d.align(8)
		code := d.bytes(1)[0]
		switch sign := d.signature(); sign {
		case "s", "o":
			s := d.string()
			switch code {
			case fieldMember:
				m.member = s
			case fieldErrorName:
				m.errorName = s
			}
		case "g":
			d.signature()
		case "u":
			if n := d.uint32(); code == fieldReply {
				m.reply = n
			}
		default:
			return message{}, errBus
		}
	}
	return m, d.err
}

func (b *bus) close() { _ = b.conn.Close() }
