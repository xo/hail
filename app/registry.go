package app

import (
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/all"
)

// lookupApplet returns the applet name of this build, or nil. A build
// holds every applet, and with the tag no_applets only those that its tags
// name, such as applet_cp (D76). The tests replace it.
var lookupApplet = all.Lookup

// appletNames returns the names of the applets of this build, which a
// host page shows as files in /usr/bin (W135). The tests replace it.
var appletNames = all.Names

// hasApplets reports whether this build holds an applet. The shell of such
// a build runs its applets, and has the options applet_fallback and
// applet_process of shopt (D48). The tests replace it.
var hasApplets = func() bool {
	return all.Len() > 0
}

// shellApplets returns the registry of applets that the shell runs, or nil
// for a build without an applet.
func shellApplets() func(name string) *applet.Command {
	if !hasApplets() {
		return nil
	}
	return lookupApplet
}
