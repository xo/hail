package cerr

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func TestTextAndNumber(t *testing.T) {
	t.Parallel()
	_, missing := os.Open(filepath.Join(t.TempDir(), "missing"))
	if got := Number(errors.New("other")); got != syscall.EIO {
		t.Errorf("expected EIO, got: %d", got)
	}
	if got := Number(nil); got != 0 {
		t.Errorf("expected 0, got: %d", got)
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows has other texts")
	}
	for err, want := range map[error]string{
		missing: "No such file or directory", os.ErrPermission: "Permission denied",
		syscall.ECONNREFUSED: "Connection refused", syscall.EPIPE: "Broken pipe",
	} {
		if got := Text(err); got != want {
			t.Errorf("%v: expected %q, got: %q", err, want, got)
		}
	}
}
