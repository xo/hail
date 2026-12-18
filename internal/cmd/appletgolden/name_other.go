//go:build !windows

package main

// badName returns false: the other systems take any name of a case.
func badName(error) bool {
	return false
}
