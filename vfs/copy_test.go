package vfs

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestCopyFileRange copies between files of the os backend. A copy from
// one regular file to another goes through the kernel on Linux. A pipe,
// a file opened to append and a file of memory are not handled, and leave
// both files as they were.
func TestCopyFileRange(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the os backend of this platform has no files to copy")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fsys, root, err := OS().Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := func(n string) string { return root + "/" + n }
	data := bytes.Repeat([]byte("0123456789abcdef"), 70000)
	if err := os.WriteFile(filepath.Join(dir, "src"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	open := func(n string, flag int) File {
		t.Helper()
		f, err := OpenFile(fsys, name(n), flag, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}

	src := open("src", O_RDONLY)
	if _, err := src.(io.Seeker).Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	dst := open("dst", O_WRONLY|O_CREATE)
	n, handled, err := CopyFileRange(context.Background(), dst, src)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		if !handled || n != int64(len(data)-5) {
			t.Errorf("copy of a regular file: handled %v, %d bytes, want true and %d", handled, n, len(data)-5)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "dst")); !bytes.Equal(got, data[5:]) {
			t.Errorf("the copy holds %d bytes that differ from the source", len(got))
		}
	} else if handled || n != 0 {
		t.Errorf("handled %v, %d bytes, want false and 0 here", handled, n)
	}

	// A file opened to append is not handled.
	src = open("src", O_RDONLY)
	app := open("app", O_WRONLY|O_CREATE|O_APPEND)
	if n, handled, err := CopyFileRange(context.Background(), app, src); handled || n != 0 || err != nil {
		t.Errorf("copy to a file opened to append: handled %v, %d bytes, error %v", handled, n, err)
	}

	// Neither is a pipe, nor a file of memory.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if n, handled, err := CopyFileRange(context.Background(), w, src); handled || n != 0 || err != nil {
		t.Errorf("copy to a pipe: handled %v, %d bytes, error %v", handled, n, err)
	}
	var buf bytes.Buffer
	if n, handled, err := CopyFileRange(context.Background(), &buf, src); handled || n != 0 || err != nil {
		t.Errorf("copy to a buffer: handled %v, %d bytes, error %v", handled, n, err)
	}
	// The source is still at its start.
	got, err := io.ReadAll(src)
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("the source moved: %d bytes left, error %v", len(got), err)
	}
}
