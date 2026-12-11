//go:build !unix || wasip2

package app

import "github.com/xo/hail/interp"

// inheritedFiles returns no descriptor. Only Unix gives a child the
// descriptors above 2 of its parent.
func inheritedFiles() map[int]*interp.InheritedFile {
	return nil
}
