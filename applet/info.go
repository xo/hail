package applet

import (
	"maps"
	"slices"
)

// Info is what the project knows of an applet name: the program that it
// follows (D51), and the first line of the version of that program (D53).
type Info struct {
	// Program and Release name the reference, such as "GNU coreutils"
	// and "9.13".
	Program, Release string
	// Commit is the commit after Release that the applet follows, such as
	// "30349adc", or "" when it follows the release itself.
	Commit string
	// Line is the first line that the reference prints for --version,
	// such as "cat (GNU coreutils) 9.13", or "" when appletgen does not
	// know it.
	Line string
	// Job says when an interactive shell with job control runs the applet
	// as a job of its own, with a keeper (W83).
	Job Job
	// Process is true for a guest (D52) and for an applet that needs a
	// process of its own, such as git (D124): where hail can start a
	// process, the shell runs it as a copy of hail with the name of the
	// program, and never in the process of the shell.
	Process bool
}

// Job is when the shell runs an applet as a job of its own: the field job
// of applets/manifest.yaml.
type Job int

// The values of Job.
const (
	// JobNever runs the applet in the process of the shell.
	JobNever Job = iota
	// JobAlways runs the applet as a job: it reads the terminal or can
	// run long, as less and sleep do.
	JobAlways
	// JobStdin runs the applet as a job when its standard input is a
	// terminal: it reads its standard input, as cat does.
	JobStdin
)

// Known returns what the project knows of the applet name, and the zero
// Info for a name that is not an applet.
func Known(name string) Info {
	return known[name]
}

// IsKnown reports whether name is the name of an applet that the project
// knows, in this build or not (D48).
func IsKnown(name string) bool {
	_, ok := known[name]
	return ok
}

// KnownNames returns the names of the applets that the project knows, in
// order.
func KnownNames() []string {
	return slices.Sorted(maps.Keys(known))
}
