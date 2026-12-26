//go:build !linux || wasip2

package applet

// hostNamespaces returns nil, because only Linux has namespaces.
func hostNamespaces() Namespaces {
	return nil
}
