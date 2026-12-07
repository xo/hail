//go:build !js

package main

import (
	"os"

	"github.com/xo/hail/proc"
)

func main() {
	// A link named after an applet, or hail --applet=NAME, runs the applet
	// and does not return (D48). The check comes before the starter, so
	// that a link named cp never reads --hail-starter.
	runApplet(os.Args)
	// A copy of hail that sets the umask and the limits of a child runs
	// that child, and does not return (D6).
	proc.RunStarter(os.Args)
	os.Exit(run(osHost()))
}
