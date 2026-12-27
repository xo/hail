// The build tags are those of applets/all/tmux.go, so that only a build with the
// guest tmux holds its manual.

//go:build (!no_applets || applet_tmux) && !no_applet_tmux && !tinygo && !js && !wasip1

package app

import "github.com/xo/hail/guests/tmux/manual"

func init() {
	manuals["tmux"] = manual.Text
}
