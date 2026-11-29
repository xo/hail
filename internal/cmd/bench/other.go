//go:build !unix

// Command bench measures hail against bash and brush on Unix (W17). It is
// not part of hail.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "bench runs on Unix only, where wait4 reports the memory of a process")
	os.Exit(1)
}
