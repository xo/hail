//go:build !windows

package sigdie

// Reraise ends the process by the signal n, which it caught.
func Reraise(n int) {
	Die(n)
}
