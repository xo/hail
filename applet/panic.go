package applet

import (
	"fmt"
	"io"
)

// PanicError is the error of a panic in a task of an applet, which
// [Task.Wait] returns. Stack holds the stack of the task at the panic in a
// build with the tag appletdebug, and is nil otherwise (D56).
type PanicError struct {
	// Value is the value of the panic.
	Value any
	// Stack is the stack of the goroutine of the panic, or nil.
	Stack []byte
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("panic in a goroutine of an applet: %v", e.Value)
}

// Panicked writes the line of a panic with the value v in the applet name
// to w, and returns the status 134, as for a program that SIGABRT ended
// (D49). The stack goes to w only in a build with the tag appletdebug,
// because a stack can show data of a privileged run (D56). Call it in the
// function that recovered the panic, so that the stack is that of the
// panic.
func Panicked(w io.Writer, name string, v any) Result {
	if w != nil {
		_, _ = fmt.Fprintf(w, "%s: panic: %v\n", name, v)
		if stack := PanicStack(v); len(stack) > 0 {
			_, _ = w.Write(stack)
		}
	}
	return Exit(134)
}

// PanicStack returns the stack of a panic with the value v, in a build with
// the tag appletdebug, and nil otherwise. For a [PanicError] of a task, it
// returns the stack of the task. Otherwise it returns the stack of the
// goroutine that calls it, which is the goroutine of the panic when a
// deferred function that recovered it calls PanicStack.
func PanicStack(v any) []byte {
	if !debugBuild {
		return nil
	}
	if pe, ok := v.(*PanicError); ok && pe.Stack != nil {
		return pe.Stack
	}
	return debugStack()
}
