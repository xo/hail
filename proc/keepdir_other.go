//go:build !unix || wasip2

package proc

// keepDir returns attr. Only Unix has a working directory that the process
// cannot enter again.
func keepDir(attr *Attr) *Attr {
	return attr
}
