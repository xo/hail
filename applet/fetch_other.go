//go:build !js

package applet

// systemFetcher returns nil. Only a browser has the function fetch, and an
// applet opens a connection through Sockets on every other platform.
func systemFetcher() Fetcher {
	return nil
}
