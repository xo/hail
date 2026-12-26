//go:build !unix || wasip2

package applet

// socketsWithoutLimit is the number of sockets for a process with no limit
// of open files. Windows has none for sockets.
const socketsWithoutLimit = 1024
