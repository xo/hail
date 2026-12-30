package errno

import (
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// TestLinuxTable compares the table with the names of golang.org/x/sys and
// the texts of package syscall.
func TestLinuxTable(t *testing.T) {
	seen := make(map[int]bool)
	for _, e := range linuxTable {
		num := syscall.Errno(e.num)
		if !seen[e.num] {
			name := unix.ErrnoName(num)
			switch name {
			case "ENOTSUP":
				name = "EOPNOTSUPP"
			case "EFSCORRUPTED":
				name = "EUCLEAN"
			}
			if name != e.name {
				t.Errorf("the number %d has the name %s, and x/sys has %s", e.num, e.name, name)
			}
		}
		seen[e.num] = true
		// Go has no text for the last error.
		if text := num.Error(); !strings.HasPrefix(text, "errno ") && !strings.EqualFold(text, e.text) {
			t.Errorf("%s has the text %q, and Go has %q", e.name, e.text, text)
		}
	}
	// x/sys also has EFTYPE with the number 134, which glibc 2.44 does not
	// have.
	for n := 1; n < 134; n++ {
		if name := unix.ErrnoName(syscall.Errno(n)); name != "" && !seen[n] {
			t.Errorf("%s with the number %d is not in the table", name, n)
		}
	}
}
