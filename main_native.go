//go:build !js

package main

import (
	"os"

	"github.com/xo/hail/proc"
)

func main() {
	// A copy of hail that sets the umask and the limits of a child runs
	// that child, and does not return (D6).
	proc.RunStarter(os.Args)
	os.Exit(run(osHost()))
}
