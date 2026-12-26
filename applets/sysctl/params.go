package sysctl

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// This file reads and sets the parameters of a system that has no /proc/sys,
// such as macOS and the BSD systems.

// errValue is the error of a value that does not fit its parameter.
var errValue error = syscall.EINVAL

// paramName returns the name of the parameter that the user wrote as key.
// procps-ng also takes slashes between the parts.
func paramName(key string) string {
	return strings.Trim(strings.ReplaceAll(strings.TrimSpace(key), "/", "."), ".")
}

// showNames writes the parameters at or under the name prefix. With loud,
// it writes the errors, but for a parameter in a list, whose value hail
// cannot write or the user cannot read.
func (s *sysctl) showNames(ctx context.Context, prefix string, loud bool) int {
	names, err := s.params.Names(ctx, prefix)
	if err != nil {
		if s.o.ignore && errors.Is(err, applet.ErrNotFound) {
			return 0
		}
		s.stat(prefix, err)
		return 1
	}
	status := 0
	for _, name := range names {
		if ctx.Err() != nil {
			return 1
		}
		if st := s.showParam(name, loud && name == prefix); st != 0 {
			status = st
		}
	}
	return status
}

// stat writes the error err of a search for the parameter name.
func (s *sysctl) stat(name string, err error) {
	if errors.Is(err, applet.ErrNotFound) {
		err = fs.ErrNotExist
	}
	s.inv.Errorf("cannot stat %s: %s", name, applet.ErrorText(applet.Unwrap(err)))
}

// showParam writes the parameter name. With loud, it writes the errors.
func (s *sysctl) showParam(name string, loud bool) int {
	if ok, status := s.wanted(name); !ok {
		return status
	}
	if s.o.names {
		s.out.WriteString(name + "\n")
		return 0
	}
	p, err := s.params.Param(name)
	if err == nil {
		var text string
		if text, err = formatParam(p, s.inv.Zone()); err == nil {
			s.write(name, []byte(text+"\n"))
			return 0
		}
	}
	if !loud {
		return 0
	}
	if errors.Is(err, fs.ErrPermission) {
		s.inv.Errorf("permission denied on key '%s'", name)
	} else {
		s.inv.Errorf("reading key \"%s\": %s", name, applet.ErrorText(applet.Unwrap(err)))
	}
	return 1
}

// setParam sets the parameter name to val, and writes it.
func (s *sysctl) setParam(name, val string) int {
	p, err := s.params.Param(name)
	if errors.Is(err, applet.ErrNotFound) {
		if s.o.ignore {
			return 0
		}
		s.stat(name, err)
		return 1
	}
	// A parameter that can only be set has no value to read, but p has its
	// kind. When p has no kind, err says why.
	data, perr := parseParam(p, val)
	if perr != nil && err != nil {
		perr = err
	}
	if perr == nil && !s.o.dryRun {
		perr = s.params.SetParam(name, data)
	}
	if perr != nil {
		s.inv.Errorf("setting key \"%s\": %s", name, applet.ErrorText(applet.Unwrap(perr)))
		return 1
	}
	s.wrote(name, val)
	return 0
}

// integer returns the integer of p at the start of b, which holds at least
// p.Size bytes, as a number with a sign and as one without.
func integer(p applet.Param, b []byte) (int64, uint64) {
	switch p.Size {
	case 1:
		return int64(int8(b[0])), uint64(b[0])
	case 2:
		v := binary.NativeEndian.Uint16(b)
		return int64(int16(v)), uint64(v)
	case 4:
		v := binary.NativeEndian.Uint32(b)
		return int64(int32(v)), uint64(v)
	}
	v := binary.NativeEndian.Uint64(b)
	return int64(v), v
}

// formatParam returns the value of p as sysctl of FreeBSD writes it. loc is
// the time zone of a date. It fails with an error that wraps
// errors.ErrUnsupported for a struct that hail does not know.
func formatParam(p applet.Param, loc *time.Location) (string, error) {
	switch p.Kind {
	case applet.ParamString:
		s, _, _ := strings.Cut(string(p.Data), "\x00")
		return strings.TrimSuffix(s, "\n"), nil
	case applet.ParamInt:
		if p.Size != 1 && p.Size != 2 && p.Size != 4 && p.Size != 8 {
			return "", errors.ErrUnsupported
		}
		var parts []string
		for b := p.Data; len(b) >= p.Size; b = b[p.Size:] {
			v, u := integer(p, b)
			switch {
			case strings.HasPrefix(p.Format, "IK"):
				parts = append(parts, kelvin(v, p.Format[2:]))
			case p.Unsigned:
				parts = append(parts, strconv.FormatUint(u, 10))
			default:
				parts = append(parts, strconv.FormatInt(v, 10))
			}
		}
		if len(parts) == 0 {
			return "", errors.ErrUnsupported
		}
		return strings.Join(parts, " "), nil
	}
	return formatStruct(p, loc)
}

