// Command hail is the full build of hail: hail with every applet and the
// guests of D52, in a module of its own so that the modules of a guest
// never enter the go.mod of hail (D50, W86). Build it with the tags
// applets and guests:
//
//	go build -tags applets,guests -o hail .
//
// A file of this package adds each guest behind its tag, guest_<name> or
// guests, and behind the targets that the guest builds for.
package main

import (
	"github.com/xo/hail/app"
	"github.com/xo/hail/applet"
)

// guests holds the guests of this build. The file of each guest adds to it.
var guests []*applet.Command

func main() {
	app.Main(app.WithApplets(guests...))
}
