//go:build !js

package app

import (
	"os"

	"github.com/xo/hail/proc"
)

// Main runs hail with the command line of the process, and does not
// return. The options opts add to hail, as WithApplets does.
func Main(opts ...Option) {
	apply(opts)
	// A link named after an applet, or hail --applet=NAME, runs the applet
	// and does not return (D48). The check comes before the starter, so
	// that a link named cp never reads --hail-starter.
	runApplet(os.Args)
	// hail --install-links=DIR makes the links, and does not return.
	runLinks(os.Args)
	// A copy of hail that sets the umask and the limits of a child runs
	// that child, and does not return (D6).
	proc.RunStarter(os.Args)
	os.Exit(run(osHost()))
}
