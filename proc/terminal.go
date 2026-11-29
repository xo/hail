package proc

// A shell with job control moves the terminal between the process groups of
// its jobs and its own group. These functions do that for hail itself. A
// child gets the terminal through Attr.Foreground when it starts.

// SetForeground makes the process group pgid the group in the foreground of
// the terminal on the descriptor fd of hail, as tcsetpgrp does. hail calls it
// to take its terminal back from a job, while hail is in the background, so
// SIGTTOU does not stop or interrupt hail during the call. On a Unix system
// other than Linux, the call ignores SIGTTOU for a moment, which takes away
// a handler that os/signal set for it: the caller sets it again.
func SetForeground(fd, pgid int) error {
	return setForeground(fd, pgid)
}

// Foreground returns the process group in the foreground of the terminal on
// the descriptor fd, as tcgetpgrp does.
func Foreground(fd int) (int, error) {
	return foreground(fd)
}

// Getpgrp returns the process group of hail.
func Getpgrp() int {
	return getpgrp()
}

// SetOwnGroup puts hail in a process group of its own, as an interactive
// shell with job control does when it starts. It changes the process, so
// hail calls it only at start-up (D7).
func SetOwnGroup() error {
	return setOwnGroup()
}
