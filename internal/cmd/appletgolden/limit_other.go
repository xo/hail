//go:build !linux

package main

import "errors"

// limitMemory fails, because only Linux runs the containers of -turtle.
func limitMemory(int, uint64) error {
	return errors.ErrUnsupported
}
