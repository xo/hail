//go:build !unix || tinygo

package sigdie

import "syscall"

// ignoreAgain does nothing. A build by TinyGo keeps the actions that the
// process started with, and another system has no such signals.
func ignoreAgain(syscall.Signal) {}
