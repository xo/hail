//go:build darwin || dragonfly || freebsd

package applet

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

// The kernels of FreeBSD, DragonFly BSD and macOS answer questions about
// their parameters under the numbers 0.x. The name of the kernel for x is
// in the comment of each.
const (
	oidName     = 1 // sysctl.name: the name of the parameter after it
	oidNext     = 2 // sysctl.next: the numbers of the next parameter
	oidName2oid = 3 // sysctl.name2oid: the numbers of the name that is set
	oidFormat   = 4 // sysctl.oidfmt: the kind and the format
)

// maxParams bounds the number of parameters of one list.
const maxParams = 1 << 20

// systemParams is the part Params of the system.
type systemParams struct{}

// hostParams returns the part Params of the system.
func hostParams() Params {
	return systemParams{}
}

// ask asks the question q about the parameter mib.
func ask(q int32, mib []int32) ([]byte, error) {
	return getParam(append([]int32{0, q}, mib...), nil)
}

// numbers returns the numbers in b.
func numbers(b []byte) []int32 {
	mib := make([]int32, 0, len(b)/4)
	for ; len(b) >= 4; b = b[4:] {
		mib = append(mib, int32(binary.NativeEndian.Uint32(b)))
	}
	return mib
}

// nameMIB returns the numbers of the parameter name.
func nameMIB(name string) ([]int32, error) {
	if name == "" {
		return nil, fmt.Errorf("%q: %w", name, ErrNotFound)
	}
	b := make([]byte, 4*unix.CTL_MAXNAME)
	n, err := paramCall([]int32{0, oidName2oid}, b, []byte(name))
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, fmt.Errorf("%s: %w", name, ErrNotFound)
	case err != nil:
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return numbers(b[:min(max(n, 0), len(b))]), nil
}

// describe returns the kind of the parameter mib, and the parameter
// without its data.
func describe(mib []int32) (uint32, Param, error) {
	b, err := ask(oidFormat, mib)
	if err != nil {
		return 0, Param{}, err
	}
	if len(b) < 4 {
		return 0, Param{}, unsupported
	}
	kind := binary.NativeEndian.Uint32(b)
	format, _, _ := bytes.Cut(b[4:], []byte{0})
	return kind, oidParam(kind, string(format), strconv.IntSize/8), nil
}

// Names returns the names of the parameters at or under prefix.
func (systemParams) Names(ctx context.Context, prefix string) ([]string, error) {
	// The lists of FreeBSD and of macOS start at kern, the number 1.
	at, under := []int32{1}, []int32(nil)
	if prefix != "" {
		mib, err := nameMIB(prefix)
		if err != nil {
			return nil, err
		}
		kind, _, err := describe(mib)
		if err == nil && kind&0xf != oidNode {
			return []string{prefix}, nil
		}
		at, under = mib, mib
	}
	var names []string
	for range maxParams {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := ask(oidNext, at)
		if errors.Is(err, unix.ENOENT) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("sysctl.next: %w", err)
		}
		next := numbers(b)
		if len(next) < len(under) || !slices.Equal(next[:len(under)], under) || slices.Equal(next, at) || len(next) == 0 {
			break
		}
		at = next
		b, err = ask(oidName, at)
		if err != nil {
			// A parameter of a device can go away between two calls.
			continue
		}
		name, _, _ := bytes.Cut(b, []byte{0})
		names = append(names, string(name))
	}
	return names, nil
}

// Param returns the parameter name.
func (systemParams) Param(name string) (Param, error) {
	mib, err := nameMIB(name)
	if err != nil {
		return Param{}, err
	}
	_, p, err := describe(mib)
	if err != nil {
		return Param{}, fmt.Errorf("%s: %w", name, err)
	}
	if p.Data, err = getParam(mib, nil); err != nil {
		return p, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

// SetParam sets the parameter name.
func (systemParams) SetParam(name string, data []byte) error {
	mib, err := nameMIB(name)
	if err != nil {
		return err
	}
	if err := setParam(mib, data); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
