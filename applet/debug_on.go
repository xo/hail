//go:build appletdebug

package applet

import "runtime/debug"

// debugBuild is true in a build with the tag appletdebug, which prints the
// stack of a panic in an applet (D56).
const debugBuild = true

// debugStack returns the stack of the goroutine that calls it.
func debugStack() []byte {
	return debug.Stack()
}
