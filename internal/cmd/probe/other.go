//go:build !unix

package main

import "context"

// probeSignal is skipped where there is no SIGCHLD.
func probeSignal(context.Context) error {
	return errSkipped
}

// probeTerminal is skipped where there are no process groups to give the
// terminal to.
func probeTerminal(context.Context) error {
	return errSkipped
}
