//go:build !unix || wasip2

package applet

// systemLocks is the part Locks where the system has no locks that hail
// can take. A file without a descriptor, such as a file in memory, has
// no locks of the system, and every lock on it succeeds.
type systemLocks struct{}

// TryLock succeeds for a file without a descriptor, and fails otherwise.
func (systemLocks) TryLock(f any, _ Lock) (bool, error) {
	if _, ok := f.(interface{ Fd() uintptr }); !ok {
		return true, nil
	}
	return false, unsupported
}
