package applet

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
)

// Params reads and sets the parameters of the kernel by their names, such
// as kern.ostype, for sysctl on macOS and on the BSD systems. Linux has the
// files of /proc/sys in its place, and there the part is nil.
type Params interface {
	// Names returns the names of the parameters at or under the name
	// prefix, in the order of the kernel, or every name for "". It fails
	// with an error that wraps [ErrNotFound] when the kernel has none.
	Names(ctx context.Context, prefix string) ([]string, error)
	// Param returns the parameter name. It fails with an error that wraps
	// [ErrNotFound] when the kernel has no such parameter. When only the
	// value cannot be read, the parameter comes with the error, without its
	// data.
	Param(name string) (Param, error)
	// SetParam sets the parameter name to the bytes data, in the form that
	// [Param.Data] has. A string has no zero at its end.
	SetParam(name string, data []byte) error
}

// ParamKind is the kind of the value of a [Param].
type ParamKind int

// The kinds of values.
const (
	// ParamStruct is a struct, whose layout [Param.Format] names.
	ParamStruct ParamKind = iota
	// ParamInt is one or more integers.
	ParamInt
	// ParamString is a text, which ends at the first zero.
	ParamString
)

// Param is a parameter of the kernel.
type Param struct {
	// Kind says what Data holds.
	Kind ParamKind
	// Size is the size of an integer in bytes, and Unsigned is true for an
	// integer without a sign.
	Size     int
	Unsigned bool
	// Format is the format that the kernel gives, such as "I", "IK" for a
	// temperature in tenths of a kelvin, or "S,timeval". It can be empty.
	Format string
	// Data holds the value, in the byte order of the machine.
	Data []byte
}

// The types of a parameter of FreeBSD, DragonFly BSD and macOS, from the
// low bits of its kind. macOS has only the first five.
const (
	oidNode   = 1
	oidInt    = 2
	oidString = 3
	oidS64    = 4
	oidStruct = 5
	oidUint   = 6
	oidLong   = 7
	oidUlong  = 8
	oidU64    = 9
	oidU8     = 10
	oidU16    = 11
	oidS8     = 12
	oidS16    = 13
	oidS32    = 14
	oidU32    = 15
)

// oidParam returns the parameter, without its data, for the kind kind and
// the format format that the kernel of FreeBSD, DragonFly BSD or macOS
// gives. long is the size of a long in bytes.
func oidParam(kind uint32, format string, long int) Param {
	p := Param{Kind: ParamInt, Format: format}
	switch kind & 0x1f {
	case oidInt, oidS32:
		p.Size = 4
	case oidUint, oidU32:
		p.Size, p.Unsigned = 4, true
	case oidLong:
		p.Size = long
	case oidUlong:
		p.Size, p.Unsigned = long, true
	case oidS64:
		p.Size = 8
	case oidU64:
		p.Size, p.Unsigned = 8, true
	case oidS8:
		p.Size = 1
	case oidU8:
		p.Size, p.Unsigned = 1, true
	case oidS16:
		p.Size = 2
	case oidU16:
		p.Size, p.Unsigned = 2, true
	case oidString:
		p.Kind = ParamString
	default:
		p.Kind = ParamStruct
	}
	if p.Kind == ParamInt {
		// macOS has one type for an int and a long, with or without a
		// sign, and says which in the format.
		if kind&0x1f == oidInt && strings.HasPrefix(format, "L") {
			p.Size = long
		}
		p.Unsigned = p.Unsigned || len(format) > 1 && format[1] == 'U'
	}
	return p
}

// The types of a parameter of NetBSD, from the low bits of its flags, and
// the flag of an integer without a sign.
const (
	netbsdNode     = 1
	netbsdInt      = 2
	netbsdString   = 3
	netbsdQuad     = 4
	netbsdBool     = 6
	netbsdUnsigned = 0x80000
)

// netbsdParam returns the parameter name of NetBSD, without its data, for
// the flags flags of its node. NetBSD gives no format of a struct, so the
// names that people read most have it here.
func netbsdParam(name string, flags uint32) Param {
	p := Param{Kind: ParamInt, Unsigned: flags&netbsdUnsigned != 0}
	switch flags & 0xf {
	case netbsdInt:
		p.Size = 4
	case netbsdQuad:
		p.Size = 8
	case netbsdBool:
		p.Size, p.Unsigned = 1, true
	case netbsdString:
		p.Kind = ParamString
	default:
		p.Kind = ParamStruct
		p.Format = map[string]string{
			"kern.boottime":  "S,timespec",
			"kern.clockrate": "S,clockinfo",
			"vm.loadavg":     "S,loadavg",
		}[name]
	}
	return p
}

