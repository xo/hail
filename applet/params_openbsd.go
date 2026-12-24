package applet

import (
	"context"
	"fmt"

	"golang.org/x/sys/unix"
)

// systemParams is the part Params of OpenBSD, which only reads the
// parameters of openbsdParams. A program on OpenBSD makes its system calls
// through libc, and golang.org/x/sys has no call of libc that sets a
// parameter.
type systemParams struct{}

// hostParams returns the part Params of the system.
func hostParams() Params {
	return systemParams{}
}

// Names returns the names of the parameters at or under prefix.
func (systemParams) Names(_ context.Context, prefix string) ([]string, error) {
	return openbsdNames(prefix)
}

// Param returns the parameter name.
func (systemParams) Param(name string) (Param, error) {
	for _, e := range openbsdParams {
		if e.name != name {
			continue
		}
		p := e.param
		b, err := unix.SysctlRaw(name)
		if err != nil {
			return p, fmt.Errorf("%s: %w", name, err)
		}
		p.Data = b
		return p, nil
	}
	return Param{}, fmt.Errorf("%s: %w", name, ErrNotFound)
}

// SetParam fails.
func (systemParams) SetParam(name string, _ []byte) error {
	return fmt.Errorf("%s: %w", name, unsupported)
}
