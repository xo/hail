package applet

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
)

// TestOidParam reads the kinds and the formats of FreeBSD, whose values are
// in <sys/sysctl.h>, and of macOS, which has fewer kinds.
func TestOidParam(t *testing.T) {
	for _, tt := range []struct {
		kind   uint32
		format string
		want   Param
	}{
		// CTLTYPE_INT with CTLFLAG_RD.
		{0x80000000 | oidInt, "I", Param{Kind: ParamInt, Size: 4}},
		{0xc0000000 | oidUint, "IU", Param{Kind: ParamInt, Size: 4, Unsigned: true}},
		{oidLong, "L", Param{Kind: ParamInt, Size: 8}},
		{oidUlong, "LU", Param{Kind: ParamInt, Size: 8, Unsigned: true}},
		{oidU8, "CU", Param{Kind: ParamInt, Size: 1, Unsigned: true}},
		{oidS16, "S", Param{Kind: ParamInt, Size: 2}},
		{oidS64, "Q", Param{Kind: ParamInt, Size: 8}},
		{oidString, "A", Param{Kind: ParamString}},
		{oidStruct, "S,timeval", Param{Kind: ParamStruct}},
		{oidNode, "N", Param{Kind: ParamStruct}},
		// The forms of macOS.
		{oidInt, "IU", Param{Kind: ParamInt, Size: 4, Unsigned: true}},
		{oidInt, "LU", Param{Kind: ParamInt, Size: 8, Unsigned: true}},
		{oidS64, "QU", Param{Kind: ParamInt, Size: 8, Unsigned: true}},
	} {
		tt.want.Format = tt.format
		got := oidParam(tt.kind, tt.format, 8)
		if got.Kind != tt.want.Kind || got.Size != tt.want.Size || got.Unsigned != tt.want.Unsigned || got.Format != tt.want.Format {
			t.Errorf("%#x %s: got %+v, want %+v", tt.kind, tt.format, got, tt.want)
		}
	}
}

// TestNetbsdParam reads the flags of the nodes of NetBSD.
func TestNetbsdParam(t *testing.T) {
	if p := netbsdParam("kern.boottime", 5); p.Kind != ParamStruct || p.Format != "S,timespec" {
		t.Errorf("kern.boottime is %+v", p)
	}
	if p := netbsdParam("hw.physmem64", 4|netbsdUnsigned); p.Kind != ParamInt || p.Size != 8 || !p.Unsigned {
		t.Errorf("hw.physmem64 is %+v", p)
	}
	if p := netbsdParam("kern.ostype", 3); p.Kind != ParamString {
		t.Errorf("kern.ostype is %+v", p)
	}
	if p := netbsdParam("kern.expose_address", 6); p.Size != 1 {
		t.Errorf("a bool is %+v", p)
	}
}

// TestOpenbsdNames lists the names of the table of OpenBSD.
func TestOpenbsdNames(t *testing.T) {
	names, err := openbsdNames("net.inet")
	if err != nil || !slices.Equal(names, []string{"net.inet.ip.forwarding", "net.inet.ip.ttl"}) {
		t.Errorf("got %q, %v", names, err)
	}
	if _, err := openbsdNames("ker"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ker gave %v", err)
	}
	if names, err := openbsdNames(""); err != nil || len(names) != len(openbsdParams) {
		t.Errorf("got %d names, %v", len(names), err)
	}
}

// TestReadGrowing reads a value that grows between two calls.
func TestReadGrowing(t *testing.T) {
	errSmall := errors.New("small")
	small := func(err error) bool { return err == errSmall }
	size, calls := 10, 0
	b, err := readGrowing(func(buf []byte) (int, error) {
		calls++
		if buf == nil {
			return size, nil
		}
		if calls == 2 {
			size = 1000
		}
		if len(buf) < size {
			return 0, errSmall
		}
		return copy(buf, bytes.Repeat([]byte("x"), size)), nil
	}, small)
	if err != nil || len(b) != 1000 {
		t.Errorf("got %d bytes, %v", len(b), err)
	}
	if _, err := readGrowing(func([]byte) (int, error) { return maxParam + 1, nil }, small); err != errParamSize {
		t.Errorf("a value past the bound gave %v", err)
	}
	if _, err := readGrowing(func(b []byte) (int, error) {
		if b == nil {
			return 1, nil
		}
		return 0, errSmall
	}, small); err != errSmall {
		t.Errorf("a value that always grows gave %v", err)
	}
}

// TestTimeSeconds reads the seconds of kern.boottime.
func TestTimeSeconds(t *testing.T) {
	b := binary.NativeEndian.AppendUint64(nil, 1700000000)
	for _, n := range []int{4, 8} {
		if s, ok := timeSeconds(append(b[:8:8], make([]byte, n)...)); !ok || s != 1700000000 {
			t.Errorf("a struct of %d bytes gave %d, %v", 8+n, s, ok)
		}
	}
	b = binary.NativeEndian.AppendUint32(binary.NativeEndian.AppendUint32(nil, 1700000000), 5)
	if s, ok := timeSeconds(b); !ok || s != 1700000000 {
		t.Errorf("a struct of 8 bytes gave %d, %v", s, ok)
	}
	if _, ok := timeSeconds(nil); ok {
		t.Error("no bytes gave a time")
	}
}
