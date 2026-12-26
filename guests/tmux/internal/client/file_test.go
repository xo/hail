package client

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStreamsKeepTheirOrder writes to the standard output and to the standard
// error in turn. When both are the same file, the lines must keep their order.
func TestStreamsKeepTheirOrder(t *testing.T) {
	name := filepath.Join(t.TempDir(), "out")
	open := func() *os.File {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	c := &client{Config: Config{Stdout: open(), Stderr: open()}, events: make(chan any, 16)}
	files := []*file{{f: c.Stdout, out: c.writerFor(1)}, {f: c.Stderr, out: c.writerFor(2)}}
	const lines = 500
	var want strings.Builder
	go func() {
		for i := range lines {
			f := files[i%2]
			f.out.add(chunk{f, f.f, fmt.Appendf(nil, "%d\n", i)})
		}
	}()
	for i := range lines {
		fmt.Fprintf(&want, "%d\n", i)
		if ev := (<-c.events).(fileWritten); ev.err != nil {
			t.Fatal(ev.err)
		}
	}
	for _, f := range files {
		f.out.stop()
	}
	got, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want.String() {
		t.Errorf("the lines of the two streams changed their order:\n%.200s", got)
	}
}

func TestSameFile(t *testing.T) {
	dir := t.TempDir()
	create := func(name string) *os.File {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	a, again, b := create("a"), create("a"), create("b")
	if !sameFile(a, again) {
		t.Error("two handles of one file are not the same file")
	}
	if sameFile(a, b) || sameFile(a, nil) {
		t.Error("two files are the same file")
	}
}
