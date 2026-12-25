//go:build !tinygo && !js

package curl

// The protocols and the features that --version names. The part of TLS of
// the invocation speaks TLS in a build of Go.
const (
	protocols = "http https"
	features  = "IPv6 Largefile libz PSL SSL UnixSockets"
)
