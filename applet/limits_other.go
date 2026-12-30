//go:build !unix || wasip2

package applet

// Limit fails: this system has no limits that hail reads.
func (systemLimits) Limit(Resource) (uint64, error) {
	return 0, unsupported
}
