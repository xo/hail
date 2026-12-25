//go:build unix

package imsg

import (
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// pipeWith returns the read end of a pipe that holds text.
func pipeWith(t *testing.T, text string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(text); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestEachFrameGetsItsFile(t *testing.T) {
	t.Parallel()
	a, b := pair(t)
	w, r := NewConn(a), NewConn(b)
	want := []string{"", "one", "", "", "two", "three", ""}
	for i, text := range want {
		m := Message{Type: uint32(i), Data: []byte("data")}
		if text != "" {
			m.File = pipeWith(t, text)
		}
		if err := w.Write(m); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}
	for i, text := range want {
		m, err := r.Read()
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
		if (m.File != nil) != (text != "") {
			t.Fatalf("frame %d: expected a file %v, got: %v", i, text != "", m.File)
		}
		if m.File == nil {
			continue
		}
		flags, err := unix.FcntlInt(m.File.Fd(), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("frame %d: a child gets the file, flags %#x, %v", i, flags, err)
		}
		got, err := io.ReadAll(m.File)
		_ = m.File.Close()
		if err != nil || string(got) != text {
			t.Errorf("frame %d: expected %q, got: %q, %v", i, text, got, err)
		}
	}
}

func TestAFileThatNobodyWantsIsClosed(t *testing.T) {
	t.Parallel()
	a, b := pair(t)
	// The frame has no mark, and three files come with it.
	r1, w1, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r1.Close() }()
	fd := int(w1.Fd())
	if _, _, err := a.WriteMsgUnix(header(1, HeaderSize), unix.UnixRights(fd, fd, fd), nil); err != nil {
		t.Fatal(err)
	}
	_ = w1.Close()
	if _, err := a.Write(header(2, HeaderSize)); err != nil {
		t.Fatal(err)
	}
	r := NewConn(b)
	for range 2 {
		if m, err := r.Read(); err != nil || m.File != nil {
			t.Fatalf("expected no file and no error, got: %v, %v", m.File, err)
		}
	}
	_ = a.Close()
	if _, err := r.Read(); err == nil {
		t.Fatal("expected the end of the connection")
	}
	// The pipe ends when no copy of its write end is open.
	if got, err := io.ReadAll(r1); err != nil || len(got) != 0 {
		t.Errorf("expected the end of the pipe, got: %q, %v", got, err)
	}
}
