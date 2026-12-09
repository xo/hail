//go:build unix && (!tinygo || linux)

package proc

import (
	"slices"
	"strings"
	"testing"
)

// TestRequest encodes and decodes the request of a starter, and refuses a
// request that ends early.
func TestRequest(t *testing.T) {
	req := []string{"files=3", "--", "/bin/sh", "sh", "", "a b\nc", "fd=9"}
	got, err := decodeRequest(encodeRequest(req))
	if err != nil || !slices.Equal(got, req) {
		t.Errorf("decodeRequest = %q, %v, want %q", got, err, req)
	}
	for _, b := range []string{"", "files=3"} {
		if _, err := decodeRequest([]byte(b)); err == nil {
			t.Errorf("decodeRequest(%q) gave no error", b)
		}
	}
}

// TestStarterRequest runs a child through a starter with arguments that
// look like the elements of a request, and long arguments, and makes sure
// that the child gets them as they are. The starter runs as hail, with no
// argument but starterArg.
func TestStarterRequest(t *testing.T) {
	r, w := pipe(t)
	attr := starterAttr(t, w)
	attr.SetUmask, attr.Umask = true, 0o022
	// One argument holds at most 128 KiB, and the request takes more than
	// the buffer of a pipe.
	long := strings.Repeat("x", 100<<10)
	script := `[ "$1$2$3" = "$L$L$L" ] && printf '%s|%d|%s|%s\n' "$0" "${#1}" "$4" "$5"`
	args := []string{"sh", "-c", script, "umask=0777", long, long, long, "--", "a\nb"}
	attr.Env = []string{"L=" + long}
	run(t, sh, args, attr)
	want := "umask=0777|102400|--|a\nb\n"
	if got := read(t, r, w); got != want {
		t.Errorf("the child printed %d bytes, want %d", len(got), len(want))
	}
}
