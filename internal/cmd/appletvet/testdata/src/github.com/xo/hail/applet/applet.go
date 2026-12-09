// Package applet is a stub of the package applet of hail, for the tests
// of appletvet.
package applet

// Task is a goroutine that Go started.
type Task struct{}

// Go runs f.
func Go(f func()) *Task {
	f()
	return &Task{}
}

// Wait waits for t.
func (t *Task) Wait() error {
	return nil
}
