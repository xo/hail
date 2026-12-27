//go:build !linux || wasip2

package proc

// startEnter fails: the platform has no namespaces.
func startEnter(string, []string, *Attr) (*Process, error) {
	return nil, errNoNamespaces
}

// runEnter does nothing: no request gives a starter namespaces to enter.
func runEnter(*starter) {}
