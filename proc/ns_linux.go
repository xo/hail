//go:build linux && !wasip2

package proc

// checkNamespaces accepts ns: the child takes the namespaces, or fails
// with an [*NSError].
func checkNamespaces(*Namespaces) error {
	return nil
}
