package applet

// OOMScores reads and sets how soon Linux ends a process when it has no memory
// left, for choom.
type OOMScores interface {
	// OOMScore returns the score of the process pid, from 0 to about 2000,
	// and its adjustment, from -1000 to 1000. Linux ends the process with
	// the highest score first. The pid 0 is the process of the caller.
	OOMScore(pid int) (score, adjust int, err error)
	// SetOOMAdjust sets the adjustment of the process pid.
	SetOOMAdjust(pid, adjust int) error
}
