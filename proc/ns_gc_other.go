//go:build !tinygo && !linux && !windows && !wasip1 && !js

package proc

import "syscall"

// setNamespaces does nothing: Start refuses namespaces here.
func setNamespaces(*syscall.SysProcAttr, *Namespaces) error {
	return nil
}

// nsError returns err.
func nsError(_ *Namespaces, err error) error {
	return err
}
