//go:build !(linux && !wasip2) && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package applet

// hostWatcher returns nil. The system tells no changes of files to hail.
func hostWatcher() Watcher {
	return nil
}
