package applet

import "fmt"

// Task is a goroutine that an applet started through [Go] (D49).
type Task struct {
	done chan struct{}
	err  error
}

// Go runs f on a new goroutine, and recovers a panic in it, so that a
// panic does not end the whole process. The applet waits for the task with
// [Task.Wait] before its Run returns.
func Go(f func()) *Task {
	t := &Task{done: make(chan struct{})}
	go func() {
		defer close(t.done)
		defer func() {
			if r := recover(); r != nil {
				t.err = fmt.Errorf("panic in a goroutine of an applet: %v", r)
			}
		}()
		f()
	}()
	return t
}

// Done returns a channel that closes when the task ends.
func (t *Task) Done() <-chan struct{} {
	return t.done
}

// Wait waits for the task to end. It returns an error when the task
// panicked.
func (t *Task) Wait() error {
	<-t.done
	return t.err
}
