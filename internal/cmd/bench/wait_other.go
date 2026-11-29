//go:build unix && !linux

package main

// waitExited returns nil, so that wait reaps the shell to learn that it
// ended. Then the ID of its process group can be taken by another process,
// so killGroup does nothing, and wait kills the shell alone.
func waitExited(int) <-chan struct{} {
	return nil
}

// killGroup does nothing outside Linux (waitExited).
func killGroup(int) {}
