package systemd

import (
	"errors"
	"testing"
)

func TestSocketFD(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		pid, fds string
		fd       int
		err      error
	}{
		{"", "", 0, nil}, {"7", "1", 3, nil}, {"8", "1", 0, nil}, {"7", "0", 0, nil}, {"7", "2", 0, ErrTooMany}, {"x", "1", 0, nil},
	} {
		fd, err := SocketFD(7, func(name string) string {
			return map[string]string{"LISTEN_PID": test.pid, "LISTEN_FDS": test.fds}[name]
		})
		if fd != test.fd || !errors.Is(err, test.err) {
			t.Errorf("%q %q: expected %d and %v, got: %d and %v", test.pid, test.fds, test.fd, test.err, fd, err)
		}
	}
}
