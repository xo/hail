package applet_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"golang.org/x/sys/windows"
)

// pipeCat is the variable that makes the binary of the test copy its input to
// its output, and say which of its files take overlapped input and output.
const pipeCat = "HAIL_TEST_PIPE_CAT"

func init() {
	if os.Getenv(pipeCat) == "" {
		return
	}
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		var status windows.IO_STATUS_BLOCK
		var mode uint32
		const fileModeInformation = 16
		r, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationFile").Call(f.Fd(),
			uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&mode)), unsafe.Sizeof(mode), fileModeInformation)
		word := "overlapped "
		if r != 0 || mode&(windows.FILE_SYNCHRONOUS_IO_ALERT|windows.FILE_SYNCHRONOUS_IO_NONALERT) != 0 {
			word = "plain "
		}
		_, _ = os.Stderr.WriteString(word)
	}
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		_, _ = os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

// TestPipeOfSSH checks that ssh.exe, and no other program, gets a pipe for
// overlapped input, that each program gets one for overlapped output, and that
// no byte is lost in them.
func TestPipeOfSSH(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, want := range map[string]string{"ssh.exe": "overlapped overlapped ", "cat.exe": "plain overlapped "} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{0, 1, 1000, 1 << 16, 1<<16 + 1, 1 << 20} {
			for range 2 {
				var stdout, stderr bytes.Buffer
				inv := &applet.Invocation{
					Dir: vfs.HostMSYS().Shell(dir), Env: append(applet.Environ(os.Environ()), pipeCat+"=1"), FS: vfs.OS(),
					Stdin: bytes.NewReader(data[:size]), Stdout: &stdout, Stderr: &stderr,
				}
				res, err := new(applet.ProcessRunner).Run(t.Context(), inv, []string{"./" + name})
				if err != nil || res.Status != 0 || stderr.String() != want {
					t.Fatalf("%s with %d bytes: %v, %+v, %q, want %q", name, size, err, res, stderr.String(), want)
				}
				if !bytes.Equal(stdout.Bytes(), data[:size]) {
					t.Fatalf("%s: got %d bytes that differ from the %d of the input", name, stdout.Len(), size)
				}
			}
		}
	}
}
