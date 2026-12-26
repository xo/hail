//go:build unix

package server

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPolledFile(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "pipe")
	if err := unix.Mkfifo(name, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	w, err := os.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &polledFile{file: r}
	if _, err := w.WriteString("text"); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 10)
	if n, err := p.Read(b); err != nil || string(b[:n]) != "text" {
		t.Fatalf("read %q, %v", b[:n], err)
	}
	got := make(chan error, 2)
	read := func(p *polledFile) { _, err := p.Read(make([]byte, 10)); got <- err }
	next := func() error {
		select {
		case err := <-got:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("the read did not end")
			return nil
		}
	}
	go read(p)
	time.Sleep(50 * time.Millisecond)
	// The end of the read does not wait for the next look at the file, because
	// another client can open the same pipe at once.
	start := time.Now()
	_ = p.SetReadDeadline(time.Now())
	if err := next(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a read that was ended returned %v", err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("the read ended after %v", d)
	}
	// The client can take the mode away.
	setMode := func(on bool) {
		if err := unix.SetNonblock(int(r.Fd()), on); err != nil {
			t.Fatal(err)
		}
	}
	setMode(false)
	p = &polledFile{file: r}
	go read(p)
	time.Sleep(300 * time.Millisecond)
	_ = p.SetReadDeadline(time.Now())
	if err := next(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a read in blocking mode returned %v", err)
	}
	setMode(true)
	go read(&polledFile{file: r})
	time.Sleep(50 * time.Millisecond)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := next(); !errors.Is(err, io.EOF) {
		t.Errorf("the end of the pipe returned %v", err)
	}

	// A write to a full pipe goes on when somebody reads.
	fds := make([]int, 2)
	if err := unix.Pipe(fds); err != nil {
		t.Fatal(err)
	}
	if err := unix.SetNonblock(fds[1], true); err != nil {
		t.Fatal(err)
	}
	from, to := os.NewFile(uintptr(fds[0]), "from"), os.NewFile(uintptr(fds[1]), "to")
	defer func() { _ = from.Close(); _ = to.Close() }()
	text := bytes.Repeat([]byte("0123456789"), 30000)
	go func() {
		_, err := (&polledFile{file: to}).Write(text)
		got <- err
	}()
	back := make([]byte, len(text))
	if _, err := io.ReadFull(from, back); err != nil || !bytes.Equal(back, text) {
		t.Errorf("reading what was written: %v", err)
	}
	if err := next(); err != nil {
		t.Errorf("writing: %v", err)
	}
}
