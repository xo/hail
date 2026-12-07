//go:build !linux || wasip2

package proc

// checkNamespaces fails: the platform has no namespaces.
func checkNamespaces(ns *Namespaces) error {
	if ns != nil {
		return errNoNamespaces
	}
	return nil
}
