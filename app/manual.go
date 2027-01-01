//go:build !js

package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/xo/hail/applet"
)

// manualOption is the option that shows a manual that hail holds, as in
// hail --manual=tmux. It counts only as the first argument, as appletOption
// does (D130). bash has no option of that name.
const manualOption = "--manual="

// manuals holds the manuals of this build, by the name of the applet. Each
// function unpacks one, with escape sequences for bold and underline. A file with
// the build tags of the applet adds its manual, so that a build without the applet
// does not hold it.
var manuals = map[string]func() (string, error){}

// runManual shows a manual and ends the process, when the arguments args of the
// process ask for one. It returns when they do not, and under the name of another
// shell.
func runManual(args []string) {
	if len(args) < 2 || shellName(args[0]) != "" {
		return
	}
	name, ok := strings.CutPrefix(args[1], manualOption)
	if !ok {
		return
	}
	fail := func(status int, text string) {
		fmt.Fprintf(os.Stderr, "hail: %s: %s\n", args[1], text)
		os.Exit(status)
	}
	switch {
	case len(args) > 2:
		fail(2, "too many arguments")
	case name == "":
		fail(2, "option requires a name")
	case manuals[name] == nil:
		fail(1, "this build has no such manual")
	}
	dropIDs("hail")
	text, err := manuals[name]()
	if err != nil {
		fail(1, err.Error())
	}
	applet.MainArgs(&applet.Command{Name: "hail", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return showManual(ctx, inv, lookupApplet("less"), text)
	}}, []string{"hail"}, false)
}

// showManual shows the manual text in the applet pager when the standard output
// of inv is a terminal. Otherwise, and in a build without the pager, it writes the
// text without its escape sequences.
func showManual(ctx context.Context, inv *applet.Invocation, pager *applet.Command, text string) applet.Result {
	if pager == nil || pager.Lacking || !inv.IsTerminal(1) {
		style := regexp.MustCompile("\x1b\\[[0-9]*m")
		if _, err := io.WriteString(inv.Stdout, style.ReplaceAllLiteralString(text, "")); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	sub := *inv
	sub.Args, sub.Applet = []string{pager.Name, "-R"}, pager.Name
	sub.Stdin = strings.NewReader(text)
	return pager.Run(ctx, &sub)
}
