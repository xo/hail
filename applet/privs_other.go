//go:build !linux || wasip2

package applet

// Privs fails: the privileges of setpriv are features of Linux.
func (systemPrivs) Privs() (Privs, error) {
	return Privs{}, unsupported
}
