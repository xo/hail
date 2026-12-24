package sysctl

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// ints returns the numbers v as a kernel holds them, with 32 bits each.
func ints(v ...uint32) []byte {
	var b []byte
	for _, n := range v {
		b = binary.NativeEndian.AppendUint32(b, n)
	}
	return b
}

// longs returns the numbers v with 64 bits each.
func longs(v ...uint64) []byte {
	var b []byte
	for _, n := range v {
		b = binary.NativeEndian.AppendUint64(b, n)
	}
	return b
}

// TestFormatParam writes values in the forms that sysctl(8) of FreeBSD has
// in its source.
func TestFormatParam(t *testing.T) {
	number := func(size int, unsigned bool, format string, data []byte) applet.Param {
		return applet.Param{Kind: applet.ParamInt, Size: size, Unsigned: unsigned, Format: format, Data: data}
	}
	pack := func(format string, data []byte) applet.Param {
		return applet.Param{Kind: applet.ParamStruct, Format: format, Data: data}
	}
	tests := []struct {
		name string
		p    applet.Param
		want string
	}{
		{"string", applet.Param{Kind: applet.ParamString, Data: []byte("FreeBSD\x00\x00")}, "FreeBSD"},
		{"empty string", applet.Param{Kind: applet.ParamString}, ""},
		{"version", applet.Param{Kind: applet.ParamString, Data: []byte("a\n    b\n\x00")}, "a\n    b"},
		{"int", number(4, false, "I", ints(0xffffffff)), "-1"},
		{"uint", number(4, true, "IU", ints(0xffffffff)), "4294967295"},
		{"array", number(8, false, "L", longs(1, 2, 3)), "1 2 3"},
		{"u8", number(1, true, "CU", []byte{200}), "200"},
		{"s8", number(1, false, "C", []byte{200}), "-56"},
		{"u16", number(2, true, "SU", binary.NativeEndian.AppendUint16(nil, 65535)), "65535"},
		{"u64", number(8, true, "QU", longs(1<<64-1)), "18446744073709551615"},
		{"temperature", number(4, false, "IK", ints(3012)), "28.1C"},
		{"temperature in thousandths", number(4, false, "IK3", ints(300650)), "27.500C"},
		{"timeval", pack("S,timeval", longs(1700000000, 123456)), "{ sec = 1700000000, usec = 123456 } Tue Nov 14 22:13:20 2023"},
		{"timeval of 32 bits", pack("S,timeval", ints(1700000000, 5)), "{ sec = 1700000000, usec = 5 } Tue Nov 14 22:13:20 2023"},
		{"timespec", pack("S,timespec", longs(1700000000, 7)), "{ sec = 1700000000, nsec = 7 } Tue Nov 14 22:13:20 2023"},
		{"loadavg", pack("S,loadavg", append(ints(2048, 1024, 512, 0), longs(2048)...)), "{ 1.00 0.50 0.25 }"},
		{"loadavg of 32 bits", pack("S,loadavg", ints(2048, 1024, 512, 2048)), "{ 1.00 0.50 0.25 }"},
		{"clockinfo", pack("S,clockinfo", ints(1000, 1000, 0, 127, 8126)), "{ hz = 1000, tick = 1000, profhz = 8126, stathz = 127 }"},
		{"clockinfo of OpenBSD", pack("S,clockinfo", ints(100, 10000, 100, 1000)), "{ hz = 100, tick = 10000, profhz = 1000, stathz = 100 }"},
	}
	for _, tt := range tests {
		got, err := formatParam(tt.p, time.UTC)
		if err != nil || got != tt.want {
			t.Errorf("%s: got %q, %v, want %q", tt.name, got, err, tt.want)
		}
	}
	for _, p := range []applet.Param{
		pack("S,vmtotal", make([]byte, 64)), pack("S,loadavg", make([]byte, 24)), pack("S,timeval", nil),
		number(4, false, "I", nil), number(4, false, "I", []byte{1}), number(3, false, "I", make([]byte, 8)),
	} {
		if got, err := formatParam(p, time.UTC); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%+v: got %q, %v", p, got, err)
		}
	}
}

// TestParseParam turns values into the bytes that the kernel takes.
func TestParseParam(t *testing.T) {
	i4 := applet.Param{Kind: applet.ParamInt, Size: 4}
	u1 := applet.Param{Kind: applet.ParamInt, Size: 1, Unsigned: true}
	for _, tt := range []struct {
		p    applet.Param
		text string
		want []byte
		err  error
	}{
		{i4, "-1", ints(0xffffffff), nil},
		{i4, "0x10, 2", ints(16, 2), nil},
		{i4, "", nil, errValue},
		{i4, "x", nil, errValue},
		{i4, "2147483648", nil, errValue},
		{u1, "255", []byte{255}, nil},
		{u1, "-1", nil, errValue},
		{applet.Param{Kind: applet.ParamString}, "a b", []byte("a b"), nil},
		{applet.Param{}, "1", nil, errors.ErrUnsupported},
	} {
		got, err := parseParam(tt.p, tt.text)
		if !bytes.Equal(got, tt.want) || !errors.Is(err, tt.err) {
			t.Errorf("%q: got %v, %v", tt.text, got, err)
		}
	}
}

