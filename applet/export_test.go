package applet

// SampleProcs returns the part Procs of a system without /proc, over the
// processes of fakeSource, for the tests of the applets that read it.
func SampleProcs() Procs {
	h, _ := fakeProcs()
	return h
}
