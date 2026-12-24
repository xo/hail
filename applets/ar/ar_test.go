package ar

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of ar and compares the answers with ar of GNU
// binutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ar)
}

// FuzzRead reads damaged archives. The reader must end without a panic, and
// each member that it does not mark as cut must lie inside the archive.
func FuzzRead(f *testing.F) {
	h := header("a/", 0, 0, 0, 0o644, 2)
	f.Add([]byte(magic))
	f.Add([]byte(magic + h + "1\n"))
	f.Add([]byte(magic + header("//", 0, 0, 0, 0, 4) + "abc/" + header("/0", 0, 0, 0, 0o644, 2) + "1\n"))
	f.Add([]byte(magic + header("#1/2", 0, 0, 0, 0o644, 4) + "ab1\n" + h))
	f.Fuzz(func(t *testing.T, data []byte) {
		members, err := readArchive(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		for _, m := range members {
			if m.off < 0 || m.size < 0 || !m.cut && m.off+m.size > int64(len(data)) {
				t.Fatalf("the member %q is at %d with the size %d, outside %d bytes", m.name, m.off, m.size, len(data))
			}
		}
	})
}

// TestObjects makes an archive of an object file with the applet and with
// ar, and compares the bytes, which hold the symbol table for a linker.
func TestObjects(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	if _, err := exec.LookPath("ar"); err != nil || runtime.GOOS != "linux" {
		t.Skip("no ar of GNU binutils")
	}
	dir := t.TempDir()
	src := "int data = 1; int bss; static int local; __attribute__((weak)) int weak(void) { return local; } int fn(void); int call(void) { return fn(); }\n"
	if err := os.WriteFile(filepath.Join(dir, "o.c"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{
		{cc, "-c", "o.c", "-o", "a_long_name_of_an_object.o"},
		{cc, "-c", "o.c", "-o", "o.o"},
		{"ar", "rc", "ref.a", "o.c", "o.o", "a_long_name_of_an_object.o"},
	} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
	var stderr strings.Builder
	inv := &applet.Invocation{
		Args:  []string{"ar", "rc", "got.a", "o.c", "o.o", "a_long_name_of_an_object.o"},
		Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir,
	}
	if res := Ar.Run(context.Background(), inv); res.Status != 0 {
		t.Fatalf("status %d: %s", res.Status, stderr.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, "got.a"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(dir, "ref.a"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the applet wrote %d bytes that differ from the %d bytes of ar", len(got), len(want))
	}
}
