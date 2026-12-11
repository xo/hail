package console

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

// screen collects what a Console shows.
type screen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// readResult is what one read returned.
type readResult struct {
	s   string
	err error
}

// readAsync reads once from r on a goroutine of its own.
func readAsync(r io.Reader) <-chan readResult {
	ch := make(chan readResult, 1)
	go func() {
		b := make([]byte, 64)
		n, err := r.Read(b)
		ch <- readResult{string(b[:n]), err}
	}()
	return ch
}

// wait returns the result of a read, or fails the test after a while.
func wait(t *testing.T, ch <-chan readResult) readResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("the read did not return")
		return readResult{}
	}
}

func TestLine(t *testing.T) {
	var scr screen
	c := New(&scr, 80, 24)
	ch := readAsync(c.Stdin())
	c.Input([]byte("ecx\x7fho é\x7fe\r"))
	if r := wait(t, ch); r.s != "echo e\n" || r.err != nil {
		t.Errorf("Stdin = %q, %v, want %q", r.s, r.err, "echo e\n")
	}
	if got, want := scr.String(), "ecx\b \bho é\b \be\r\n"; got != want {
		t.Errorf("echo = %q, want %q", got, want)
	}
}

func TestKill(t *testing.T) {
	var scr screen
	c := New(&scr, 80, 24)
	c.Input([]byte("abc\x15x\n"))
	if r := wait(t, readAsync(c.Stdin())); r.s != "x\n" {
		t.Errorf("Stdin = %q, want %q", r.s, "x\n")
	}
}

func TestOneLinePerRead(t *testing.T) {
	c := New(io.Discard, 80, 24)
	c.Input([]byte("a\nb\n"))
	for _, want := range []string{"a\n", "b\n"} {
		if r := wait(t, readAsync(c.Stdin())); r.s != want {
			t.Errorf("Stdin = %q, want %q", r.s, want)
		}
	}
}

func TestEOF(t *testing.T) {
	c := New(io.Discard, 80, 24)
	c.Input([]byte{ctrlD})
	if r := wait(t, readAsync(c.Stdin())); r.s != "" || !errors.Is(r.err, io.EOF) {
		t.Errorf("Stdin = %q, %v, want io.EOF", r.s, r.err)
	}
	// The input goes on after Ctrl-D.
	c.Input([]byte("x\n"))
	if r := wait(t, readAsync(c.Stdin())); r.s != "x\n" || r.err != nil {
		t.Errorf("Stdin = %q, %v, want %q", r.s, r.err, "x\n")
	}
	c.Close()
	if r := wait(t, readAsync(c.Stdin())); !errors.Is(r.err, io.EOF) {
		t.Errorf("Stdin after Close = %v, want io.EOF", r.err)
	}
	if r := wait(t, readAsync(c)); !errors.Is(r.err, io.EOF) {
		t.Errorf("Read after Close = %v, want io.EOF", r.err)
	}
}

func TestInterrupt(t *testing.T) {
	var scr screen
	c := New(&scr, 80, 24)
	n := 0
	c.SetInterrupt(func() { n++ })
	c.Input([]byte("lost\x03"))
	if n != 1 {
		t.Errorf("interrupts = %d, want 1", n)
	}
	if got := scr.String(); got != "lost^C" {
		t.Errorf("echo = %q, want %q", got, "lost^C")
	}
	// Ctrl-C dropped the line.
	c.Input([]byte("kept\n"))
	if r := wait(t, readAsync(c.Stdin())); r.s != "kept\n" {
		t.Errorf("Stdin = %q, want %q", r.s, "kept\n")
	}
	// In raw mode, Ctrl-C is a key of the line editor.
	_ = c.SetRaw(true)
	c.Input([]byte{ctrlC})
	if n != 1 {
		t.Errorf("interrupts in raw mode = %d, want 1", n)
	}
	if r := wait(t, readAsync(c)); r.s != "\x03" {
		t.Errorf("Read = %q, want Ctrl-C", r.s)
	}
}

func TestInterruptRead(t *testing.T) {
	c := New(io.Discard, 80, 24)
	ch := readAsync(c.Stdin())
	time.Sleep(20 * time.Millisecond)
	c.Input([]byte{ctrlC})
	if r := wait(t, ch); r.s != "" || !errors.Is(r.err, io.EOF) {
		t.Errorf("Stdin = %q, %v, want io.EOF", r.s, r.err)
	}
}

func TestRaw(t *testing.T) {
	var scr screen
	c := New(&scr, 80, 24)
	// Read waits for raw mode.
	ch := readAsync(c)
	c.Input([]byte("ls\n"))
	select {
	case r := <-ch:
		t.Fatalf("Read = %q before raw mode", r.s)
	case <-time.After(50 * time.Millisecond):
	}
	// The line typed ahead goes to the line editor, with a key that
	// follows it.
	_ = c.SetRaw(true)
	c.Input([]byte("\x1b[A"))
	var got string
	for got != "ls\n\x1b[A" {
		r := wait(t, ch)
		if r.err != nil {
			t.Fatalf("Read: %v", r.err)
		}
		got += r.s
		ch = readAsync(c)
	}
	// No echo in raw mode, past the echo of the line typed ahead.
	if s := scr.String(); s != "ls\r\n" {
		t.Errorf("screen = %q, want %q", s, "ls\r\n")
	}
	// A key that the line editor did not read goes back to the line.
	c.Input([]byte("ab"))
	_ = c.SetRaw(false)
	c.Close()
	_ = wait(t, ch)
}

