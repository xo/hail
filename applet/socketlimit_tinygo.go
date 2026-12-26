//go:build tinygo

package applet

// socketsAtOnce is the most sockets that wait at the same time. In a build by
// TinyGo, a thread of the system waits for each one.
const socketsAtOnce = 64
