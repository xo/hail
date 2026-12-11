package applet

// Info is what the project knows of an applet name: the program that it
// follows (D51), and the first line of the version of that program (D53).
type Info struct {
	// Program and Release name the reference, such as "GNU coreutils"
	// and "9.12".
	Program, Release string
	// Commit is the commit after Release that the applet follows, such as
	// "43504829", or "" when it follows the release itself.
	Commit string
	// Line is the first line that the reference prints for --version,
	// such as "cat (GNU coreutils) 9.12", or "" when appletgen does not
	// know it.
	Line string
	// Job says when an interactive shell with job control runs the applet
	// as a job of its own, with a keeper (W83).
	Job Job
	// Process is true for a guest (D52): where hail can start a process,
	// the shell runs it as a copy of hail with the name of the program,
	// and never in the process of the shell.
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

// AddKnown makes the program name known as an applet, with the information
// info, for a command that a build adds through the package app, such as a
// guest (D52). It replaces what the project knows of name. Call it before
// any shell starts: the map has no lock.
func AddKnown(name string, info Info) {
	known[name] = info
}

// IsKnown reports whether name is the name of an applet that the project
// knows, in this build or not (D48).
func IsKnown(name string) bool {
	_, ok := known[name]
	return ok
}
