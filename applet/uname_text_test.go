package applet

import (
	"encoding/binary"
	"testing"
)

// TestWindowsUname tests the names of Windows. RtlGetVersion gives 10.0 for
// Windows 11 too.
func TestWindowsUname(t *testing.T) {
	got := windowsUname(windowsVersion{10, 0, 22631, 4602}, "box", "amd64")
	want := Uname{Sysname: "MINGW64_NT-10.0-22631", Nodename: "box", Release: "10.0.22631", Version: "Build 22631.4602", Machine: "x86_64"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	got = windowsUname(windowsVersion{6, 3, 9600, 0}, "old", "arm64")
	want = Uname{Sysname: "MINGW64_NT-6.3-9600", Nodename: "old", Release: "6.3.9600", Version: "Build 9600", Machine: "aarch64"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestUnameOS tests the names of uname -o.
func TestUnameOS(t *testing.T) {
	for in, want := range map[string]string{
		"Linux": "GNU/Linux", "FreeBSD": "FreeBSD", "Darwin": "Darwin",
		"MINGW64_NT-10.0-22631": "Msys", "MINGW64_NT-": "MINGW64_NT-", "": "",
	} {
		if got := UnameOS(in); got != want {
			t.Errorf("UnameOS(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestBuiltProcessor tests the names of uname -p that no parameter of the
// kernel gives.
func TestBuiltProcessor(t *testing.T) {
	for _, tt := range [][3]string{
		{"darwin", "arm64", "arm"}, {"darwin", "amd64", "i386"},
		{"openbsd", "amd64", "amd64"}, {"openbsd", "arm64", "aarch64"},
		{"freebsd", "amd64", ""}, {"netbsd", "amd64", ""},
	} {
		if got := builtProcessor(tt[0], tt[1]); got != tt[2] {
			t.Errorf("builtProcessor(%s, %s) = %q, want %q", tt[0], tt[1], got, tt[2])
		}
	}
}

// TestHostIDs reads the identifiers of the systems other than Linux.
func TestHostIDs(t *testing.T) {
	b := binary.NativeEndian.AppendUint32(nil, 0x1a2b3c4d)
	if id, ok := hostIDOf(b); !ok || id != 0x1a2b3c4d {
		t.Errorf("an int gave %x, %v", id, ok)
	}
	b = binary.NativeEndian.AppendUint64(nil, 0xffffffff1a2b3c4d)
	if id, ok := hostIDOf(b); !ok || id != 0x1a2b3c4d {
		t.Errorf("a long gave %x, %v", id, ok)
	}
	if _, ok := hostIDOf(nil); ok {
		t.Error("no bytes gave an identifier")
	}
	if id, ok := guidHostID("2f9a51c0-7a1e-4d0b-9c39-0123456789ab"); !ok || id != 0x2f9a51c0 {
		t.Errorf("a GUID gave %x, %v", id, ok)
	}
	for _, s := range []string{"", "2f9a51c", "zzzzzzzz-1", "+2f9a51c-1"} {
		if _, ok := guidHostID(s); ok {
			t.Errorf("%q gave an identifier", s)
		}
	}
}
