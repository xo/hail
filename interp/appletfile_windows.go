//go:build windows

package interp

import (
	"io/fs"

	"github.com/xo/hail/vfs"
)

// runsAsIs reports true. Windows has no mount that runs no program, no
// set-ID bits and no file capabilities, so the identity of the file
// decides alone.
func (b *hailBinary) runsAsIs(fs.FS, string) bool {
	return true
}

// confined reports false. hail knows no security module of Windows.
func confined(vfs.Namespace) bool {
	return false
}
