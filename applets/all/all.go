// Package all is the registry of the applets of a build of hail (D50). Each
// generated file of this folder adds one applet behind its build tags. A
// build holds every applet by default. The tag no_applets leaves them all
// out, a tag such as applet_cp puts one back, and a tag such as no_applet_cp
// leaves one out (D76). internal/cmd/appletgen writes the files from applets/manifest.yaml.
package all

import (
	"maps"
	"slices"

	"github.com/xo/hail/applet"
)

// commands holds the applets of the build, by name.
var commands = map[string]*applet.Command{}

// add adds the applet cmd to the build. Only the init functions of the
// generated files call it.
func add(cmd *applet.Command) {
	commands[cmd.Name] = cmd
}

// Lookup returns the applet name of this build, or nil.
func Lookup(name string) *applet.Command {
	return commands[name]
}

// Len returns the number of applets in this build.
func Len() int {
	return len(commands)
}

// Names returns the names of the applets in this build, in order.
func Names() []string {
	return slices.Sorted(maps.Keys(commands))
}
