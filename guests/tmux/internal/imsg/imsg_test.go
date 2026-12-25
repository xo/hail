package imsg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pair returns the two ends of a connection.
func pair(t testing.TB) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	dir, err := os.MkdirTemp("", "imsg") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	addr := &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"}
	l, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	a, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*net.UnixConn{a, b} {
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		t.Cleanup(func() { _ = c.Close() })
	}
	return a, b
}

func header(typ, length uint32) []byte {
	var b []byte
	for _, n := range []uint32{typ, length, 8, 9} {
		b = binary.NativeEndian.AppendUint32(b, n)
	}
	return b
}

func TestFramesArriveAsSent(t *testing.T) {
	t.Parallel()
	a, b := pair(t)
	w, r := NewConn(a), NewConn(b)
	sizes := []int{0, 1, 100, MaxData, 0, 5000}
	go func() {
		for i, n := range sizes {
			m := Message{Type: uint32(i), ID: 8, PID: ^uint32(0), Data: bytes.Repeat([]byte{byte(i)}, n)}
			if err := w.Write(m); err != nil {
				t.Errorf("expected no error, got: %v", err)
			}
		}
		_ = w.Close()
	}()
	for i, n := range sizes {
		m, err := r.Read()
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		if m.Type != uint32(i) || m.ID != 8 || m.PID != ^uint32(0) || m.File != nil ||
			!bytes.Equal(m.Data, bytes.Repeat([]byte{byte(i)}, n)) {
			t.Errorf("frame %d differs, got type %d with %d bytes", i, m.Type, len(m.Data))
		}
	}
	if _, err := r.Read(); !errors.Is(err, io.EOF) {
		t.Errorf("expected %v, got: %v", io.EOF, err)
	}
}

func TestAFrameCanArriveInParts(t *testing.T) {
	t.Parallel()
	a, b := pair(t)
	go func() {
		for _, c := range append(append(header(5, HeaderSize+3), "abc"...), header(6, HeaderSize)...) {
			_, _ = a.Write([]byte{c})
			time.Sleep(time.Millisecond)
		}
	}()
	r := NewConn(b)
	for _, want := range []Message{{Type: 5, Data: []byte("abc")}, {Type: 6}} {
		m, err := r.Read()
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		if m.Type != want.Type || !bytes.Equal(m.Data, want.Data) {
			t.Errorf("expected %v, got: %v", want, m)
		}
	}
}

func TestAWrongSizeIsAnError(t *testing.T) {
	t.Parallel()
	for _, n := range []uint32{0, HeaderSize - 1, MaxSize + 1, fileMark, 1<<31 - 1} {
		a, b := pair(t)
		if _, err := a.Write(header(1, n)); err != nil {
			t.Fatal(err)
		}
		if _, err := NewConn(b).Read(); !errors.Is(err, ErrSize) {
			t.Errorf("size %d: expected %v, got: %v", n, ErrSize, err)
		}
	}
	a, _ := pair(t)
	if err := NewConn(a).Write(Message{Data: make([]byte, MaxData+1)}); !errors.Is(err, ErrSize) {
		t.Errorf("expected %v, got: %v", ErrSize, err)
	}
}

func FuzzRead(f *testing.F) {
	f.Add(append(header(1, HeaderSize+2), 'a', 'b'))
	f.Add(header(1, fileMark|HeaderSize))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, b := pair(t)
		go func() {
			_, _ = a.Write(data)
			_ = a.Close()
		}()
		r := NewConn(b)
		total := 0
		for {
			m, err := r.Read()
			if err != nil {
				break
			}
			total += HeaderSize + len(m.Data)
		}
		if total > len(data) {
			t.Errorf("%d bytes arrived, and the frames have %d", len(data), total)
		}
	})
}