// fakeParams is a kernel with parameters for the tests.
type fakeParams struct {
	names []string
	m     map[string]applet.Param
	set   map[string][]byte
}

func (f *fakeParams) Names(_ context.Context, prefix string) ([]string, error) {
	var list []string
	for _, n := range f.names {
		if prefix == "" || n == prefix || strings.HasPrefix(n, prefix+".") {
			list = append(list, n)
		}
	}
	if list == nil {
		return nil, applet.ErrNotFound
	}
	return list, nil
}

func (f *fakeParams) Param(name string) (applet.Param, error) {
	p, ok := f.m[name]
	if !ok {
		return p, applet.ErrNotFound
	}
	if name == "kern.secret" {
		return p, fs.ErrPermission
	}
	return p, nil
}

func (f *fakeParams) SetParam(name string, data []byte) error {
	if name == "kern.ostype" {
		return fs.ErrPermission
	}
	f.set[name] = data
	return nil
}

// TestParams runs the applet on a system without /proc/sys.
func TestParams(t *testing.T) {
	const names = "kern.ostype\nkern.maxproc\nkern.clockrate\nkern.secret\nvm.stats.a\n"
	for _, tt := range []struct {
		args, out, err string
		status         int
		set            string
	}{
		{"kern.ostype", "kern.ostype = NetBSD\n", "", 0, ""},
		{"kern/ostype", "kern.ostype = NetBSD\n", "", 0, ""},
		{"-n kern.ostype", "NetBSD\n", "", 0, ""},
		{"-b kern.ostype", "NetBSD", "", 0, ""},
		{"kern", "kern.ostype = NetBSD\nkern.maxproc = 1044\n", "", 0, ""},
		{"-a", "kern.ostype = NetBSD\nkern.maxproc = 1044\nvm.stats.a = 7\n", "", 0, ""},
		{"-a -N", names, "", 0, ""},
		{"-a -r stats", "vm.stats.a = 7\n", "", 0, ""},
		{"none.x", "", "sysctl: cannot stat none.x: No such file or directory\n", 1, ""},
		{"-e none.x", "", "", 0, ""},
		{"kern.secret", "", "sysctl: permission denied on key 'kern.secret'\n", 1, ""},
		{"-w kern.maxproc=2000", "kern.maxproc = 2000\n", "", 0, "kern.maxproc"},
		{"kern.maxproc=many", "", "sysctl: setting key \"kern.maxproc\": Invalid argument\n", 1, ""},
		{"kern.ostype=x", "", "sysctl: setting key \"kern.ostype\": Permission denied\n", 1, ""},
		{"none.x=1", "", "sysctl: cannot stat none.x: No such file or directory\n", 1, ""},
		{"kern.secret=5", "kern.secret = 5\n", "", 0, "kern.secret"},
	} {
		f := &fakeParams{
			names: strings.Fields(names), set: make(map[string][]byte),
			m: map[string]applet.Param{
				"kern.ostype":    {Kind: applet.ParamString, Data: []byte("NetBSD\x00")},
				"kern.maxproc":   {Kind: applet.ParamInt, Size: 4, Data: ints(1044)},
				"kern.clockrate": {Format: "S,other", Data: ints(1)},
				"kern.secret":    {Kind: applet.ParamInt, Size: 4},
				"vm.stats.a":     {Kind: applet.ParamInt, Size: 4, Data: ints(7)},
			},
		}
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"sysctl"}, strings.Fields(tt.args)...), Stdin: strings.NewReader(""),
			Stdout: &stdout, Stderr: &stderr, Host: applet.Host{Params: f}, Applet: "sysctl",
			FS: vfs.NewMem(), Dir: "/",
		}
		st := Sysctl.Run(context.Background(), inv).Status
		if st != tt.status || stdout.String() != tt.out || stderr.String() != tt.err {
			t.Errorf("%s: got %d %q %q, want %d %q %q", tt.args, st, stdout.String(), stderr.String(), tt.status, tt.out, tt.err)
		}
		if _, ok := f.set[tt.set]; len(f.set) > 1 || ok != (tt.set != "") {
			t.Errorf("%s: set %v", tt.args, f.set)
		}
	}
}

// FuzzFormatParam checks that no value of a kernel stops the applet.
func FuzzFormatParam(f *testing.F) {
	f.Add(1, 4, false, "IK9", []byte("abcd"))
	f.Add(0, 0, false, "S,loadavg", make([]byte, 24))
	f.Fuzz(func(_ *testing.T, kind, size int, unsigned bool, format string, data []byte) {
		_, _ = formatParam(applet.Param{Kind: applet.ParamKind(kind), Size: size, Unsigned: unsigned, Format: format, Data: data}, time.UTC)
	})
}
