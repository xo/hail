//go:build js || tinygo || wasip1

package all

import (
	"context"
	"fmt"
	"runtime"

	"github.com/xo/hail/applet"
)

// lackingStatus is the status of a command that a build lists and cannot
// run. bash gives 126 for a command that it finds and cannot run.
const lackingStatus = 126

// addLacking adds to the build a command name that the build lists and
// cannot run, such as ps in the browser build (W139) and curl in a build by
// TinyGo outside a browser (D78). The command writes "hail: ps: command not available in
// js/wasm build", or "TinyGo build" outside a browser, and ends with
// lackingStatus (W142). The generated files <name>_js.go and
// <name>_tinygo.go call it, for the rows of applets/manifest.yaml whose
// field browser, tinygo or wasip1 is false, and for the guests under TinyGo.
// A build for wasip1 by Go names itself wasip1/wasm (D89).
func addLacking(name string) {
	build := "TinyGo"
	if runtime.GOOS == "js" || runtime.Compiler != "tinygo" {
		build = runtime.GOOS + "/" + runtime.GOARCH
	}
	add(&applet.Command{
		Name:    name,
		Lacking: true,
		Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
			_, _ = fmt.Fprintf(inv.Stderr, "hail: %s: command not available in %s build\n", name, build)
			return applet.Exit(lackingStatus)
		},
	})
}
