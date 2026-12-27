//go:build unix && !tinygo

package proc

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/internal/ownexe"
	"github.com/xo/hail/internal/sigdie"
)

// ownFile returns the identity of the binary of hail, or nil when it is not
// known.
var ownFile = sync.OnceValue(func() *unix.Stat_t {
	path, err := ownexe.Path()
	if err != nil {
		return nil
	}
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return nil
	}
	return &st
})

// tellIgnored returns attr with a variable that tells the program at path
// which signals it starts with ignored, when it is a copy of hail (D128).
// The runtime of Go hides them from the program. For any other program, and
// when no signal is ignored, it returns attr as it is.
func tellIgnored(path string, attr *Attr) *Attr {
	ignored := slices.Clone(attr.Ignore)
	for n := syscall.Signal(1); n < 65; n++ {
		if sigdie.Ignored(n) && !slices.Contains(attr.Default, n) && !slices.Contains(ignored, n) {
			ignored = append(ignored, n)
		}
	}
	env := sigdie.IgnoredEnv(ignored)
	if env == "" || !isOwnFile(path, attr) {
		return attr
	}
	a := *attr
	a.Env = append(slices.Clip(attr.Env), env)
	return &a
}

// isOwnFile reports whether path is the binary of hail, or a link to it.
func isOwnFile(path string, attr *Attr) bool {
	own := ownFile()
	if own == nil {
		return false
	}
	if attr.Settings.Search && !strings.Contains(path, "/") {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(attr.Dir, path)
	}
	var st unix.Stat_t
	return unix.Stat(path, &st) == nil && st.Dev == own.Dev && st.Ino == own.Ino
}
