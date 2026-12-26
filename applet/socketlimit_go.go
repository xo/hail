//go:build !tinygo

package applet

// socketsAtOnce is the most sockets that wait at the same time. Go waits for
// all of them with a few threads.
const socketsAtOnce = mostSockets
