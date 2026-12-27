package proc

import (
	"io"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestPropagation tests that the mounts of a new mount namespace get the
// propagation that the caller asked for, however the child gets the
// namespace. With another one, a mount of the child can show on the host.
func TestPropagation(t *testing.T) {
	host, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(host), " shared:") {
		t.Skip("this host shares no mount")
	}
	for _, test := range []struct {
		name                        string
		clone, unshare, propagation uintptr
		private                     bool
	}{
		{"clone, private", cloneNewNS, 0, msRec | msPrivate, true},
		{"clone, unchanged", cloneNewNS, 0, 0, false},
		{"clone, slave", cloneNewNS, 0, unix.MS_REC | unix.MS_SLAVE, false},
		{"unshare", 0, cloneNewNS, 0, true},
		{"unshare, private", 0, cloneNewNS, msRec | msPrivate, true},
		{"unshare, slave", 0, cloneNewNS, unix.MS_REC | unix.MS_SLAVE, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			p, err := Start("/bin/cat", []string{"cat", "/proc/self/mountinfo"}, &Attr{
				Dir: "/", Files: []*os.File{nil, w, w}, Starter: self,
				Namespaces: &Namespaces{
					Clone: cloneNewUser | test.clone, Unshare: test.unshare, Propagation: test.propagation,
					UIDMap: []IDMap{{0, os.Geteuid(), 1}}, GIDMap: []IDMap{{0, os.Getegid(), 1}},
				},
			})
			_ = w.Close()
			if err != nil {
				t.Skipf("this host allows no user namespace: %v", err)
			}
			out, err := io.ReadAll(io.LimitReader(r, 1<<20))
			if err != nil {
				t.Error(err)
			}
			if st, err := p.Wait(); err != nil || st.Code != 0 {
				t.Fatalf("%v, %v\n%s", st, err, out)
			}
			if private := !strings.Contains(string(out), " shared:") && !strings.Contains(string(out), " master:"); private != test.private {
				t.Errorf("private: %v, want %v\n%s", private, test.private, out)
			}
		})
	}
}
