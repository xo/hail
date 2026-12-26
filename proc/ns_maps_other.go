//go:build !linux || wasip2

package proc

// giveMaps fails: the platform has no user namespaces.
func giveMaps(int, *Attr) error {
	return errNoNamespaces
}
