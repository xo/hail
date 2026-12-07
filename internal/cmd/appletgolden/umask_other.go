//go:build !unix

package main

// setUmask does nothing on a system without a umask, such as Windows. The
// golden files come from Linux (D51), so the recorder only needs to build
// there.
func setUmask(mask int) int {
	return mask
}
