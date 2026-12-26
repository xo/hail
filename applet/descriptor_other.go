//go:build !unix || wasip2

package applet

import (
	"errors"
	"fmt"
)

// errDescriptor is the error of a read or a write of a descriptor above 2.
var errDescriptor = fmt.Errorf("a descriptor above 2: %w", errors.ErrUnsupported)

// processDescriptors gives no descriptors above 2 where the system has no
// fcntl to find them.
type processDescriptors struct{}

// Descriptor returns false.
func (processDescriptors) Descriptor(int) (any, bool) {
	return nil, false
}

// Read fails, because no applet gets such a descriptor here.
func (RawDescriptor) Read([]byte) (int, error) {
	return 0, errDescriptor
}

// Write fails, because no applet gets such a descriptor here.
func (RawDescriptor) Write([]byte) (int, error) {
	return 0, errDescriptor
}
