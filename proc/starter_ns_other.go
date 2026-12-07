//go:build !linux && !tinygo && unix

package proc

// runNS does nothing: only a build by Go on Linux gives a starter steps of
// namespaces.
func runNS(*starter) {}
