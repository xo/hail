package proto

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/imsg"
)

func TestTypesHaveTheNumbersOfTmux(t *testing.T) {
	t.Parallel()
	for typ, want := range map[Type]uint32{
		TypeVersion: 12, TypeHello: 13, TypeIdentifyFlags: 100, TypeIdentifyStdin: 104,
		TypeIdentifyTerminfo: 112, TypeCommand: 200, TypeExit: 203, TypeResize: 208,
		TypeShutdown: 210, TypeSuspend: 214, TypeFlags: 218, TypeReadOpen: 300,
		TypeWriteOpen: 303, TypeWriteDone: 308,
	} {
		if uint32(typ) != want {
			t.Errorf("%v: expected %d, got: %d", typ, want, uint32(typ))
		}
	}
	if s := Type(999).String(); s != "type 999" {
		t.Errorf("expected type 999, got: %q", s)
	}
}

func TestCommand(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"ls"}, {"new-session", "-s", "", "é x"}, {""}} {
		b, err := Command(args)
		if err != nil {
			t.Fatalf("%q: expected no error, got: %v", args, err)
		}
		got, err := ParseCommand(b)
		if err != nil || !reflect.DeepEqual(got, args) {
			t.Errorf("expected %q, got: %q, %v", args, got, err)
		}
	}
	for name, args := range map[string][]string{
		"a zero byte": {"a\x00b"}, "too many": make([]string, maxArgs+1),
	} {
		if _, err := Command(args); !errors.Is(err, ErrData) {
			t.Errorf("%s: expected %v, got: %v", name, ErrData, err)
		}
	}
	if _, err := Command([]string{strings.Repeat("x", imsg.MaxData)}); !errors.Is(err, imsg.ErrSize) {
		t.Errorf("expected %v, got: %v", imsg.ErrSize, err)
	}
	for name, b := range map[string][]byte{
		"nothing": nil, "negative": Int(-1), "too many": append(Int(1001), 0),
		"no argument": Int(1), "one of two": append(Int(2), "a\x00"...),
	} {
		if got, err := ParseCommand(b); !errors.Is(err, ErrData) {
			t.Errorf("%s: expected %v, got: %q, %v", name, ErrData, got, err)
		}
	}
	// tmux writes over the last byte, so an argument with no end loses it.
	if got, err := ParseCommand(append(Int(1), "ab"...)); err != nil || got[0] != "a" {
		t.Errorf("expected a, got: %q, %v", got, err)
	}
}

func TestDataRoundTrips(t *testing.T) {
	t.Parallel()
	for _, e := range []Exit{{}, {Status: 3}, {Status: -1, Message: "server exited"}} {
		if got, err := ParseExit(e.Append(nil)); err != nil || got != e {
			t.Errorf("expected %v, got: %v, %v", e, got, err)
		}
	}
	if got, err := ParseExit(nil); err != nil || got != (Exit{}) {
		t.Errorf("expected status 0, got: %v, %v", got, err)
	}
	o := Open{Stream: 4, FD: -1, Path: "/a b"}
	if got, err := ParseReadOpen(o.AppendRead(nil)); err != nil || got != o {
		t.Errorf("expected %v, got: %v, %v", o, got, err)
	}
	o.Flags = 1025
	if got, err := ParseWriteOpen(o.AppendWrite(nil)); err != nil || got != o {
		t.Errorf("expected %v, got: %v, %v", o, got, err)
	}
	if s, b, err := ParseStream(Stream(7, []byte("x\x00"))); err != nil || s != 7 || string(b) != "x\x00" {
		t.Errorf("expected stream 7, got: %d %q, %v", s, b, err)
	}
	if s, e, err := ParseStreamError(StreamError(7, 2)); err != nil || s != 7 || e != 2 {
		t.Errorf("expected stream 7 and error 2, got: %d %d, %v", s, e, err)
	}
	if f, err := ParseFlags(Flags(1 << 40)); err != nil || f != 1<<40 {
		t.Errorf("expected %d, got: %d, %v", uint64(1<<40), f, err)
	}
	if s, err := ParseString(String("é")); err != nil || s != "é" {
		t.Errorf("expected é, got: %q, %v", s, err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(append(Int(2), "a\x00b\x00"...))
	f.Fuzz(func(_ *testing.T, b []byte) {
		// None of these can panic, whatever a peer sends.
		_, _ = ParseCommand(b)
		_, _ = ParseExit(b)
		_, _ = ParseReadOpen(b)
		_, _ = ParseWriteOpen(b)
		_, _, _ = ParseStream(b)
		_, _, _ = ParseStreamError(b)
		_, _ = ParseString(b)
		_, _ = ParseInt(b)
		_, _ = ParseFlags(b)
	})
}

// listen returns a listener on a socket with a short path.
func listen(t *testing.T) (*net.UnixListener, *net.UnixAddr) {
	t.Helper()
	dir, err := os.MkdirTemp("", "proto") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	addr := &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"}
	l, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.SetDeadline(time.Now().Add(10 * time.Second))
	t.Cleanup(func() { _ = l.Close() })
	return l, addr
}

// dial connects to addr and accepts the connection from l.
func dial(t *testing.T, l *net.UnixListener, addr *net.UnixAddr) (client, server *imsg.Conn) {
	t.Helper()
	c, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	s, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_ = s.SetDeadline(time.Now().Add(10 * time.Second))
	client, server = imsg.NewConn(c), imsg.NewConn(s)
	t.Cleanup(func() { _, _ = client.Close(), server.Close() })
	return client, server
}

func TestAnotherVersionIsRefused(t *testing.T) {
	t.Parallel()
	l, addr := listen(t)
	for name, c := range map[string]struct {
		frames []imsg.Message
		want   []Type
		err    error
	}{
		"version 7":              {[]imsg.Message{{Type: 200, ID: 7}}, nil, ErrVersion},
		"version 7 that says so": {[]imsg.Message{{Type: 12, ID: 7}}, []Type{TypeVersion}, nil},
		"version 9 with HELLO":   {[]imsg.Message{{Type: 13, ID: 9}, {Type: 200, ID: 9}}, []Type{TypeHello}, ErrVersion},
		"version 7 with HELLO":   {[]imsg.Message{{Type: 13, ID: 7}}, nil, ErrVersion},
		"version 8":              {[]imsg.Message{{Type: 13, ID: 8}, {Type: 207, ID: 8}}, []Type{TypeHello, TypeReady}, nil},
	} {
		a, b := dial(t, l, addr)
		for _, f := range c.frames {
			if err := a.Write(f); err != nil {
				t.Fatal(err)
			}
		}
		p := NewPeer(b)
		for _, want := range c.want {
			if m, err := p.Receive(); err != nil || m.Type != want {
				t.Errorf("%s: expected %v, got: %v, %v", name, want, m.Type, err)
			}
		}
		if c.err == nil {
			continue
		}
		if _, err := p.Receive(); !errors.Is(err, c.err) {
			t.Errorf("%s: expected %v, got: %v", name, c.err, err)
		}
		if m, err := a.Read(); err != nil || Type(m.Type) != TypeVersion || m.ID != Version {
			t.Errorf("%s: expected the answer VERSION, got: %v, %v", name, Type(m.Type), err)
		}
	}
}