func TestWrite(t *testing.T) {
	var scr screen
	c := New(&scr, 80, 24)
	n, err := c.Write([]byte("a\nb\n"))
	if n != 4 || err != nil {
		t.Errorf("Write = %d, %v, want 4, nil", n, err)
	}
	if got, want := scr.String(), "a\r\nb\r\n"; got != want {
		t.Errorf("screen = %q, want %q", got, want)
	}
}

func TestResize(t *testing.T) {
	c := New(io.Discard, 80, 24)
	c.Resize(80, 24)
	select {
	case <-c.Resized():
		t.Error("Resized sent for the same size")
	default:
	}
	c.Resize(100, 30)
	select {
	case <-c.Resized():
	default:
		t.Error("Resized did not send")
	}
	if cols, rows := c.Size(); cols != 100 || rows != 30 {
		t.Errorf("Size = %d, %d, want 100, 30", cols, rows)
	}
}

// TestClaim checks that a program that claims the input reads the keys
// with the Read of its claim, while a Read of the line editor waits, and that the
// line editor reads again after the release.
func TestClaim(t *testing.T) {
	c := New(new(screen), 80, 24)
	defer c.Close()
	if err := c.SetRaw(true); err != nil {
		t.Fatal(err)
	}
	editor := make(chan string, 1)
	go func() {
		b := make([]byte, 16)
		n, _ := c.Read(b)
		editor <- string(b[:n])
	}()
	cl := c.Claim()
	c.Input([]byte("ab"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b := make([]byte, 16)
	n, err := cl.Read(ctx, b)
	if err != nil || string(b[:n]) != "ab" {
		t.Fatalf("Read = %q, %v, want \"ab\"", b[:n], err)
	}
	select {
	case got := <-editor:
		t.Fatalf("the line editor read %q while the input was claimed", got)
	case <-time.After(50 * time.Millisecond):
	}
	// A read that waits ends with its context.
	short, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if _, err := cl.Read(short, b); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Read after the deadline = %v", err)
	}
	cl.Release()
	c.Input([]byte("c"))
	select {
	case got := <-editor:
		if got != "c" {
			t.Errorf("the line editor read %q, want \"c\"", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the line editor did not read after the release")
	}
}

// TestClaimLines checks that the Read of a claim takes no line of the mode
// of lines, which goes to Stdin, and reads the keys after raw mode starts.
func TestClaimLines(t *testing.T) {
	c := New(new(screen), 80, 24)
	defer c.Close()
	cl := c.Claim()
	c.Input([]byte("one\r"))
	short, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	b := make([]byte, 16)
	if n, err := cl.Read(short, b); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read in the mode of lines = %q, %v", b[:n], err)
	}
	if n, err := c.Stdin().Read(b); err != nil || string(b[:n]) != "one\n" {
		t.Fatalf("Stdin = %q, %v, want \"one\\n\"", b[:n], err)
	}
	if err := c.SetRaw(true); err != nil {
		t.Fatal(err)
	}
	c.Input([]byte("k"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if n, err := cl.Read(ctx, b); err != nil || string(b[:n]) != "k" {
		t.Errorf("Read in raw mode = %q, %v, want \"k\"", b[:n], err)
	}
}

// TestNestedClaims checks that the newest claim takes every key while an
// older claim keeps a read waiting, as a guest does while hail nano runs,
// and that the older claim reads again after the newer one ends.
func TestNestedClaims(t *testing.T) {
	c := New(new(screen), 80, 24)
	defer c.Close()
	if err := c.SetRaw(true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	outer := c.Claim()
	older := make(chan string, 1)
	go func() {
		b := make([]byte, 16)
		n, _ := outer.Read(ctx, b)
		older <- string(b[:n])
	}()
	inner := c.Claim()
	b := make([]byte, 16)
	for _, key := range []string{"a", "b", "c", "\x18"} {
		c.Input([]byte(key))
		n, err := inner.Read(ctx, b)
		if err != nil || string(b[:n]) != key {
			t.Fatalf("the newer claim read %q, %v, want %q", b[:n], err, key)
		}
	}
	select {
	case got := <-older:
		t.Fatalf("the older claim read %q while a newer one held the input", got)
	case <-time.After(50 * time.Millisecond):
	}
	inner.Release()
	if n, err := inner.Read(ctx, b); !errors.Is(err, io.EOF) {
		t.Errorf("Read after Release = %q, %v, want EOF", b[:n], err)
	}
	c.Input([]byte("d"))
	select {
	case got := <-older:
		if got != "d" {
			t.Errorf("the older claim read %q, want \"d\"", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the older claim did not read after the newer one ended")
	}
	outer.Release()
}