// kelvin returns the temperature v in degrees Celsius. digits is the number
// of digits after the point that v holds, or "" for one.
func kelvin(v int64, digits string) string {
	n := 1
	if digits != "" && digits[0] >= '0' && digits[0] <= '9' {
		n = int(digits[0] - '0')
	}
	if v < 0 {
		return strconv.FormatInt(v, 10)
	}
	base := 1.0
	for range n {
		base *= 10
	}
	return strconv.FormatFloat(float64(v)/base-273.15, 'f', n, 64) + "C"
}

// formatStruct returns the value of the struct p.
func formatStruct(p applet.Param, loc *time.Location) (string, error) {
	b := p.Data
	switch p.Format {
	case "S,timeval", "S,timespec":
		// The seconds have 64 bits, or 32 bits in a struct of 8 bytes. The
		// second field is a long, or an int with a gap after it.
		var sec, part int64
		switch {
		case len(b) >= 16:
			sec = int64(binary.NativeEndian.Uint64(b))
			part = int64(binary.NativeEndian.Uint64(b[8:]) & 0xffffffff)
		case len(b) == 12:
			sec = int64(binary.NativeEndian.Uint64(b))
			part = int64(binary.NativeEndian.Uint32(b[8:]))
		case len(b) == 8:
			sec = int64(int32(binary.NativeEndian.Uint32(b)))
			part = int64(binary.NativeEndian.Uint32(b[4:]))
		default:
			return "", errors.ErrUnsupported
		}
		unit := "usec"
		if p.Format == "S,timespec" {
			unit = "nsec"
		}
		date := time.Unix(sec, 0).In(loc).Format("Mon Jan _2 15:04:05 2006")
		return fmt.Sprintf("{ sec = %d, %s = %d } %s", sec, unit, part, date), nil
	case "S,loadavg":
		// Three numbers of 32 bits, and a long that divides them.
		if len(b) < 16 {
			return "", errors.ErrUnsupported
		}
		scale := uint64(binary.NativeEndian.Uint32(b[12:]))
		if len(b) >= 24 {
			scale = binary.NativeEndian.Uint64(b[16:])
		}
		if scale == 0 {
			return "", errors.ErrUnsupported
		}
		load := func(at int) float64 {
			return float64(binary.NativeEndian.Uint32(b[at:])) / float64(scale)
		}
		return fmt.Sprintf("{ %.2f %.2f %.2f }", load(0), load(4), load(8)), nil
	case "S,clockinfo":
		if len(b) < 16 {
			return "", errors.ErrUnsupported
		}
		var v [5]int32
		for i := range min(len(v), len(b)/4) {
			v[i] = int32(binary.NativeEndian.Uint32(b[4*i:]))
		}
		stat, prof := v[3], v[4]
		if len(b) < 20 {
			// OpenBSD has no field between tick and stathz.
			stat, prof = v[2], v[3]
		}
		return fmt.Sprintf("{ hz = %d, tick = %d, profhz = %d, stathz = %d }", v[0], v[1], prof, stat), nil
	}
	return "", errors.ErrUnsupported
}

// parseParam returns the bytes of the value text for the parameter p.
// Numbers can have a prefix such as 0x, and a blank or a comma between them.
func parseParam(p applet.Param, text string) ([]byte, error) {
	switch {
	case p.Kind == applet.ParamString:
		return []byte(text), nil
	case p.Kind != applet.ParamInt || strings.HasPrefix(p.Format, "IK"):
		return nil, errors.ErrUnsupported
	}
	fields := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' })
	if len(fields) == 0 {
		return nil, errValue
	}
	var data []byte
	for _, f := range fields {
		var u uint64
		var err error
		if p.Unsigned {
			u, err = strconv.ParseUint(f, 0, 8*p.Size)
		} else {
			var v int64
			v, err = strconv.ParseInt(f, 0, 8*p.Size)
			u = uint64(v)
		}
		if err != nil {
			return nil, errValue
		}
		switch p.Size {
		case 1:
			data = append(data, byte(u))
		case 2:
			data = binary.NativeEndian.AppendUint16(data, uint16(u))
		case 4:
			data = binary.NativeEndian.AppendUint32(data, uint32(u))
		case 8:
			data = binary.NativeEndian.AppendUint64(data, u)
		default:
			return nil, errors.ErrUnsupported
		}
	}
	return data, nil
}
