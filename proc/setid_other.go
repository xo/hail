//go:build !unix || wasip2

package proc

// SetID reports false: the system has no effective IDs.
func SetID() bool {
	return false
}

// DropIDs does nothing: the system has no effective IDs.
func DropIDs() error {
	return nil
}
