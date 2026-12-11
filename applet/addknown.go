package applet

// AddKnown makes the program name known as an applet, with the information
// info, for a command that a build adds through the package app, such as a
// guest (D52). It replaces what the project knows of name. Call it before
// any shell starts: the map has no lock.
func AddKnown(name string, info Info) {
	known[name] = info
}
