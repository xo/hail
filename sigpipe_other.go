//go:build !tinygo || !unix || wasip2

package main

// handleSIGPIPE does nothing. The runtime of Go already makes a write to a
// pipe with no reader fail with EPIPE on each descriptor but 1 and 2.
func handleSIGPIPE() {}
