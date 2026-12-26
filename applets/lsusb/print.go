package lsusb

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/sysdev"
)

// desc is a descriptor. Its first byte is its length and its second byte its
// type. A read after its end gives 0, so a device that lies about a length
// can do no harm.
type desc []byte

func (d desc) u8(at int) int {
	if at < 0 || at >= len(d) {
		return 0
	}
	return int(d[at])
}

func (d desc) u16(at int) int {
	return d.u8(at) | d.u8(at+1)<<8
}

func (d desc) u24(at int) int {
	return d.u16(at) | d.u8(at+2)<<16
}

func (d desc) u32(at int) uint32 {
	return uint32(d.u16(at)) | uint32(d.u16(at+2))<<16
}

// bits returns a number of size bytes. A field for bits can have more than
// 4 bytes, whose bits after 32 have no meaning.
func (d desc) bits(at, size int) uint32 {
	var b [4]byte
	for i := range min(size, 4) {
		b[i] = byte(d.u8(at + i))
	}
	return binary.LittleEndian.Uint32(b[:])
}

// from returns the bytes from at on.
func (d desc) from(at int) desc {
	if at >= len(d) {
		return nil
	}
	return d[at:]
}

// guid returns the 16 bytes at at in the form of a GUID.
func (d desc) guid(at int) string {
	return fmt.Sprintf("{%08x-%04x-%04x-%02x%02x-%x}", d.u32(at), d.u16(at+4), d.u16(at+6), d.u8(at+8), d.u8(at+9), pad(d.from(at+10), 6))
}

// pad returns the first n bytes of b, with zeros for those that are missing.
func pad(b []byte, n int) []byte {
	return append(append([]byte(nil), b[:min(len(b), n)]...), make([]byte, n-min(len(b), n))...)
}

// printer writes the descriptors of a device.
type printer struct {
	out  *bufio.Writer
	list *sysdev.List
	// dev is the device, which knows its strings.
	dev *device
}

// The columns where the values of fields end. The fields of a class of
// devices share one.
const (
	narrow = 25
	middle = 34
	wide   = 37
)

// line writes a line after in blanks.
func (p *printer) line(in int, format string, args ...any) {
	fmt.Fprintf(p.out, "%*s"+format+"\n", append([]any{in, ""}, args...)...)
}

// field writes the name and the value of a field after in blanks. The value
// ends at the column end, and note comes after it.
func (p *printer) field(in, end int, name, value, note string) {
	p.line(in, "%s %*s%s", name, end-len(name)-1, value, note)
}

// num writes a field with a decimal number.
func (p *printer) num(in, end int, name string, n int, note string) {
	p.field(in, end, name, fmt.Sprint(n), note)
}

// hex writes a field with a number of digits digits in base 16.
func (p *printer) hex(in, end int, name string, digits int, n uint32, note string) {
	p.field(in, end, name, fmt.Sprintf("0x%0*x", digits, n), note)
}

// left writes a field whose value starts at the column 21.
func (p *printer) left(in int, name, value string) {
	p.line(in, "%-20s %s", name, value)
}

// str writes a field with the number of a string and the string.
func (p *printer) str(in, end int, name string, n int) {
	p.num(in, end, name, n, " "+p.dev.text(n))
}

// set writes the name of each bit of v that is set, and nothing for a bit
// whose name is "".
func (p *printer) set(in int, v uint32, names []string) {
	for i, name := range names {
		if v>>i&1 != 0 && name != "" {
			p.line(in, "%s", name)
		}
	}
}

// raw writes the bytes of a descriptor that lsusb does not decode.
func (p *printer) raw(in int, label string, d desc) {
	p.line(in, "%s  %s", label, d)
}

// String returns the bytes in base 16.
func (d desc) String() string {
	return fmt.Sprintf("% x", []byte(d))
}

// name returns the name of the key of one level, such as "HID 21".
func (p *printer) name(kind, key string) string {
	return p.list.Name(kind + " " + key)
}

// class returns the names of a class, a subclass and a protocol.
func (p *printer) class(class, sub, proto int) (string, string, string) {
	c := "C " + hex2(class)
	return orUnknown(p.list.Name(c)), orUnknown(p.list.Name(c, hex2(sub))), p.list.Name(c, hex2(sub), hex2(proto))
}

func hex2(n int) string { return fmt.Sprintf("%02x", n) }

func hex4(n int) string { return fmt.Sprintf("%04x", n) }

// orUnknown returns s, or what lsusb writes for a class without a name.
func orUnknown(s string) string {
	if s == "" {
		return "[unknown]"
	}
	return s
}

// pick returns the name with the number i, or other.
func pick(names []string, i int, other string) string {
	if i < 0 || i >= len(names) || names[i] == "" {
		return other
	}
	return names[i]
}

// bcd returns a version, such as 2.10.
func bcd(n int) string {
	return fmt.Sprintf("%x.%02x", n>>8, n&0xff)
}

// endpoint returns the address of an endpoint in words.
func endpoint(addr int) string {
	way := "OUT"
	if addr&0x80 != 0 {
		way = "IN"
	}
	return fmt.Sprintf("EP %d %s", addr&15, way)
}

// yes returns Yes or No.
func yes(ok bool) string {
	if ok {
		return "Yes"
	}
	return "No"
}

// indexed returns the name of a field of an array.
func indexed(name string, width, i int) string {
	return fmt.Sprintf("%s(%*d)", name, width, i)
}

// words joins the names of the bits of v, each after a blank.
func words(v uint32, names []string) string {
	var b strings.Builder
	for i, name := range names {
		if v>>i&1 != 0 {
			b.WriteString(" " + name)
		}
	}
	return b.String()
}
