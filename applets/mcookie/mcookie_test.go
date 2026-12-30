package mcookie

import (
	"io"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of mcookie and compares the answers with mcookie of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mcookie)
}

// zeros is an input without an end. It notes the bytes that a reader took.
type zeros struct{ n int64 }

func (z *zeros) Read(p []byte) (int, error) {
	clear(p)
	z.n += int64(len(p))
	return len(p), nil
}

// call runs mcookie with the files of mem.
func call(t *testing.T, mem *vfs.Mem, stdin io.Reader, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errs strings.Builder
	res := Mcookie.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"mcookie"}, args...), Applet: "mcookie", FS: mem, Dir: "/",
		Stdin: stdin, Stdout: &out, Stderr: &errs, Env: append(applet.Environ{"LC_ALL=C"}, applettest.NumericEnv(mem)...), Host: applet.SystemHost(),
	})
	return out.String(), errs.String(), res.Status
}

// TestCookie checks the form of a cookie, and that no two are the same.
func TestCookie(t *testing.T) {
	form := regexp.MustCompile(`^[0-9a-f]{32}\n$`)
	seen := map[string]bool{}
	for range 50 {
		stdout, stderr, status := call(t, vfs.NewMem(), strings.NewReader(""))
		if !form.MatchString(stdout) || stderr != "" || status != 0 || seen[stdout] {
			t.Fatalf("mcookie = %d, %q, %q, seen %v", status, stdout, stderr, seen[stdout])
		}
		seen[stdout] = true
	}
}

// TestFiles reads the files of -f up to the size of -m, also of an input
// without an end.
func TestFiles(t *testing.T) {
	system := "Got 128 bytes from the system\n"
	if runtime.GOOS == "linux" {
		system = "Got 128 bytes from getrandom() function\n"
	}
	mem := vfs.NewMem()
	f, err := vfs.OpenFile(mem, "f", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, tt := range []struct {
		args []string
		want string
		read int64
	}{
		{args: []string{"-v"}, want: system},
		{args: []string{"-v", "-f", "/f"}, want: "Got 10 bytes from /f\n" + system},
		{args: []string{"-v", "-f", "/f", "-m", "3"}, want: "Got 3 bytes from /f\n" + system},
		{args: []string{"-v", "-f", "-"}, want: "Got 4096 bytes from -\n" + system, read: 4096},
		{args: []string{"-v", "-f", "-", "-m", "1M"}, want: "Got 1048576 bytes from -\n" + system, read: 1 << 20},
		{args: []string{"-v", "-f", "/no", "-f", "/f"}, want: "mcookie: cannot open /no: No such file or directory\nGot 10 bytes from /f\n" + system},
		{args: []string{"-f", "/no"}, want: "mcookie: cannot open /no: No such file or directory\n"},
	} {
		in := &zeros{}
		stdout, stderr, status := call(t, mem, in, tt.args...)
		if len(stdout) != 33 || stderr != tt.want || status != 0 || in.n < tt.read || in.n > tt.read+64<<10 {
			t.Errorf("mcookie %q = %d, %q, %q after %d bytes, want %q", tt.args, status, stdout, stderr, in.n, tt.want)
		}
	}
}

// TestNumeric reads the size of -m in a locale with a comma as the decimal sign.
// util-linux takes no point there.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	applettest.CommaLocale(t, mem)
	if stdout, stderr, status := call(t, mem, &zeros{}, "-v", "-f", "-", "-m", "1,5K"); len(stdout) != 33 || !strings.HasPrefix(stderr, "Got 1536 bytes from -\n") || status != 0 {
		t.Errorf("a comma = %d, %q, %q", status, stdout, stderr)
	}
	if _, stderr, status := call(t, mem, &zeros{}, "-m", "1.5K"); stderr != "mcookie: failed to parse length: '1.5K': Invalid argument\n" || status != 1 {
		t.Errorf("a point = %d, %q", status, stderr)
	}
}