// openbsdParams holds the parameters of OpenBSD that hail reads. The kernel
// of OpenBSD gives neither the names nor the types of its parameters. Its
// sysctl holds a table of them, and so does hail, for the names that golang.org/x/sys
// knows and that people read most.
var openbsdParams = []struct {
	name  string
	param Param
}{
	{"kern.ostype", Param{Kind: ParamString}},
	{"kern.osrelease", Param{Kind: ParamString}},
	{"kern.osrevision", Param{Kind: ParamInt, Size: 4}},
	{"kern.version", Param{Kind: ParamString}},
	{"kern.maxproc", Param{Kind: ParamInt, Size: 4}},
	{"kern.maxfiles", Param{Kind: ParamInt, Size: 4}},
	{"kern.argmax", Param{Kind: ParamInt, Size: 4}},
	{"kern.securelevel", Param{Kind: ParamInt, Size: 4}},
	{"kern.hostname", Param{Kind: ParamString}},
	{"kern.hostid", Param{Kind: ParamInt, Size: 4, Unsigned: true}},
	{"kern.clockrate", Param{Format: "S,clockinfo"}},
	{"kern.posix1version", Param{Kind: ParamInt, Size: 4}},
	{"kern.ngroups", Param{Kind: ParamInt, Size: 4}},
	{"kern.boottime", Param{Format: "S,timeval"}},
	{"kern.domainname", Param{Kind: ParamString}},
	{"kern.maxpartitions", Param{Kind: ParamInt, Size: 4}},
	{"kern.osversion", Param{Kind: ParamString}},
	{"kern.somaxconn", Param{Kind: ParamInt, Size: 4}},
	{"kern.nprocs", Param{Kind: ParamInt, Size: 4}},
	{"kern.nfiles", Param{Kind: ParamInt, Size: 4}},
	{"vm.loadavg", Param{Format: "S,loadavg"}},
	{"net.inet.ip.forwarding", Param{Kind: ParamInt, Size: 4}},
	{"net.inet.ip.ttl", Param{Kind: ParamInt, Size: 4}},
	{"net.inet6.ip6.forwarding", Param{Kind: ParamInt, Size: 4}},
	{"hw.machine", Param{Kind: ParamString}},
	{"hw.model", Param{Kind: ParamString}},
	{"hw.ncpu", Param{Kind: ParamInt, Size: 4}},
	{"hw.byteorder", Param{Kind: ParamInt, Size: 4}},
	{"hw.pagesize", Param{Kind: ParamInt, Size: 4}},
	{"hw.disknames", Param{Kind: ParamString}},
	{"hw.diskcount", Param{Kind: ParamInt, Size: 4}},
	{"hw.vendor", Param{Kind: ParamString}},
	{"hw.product", Param{Kind: ParamString}},
	{"hw.version", Param{Kind: ParamString}},
	{"hw.physmem", Param{Kind: ParamInt, Size: 8}},
	{"hw.usermem", Param{Kind: ParamInt, Size: 8}},
	{"hw.ncpufound", Param{Kind: ParamInt, Size: 4}},
	{"hw.ncpuonline", Param{Kind: ParamInt, Size: 4}},
}

// openbsdNames returns the names of openbsdParams at or under prefix.
func openbsdNames(prefix string) ([]string, error) {
	var names []string
	for _, p := range openbsdParams {
		if underName(p.name, prefix) {
			names = append(names, p.name)
		}
	}
	if len(names) == 0 {
		return nil, ErrNotFound
	}
	return names, nil
}

// underName reports whether the parameter name is prefix or is under it.
func underName(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	return ok && (prefix == "" || rest == "" || rest[0] == '.')
}

// errParamSize is the error of a value of the kernel that is larger than
// hail reads.
var errParamSize = errors.New("the value is too large")

// maxParam bounds the size of a value of the kernel, in bytes.
const maxParam = 1 << 26

// readGrowing reads a value of the kernel whose size can grow while it is
// read. call fills buf and returns the size of the value. For a nil buf, it
// returns the size only. small reports whether an error of call says that
// buf was too small.
func readGrowing(call func(buf []byte) (int, error), small func(error) bool) ([]byte, error) {
	var last error
	for range 8 {
		n, err := call(nil)
		switch {
		case err != nil:
			return nil, err
		case n <= 0:
			return nil, nil
		case n > maxParam:
			return nil, errParamSize
		}
		buf := make([]byte, n+n/4+16)
		n, err = call(buf)
		if err == nil {
			return buf[:min(max(n, 0), len(buf))], nil
		}
		if !small(err) {
			return nil, err
		}
		last = err
	}
	return nil, last
}

// timeSeconds returns the seconds at the start of a struct timeval or a
// struct timespec b: a number of 64 bits, or of 32 bits when the struct has
// only 8 bytes.
func timeSeconds(b []byte) (int64, bool) {
	switch {
	case len(b) >= 12:
		return int64(binary.NativeEndian.Uint64(b)), true
	case len(b) == 8:
		return int64(int32(binary.NativeEndian.Uint32(b))), true
	}
	return 0, false
}

// hostIDOf returns the identifier of the host in the bytes of kern.hostid,
// which is an int or a long. gethostid(3) keeps its low 32 bits, as hostid
// of GNU prints them.
func hostIDOf(b []byte) (uint32, bool) {
	switch len(b) {
	case 4:
		return binary.NativeEndian.Uint32(b), true
	case 8:
		return uint32(binary.NativeEndian.Uint64(b)), true
	}
	return 0, false
}
