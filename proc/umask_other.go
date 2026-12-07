//go:build !unix || wasip2

package proc

// withUmask runs start: the platform has no umask.
func withUmask(_ uint32, start func()) {
	start()
}
