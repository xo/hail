//go:build tinygo && !js

package curl

// The protocols and the features that --version names. The package
// crypto/tls of TinyGo leaves TLS to the device of the network of a board,
// so the invocation has no TLS, and HTTPS fails as in a curl built without
// TLS.
const (
	protocols = "http"
	features  = "IPv6 Largefile libz UnixSockets"
)
