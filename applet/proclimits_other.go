//go:build !unix || wasip2

package applet

// resourceNumber fails: the system has no limits that hail sets.
func resourceNumber(Resource) (int, bool) { return 0, false }

// ProcLimit fails, as resourceNumber.
func (systemProcLimits) ProcLimit(int, Resource) (soft, hard uint64, err error) {
	return 0, 0, unsupported
}

// SetProcLimit fails, as resourceNumber.
func (systemProcLimits) SetProcLimit(int, Resource, uint64, uint64) error { return unsupported }
