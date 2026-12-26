//go:build !(linux && !wasip2) && !darwin && !freebsd && !netbsd && !openbsd && !windows

package applet

// systemSocketTable returns the part SocketTable of a system that lists no
// sockets, such as WASI and the browser. Every call fails.
func systemSocketTable() SocketTable {
	return noSocketTable{}
}
