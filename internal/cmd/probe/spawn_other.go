//go:build !linux

package main

import "context"

// probeSpawn is skipped where spawn has no system calls written for it.
func probeSpawn(context.Context) error {
	return errSkipped
}
