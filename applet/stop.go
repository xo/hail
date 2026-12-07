package applet

// Stop is an error that a hook of a flag returns to end the parse at once,
// after the hook wrote its own message, as a GNU program exits in the middle
// of its loop over getopt for a bad value: "head: invalid number of lines:
// 'x'". [Invocation.Parse] then returns the status Status. When Usage is
// true, it first writes the line that points to --help.
type Stop struct {
	Status int
	Usage  bool
}

func (e *Stop) Error() string {
	return "stop"
}
