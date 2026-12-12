package all

import (
	"context"
	"runtime"

	"github.com/xo/hail/applet"
)

// lackingStatus is the status of a command that the browser build lists
// and cannot run. bash gives 126 for a command that it finds and cannot
// run.
const lackingStatus = 126

// addLacking adds to the build a command name that the browser build
// lists in /usr/bin and cannot run, such as ps (W139). The command writes
// a message that names a native build, and ends with lackingStatus. The
// generated files <name>_js.go call it, for each row of
// applets/manifest.yaml whose field browser is false.
func addLacking(name string) {
	add(&applet.Command{
		Name: name,
		Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
			inv.Errorf("not available in the %s/%s build of hail: try a native build", runtime.GOOS, runtime.GOARCH)
			return applet.Exit(lackingStatus)
		},
	})
}
