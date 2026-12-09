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
}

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
