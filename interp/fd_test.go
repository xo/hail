package interp

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// closeCounter counts the calls of Close.
type closeCounter struct {
	closed int
}

func (c *closeCounter) Close() error {
	c.closed++
	return nil
}

func TestFdTableSharesOpenFiles(t *testing.T) {
	c := &closeCounter{}
	tab := newFdTable()
	tab.set(3, newOpenFile(strings.NewReader("abc"), nil, nil, c))
	if err := tab.dup(4, 3); err != nil {
		t.Fatal(err)
	}
	sub := tab.clone()
	tab.close(3)
	if c.closed != 0 {
		t.Fatalf("closed after one of three references went away")
	}
	// Descriptors that share an open file share its offset.
	r4, _ := tab.reader(4)
	buf := make([]byte, 1)
	_, _ = r4.Read(buf)
	r3, err := sub.reader(3)
	if err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(r3)
	if string(rest) != "bc" {
		t.Errorf("the copy read %q, want %q", rest, "bc")
	}
	tab.releaseAll()
	sub.releaseAll()
	if c.closed != 1 {
		t.Errorf("closed %d times, want 1", c.closed)
	}
}

func TestFdTableErrors(t *testing.T) {
	tab := newFdTable()
	if err := tab.dup(1, 7); !errors.Is(err, errBadFd) {
		t.Errorf("dup of a closed descriptor: %v", err)
	}
	if _, err := tab.writer(1).Write([]byte("x")); !errors.Is(err, errBadFd) {
		t.Errorf("write to a closed descriptor: %v", err)
	}
	if _, err := tab.reader(0); !errors.Is(err, errBadFd) {
		t.Errorf("read of a closed descriptor: %v", err)
	}
}

func TestChildFiles(t *testing.T) {
	var out strings.Builder
	tab := newFdTable()
	tab.set(0, stringFile("in"))
	w := newOpenFile(nil, &lockedWriter{w: &out}, nil, nil)
	tab.set(1, w)
	tab.set(2, w.hold())
	files, done, wait, err := tab.childFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 || files[1] != files[2] || files[0] == nil {
		t.Fatalf("files = %v", files)
	}
	// Write as a child does, then close the end of the child.
	_, _ = files[1].Write([]byte("out"))
	data := make([]byte, 2)
	n, _ := io.ReadFull(files[0], data)
	done()
	wait()
	if out.String() != "out" || string(data[:n]) != "in" {
		t.Errorf("out = %q, in = %q", out.String(), data[:n])
	}
}

func TestNoProcessStateChanges(t *testing.T) {
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got := run(t, t.TempDir(), "mkdir d; cd d; umask_and_env=1; export X=1", "")
	if got.status != 0 {
		t.Fatalf("status %d: %s", got.status, got.stderr)
	}
	after, _ := os.Getwd()
	if before != after {
		t.Errorf("the directory of the process changed from %s to %s", before, after)
	}
	if _, ok := os.LookupEnv("X"); ok {
		t.Errorf("the environment of the process changed")
	}
}
