//go:build !wasip2

package applet

// DiskCounters fails, because Linux counts the requests in files.
func (hostDiskIO) DiskCounters() ([]DiskCounter, error) {
	return nil, ErrDiskFiles
}
