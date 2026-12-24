package applet

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// systemParams is the part Params of NetBSD.
type systemParams struct{}

// hostParams returns the part Params of the system.
func hostParams() Params {
	return systemParams{}
}

// clearMIB returns the numbers of KERN_MSGBUFCLR, which empties the buffer
// of the messages.
func clearMIB() ([]int32, error) {
	return []int32{unix.CTL_KERN, 87}, nil
}

// maxParams bounds the number of parameters of one list.
const maxParams = 1 << 20

// node is a parameter of NetBSD, or a folder of them.
type node struct {
	num   int32
	flags uint32
	name  string
}

// sizeofNode is the size of a struct sysctlnode.
const sizeofNode = int(unsafe.Sizeof(unix.Sysctlnode{}))

// children returns the nodes right under the numbers mib, as the query
// CTL_QUERY of the kernel gives them.
func children(mib []int32) ([]node, error) {
	query := make([]byte, sizeofNode)
	// The first field of the node holds the version of its layout.
	binary.NativeEndian.PutUint32(query, unix.SYSCTL_VERS_1)
	b, err := getParam(append(mib[:len(mib):len(mib)], unix.CTL_QUERY), query)
	if err != nil {
		return nil, err
	}
	var list []node
	for ; len(b) >= sizeofNode; b = b[sizeofNode:] {
		// The fields are the flags, the number, and the name in 32 bytes.
		name, _, _ := strings.Cut(string(b[8:40]), "\x00")
		list = append(list, node{
			flags: binary.NativeEndian.Uint32(b),
			num:   int32(binary.NativeEndian.Uint32(b[4:])),
			name:  name,
		})
	}
	return list, nil
}

// findNode returns the numbers and the node of the parameter name.
func findNode(name string) ([]int32, node, error) {
	var mib []int32
	var at node
	for part := range strings.SplitSeq(name, ".") {
		list, err := children(mib)
		if err != nil {
			return nil, node{}, fmt.Errorf("%s: %w", name, ErrNotFound)
		}
		found := false
		for _, n := range list {
			if n.name == part {
				at, found = n, true
				break
			}
		}
		if !found || len(mib) >= unix.CTL_MAXNAME {
			return nil, node{}, fmt.Errorf("%s: %w", name, ErrNotFound)
		}
		mib = append(mib, at.num)
	}
	return mib, at, nil
}

// Names returns the names of the parameters at or under prefix.
func (systemParams) Names(ctx context.Context, prefix string) ([]string, error) {
	var mib []int32
	if prefix != "" {
		m, n, err := findNode(prefix)
		if err != nil {
			return nil, err
		}
		if n.flags&0xf != netbsdNode {
			return []string{prefix}, nil
		}
		mib = m
	}
	var names []string
	var walk func(mib []int32, prefix string) error
	walk = func(mib []int32, prefix string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		list, err := children(mib)
		if err != nil || len(mib) >= unix.CTL_MAXNAME {
			// Some nodes, such as proc, have no list.
			return nil
		}
		for _, n := range list {
			name := n.name
			if prefix != "" {
				name = prefix + "." + n.name
			}
			if n.flags&0xf == netbsdNode {
				if err := walk(append(mib[:len(mib):len(mib)], n.num), name); err != nil {
					return err
				}
				continue
			}
			if len(names) >= maxParams {
				return nil
			}
			names = append(names, name)
		}
		return nil
	}
	if err := walk(mib, prefix); err != nil {
		return nil, err
	}
	return names, nil
}

// Param returns the parameter name.
func (systemParams) Param(name string) (Param, error) {
	mib, n, err := findNode(name)
	if err != nil {
		return Param{}, err
	}
	p := netbsdParam(name, n.flags)
	if p.Data, err = getParam(mib, nil); err != nil {
		return p, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

// SetParam sets the parameter name.
func (systemParams) SetParam(name string, data []byte) error {
	mib, n, err := findNode(name)
	if err != nil {
		return err
	}
	if n.flags&0xf == netbsdString {
		// NetBSD wants the zero at the end of a string.
		data = append(data[:len(data):len(data)], 0)
	}
	if err := setParam(mib, data); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
