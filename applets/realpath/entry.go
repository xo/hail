package realpath

import (
	"path"
	"strings"

	"github.com/xo/hail/applet"
)

// SameEntry reports whether the paths a and b name one entry of a directory.
// It follows the links to the directory, and not a link at the end.
func SameEntry(inv *applet.Invocation, a, b string) bool {
	ea, err := entry(inv, a)
	if err != nil {
		return false
	}
	eb, err := entry(inv, b)
	return err == nil && ea == eb
}

// entry returns the canonical path of the directory of p, with the last
// name of p.
func entry(inv *applet.Invocation, p string) (string, error) {
	if t := strings.TrimRight(p, "/"); t != "" {
		p = t
	}
	dir, err := Canonicalize(inv, path.Dir(p), Options{Missing: Any})
	return path.Join(dir, path.Base(p)), err
}
