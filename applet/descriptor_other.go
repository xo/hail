//go:build !unix || wasip2

package applet

// processDescriptors gives no descriptors above 2 where the system has no
// fcntl to find them.
type processDescriptors struct{}

// Descriptor returns false.
func (processDescriptors) Descriptor(int) (any, bool) {
	return nil, false
}
