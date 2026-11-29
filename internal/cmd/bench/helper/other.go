//go:build !unix

// Command helper starts one shell for internal/cmd/bench on Unix. It is
// not part of hail.
package main

import "os"

func main() {
	os.Exit(1)
}
