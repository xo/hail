package applet

import (
	"encoding/binary"
	"reflect"
	"testing"
)

// cBuilder makes a buffer as the C library fills it.
type cBuilder struct {
	cMemory
}

// add puts b in the buffer, and returns its address.
func (c *cBuilder) add(b []byte) uint64 {
	p := c.base + uint64(len(c.buf))
	c.buf = append(c.buf, b...)
	return p
}

func (c *cBuilder) text(s string) uint64 {
	return c.add(append([]byte(s), 0))
}

// TestDecodePasswd checks a structure passwd, with a pointer that is NULL.
func TestDecodePasswd(t *testing.T) {
	c := cBuilder{cMemory{base: 0x7000_0000_1000}}
	st := make([]byte, passwdSize)
	binary.LittleEndian.PutUint64(st[0:], c.text("user"))
	binary.LittleEndian.PutUint32(st[16:], 501)
	binary.LittleEndian.PutUint32(st[20:], 20)
	binary.LittleEndian.PutUint64(st[48:], c.text("/Users/user"))
	binary.LittleEndian.PutUint64(st[56:], c.text("/bin/zsh"))
	want := User{Name: "user", UID: 501, GID: 20, Home: "/Users/user", Shell: "/bin/zsh"}
	if got := decodePasswd(st, c.cMemory); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestDecodeGroup checks a structure group, with members and with a list of
// members that has no end in the buffer.
func TestDecodeGroup(t *testing.T) {
	c := cBuilder{cMemory{base: 0x1000}}
	st := make([]byte, groupSize)
	binary.LittleEndian.PutUint64(st[0:], c.text("admin"))
	binary.LittleEndian.PutUint32(st[16:], 80)
	var list []byte
	for _, name := range []string{"root", "user"} {
		list = binary.LittleEndian.AppendUint64(list, c.text(name))
	}
	binary.LittleEndian.PutUint64(st[24:], c.add(list))
	want := Group{Name: "admin", GID: 80, Members: []string{"root", "user"}}
	if got := decodeGroup(st, c.cMemory); !reflect.DeepEqual(got, want) {
		t.Errorf("without an end, got %+v, want %+v", got, want)
	}
	c.add(make([]byte, 8))
	if got := decodeGroup(st, c.cMemory); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	binary.LittleEndian.PutUint64(st[24:], 0)
	if got := decodeGroup(st, c.cMemory); got.Members != nil {
		t.Errorf("without a list, got the members %q", got.Members)
	}
}
