package lspci

import (
	"errors"
	"strconv"
	"strings"
)

// filter keeps the devices of -s and of -d. A nil field keeps every device.
type filter struct {
	domain, bus, dev, fn  *uint32
	vendor, device, iface *uint32
	// class holds the digits of the class, and mask those that count.
	class, mask uint32
}

// field reads a field of a filter in base 16, up to most. A field that is
// empty or * keeps every value.
func field(s string, most uint64) (*uint32, bool) {
	if s == "" || s == "*" {
		return nil, true
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	n, err := strconv.ParseUint(s, 16, 64)
	if err != nil || n > most {
		return nil, false
	}
	v := uint32(n)
	return &v, true
}

// slot reads the value of -s, [[[[DOMAIN]:]BUS]:][SLOT][.[FUNC]].
func (f *filter) slot(s string) error {
	f.domain, f.bus, f.dev, f.fn = nil, nil, nil, nil
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return errors.New("Too many fields")
	}
	dev, fn, _ := strings.Cut(parts[len(parts)-1], ".")
	if strings.Contains(fn, ".") {
		return errors.New("Invalid slot/function number")
	}
	parts = parts[:len(parts)-1]
	var ok bool
	if len(parts) > 1 {
		if f.domain, ok = field(parts[0], 1<<32-1); !ok {
			return errors.New("Invalid domain number")
		}
	}
	if len(parts) > 0 {
		if f.bus, ok = field(parts[len(parts)-1], 0xff); !ok {
			return errors.New("Invalid bus number")
		}
	}
	if f.dev, ok = field(dev, 0x1f); !ok {
		return errors.New("Invalid slot number")
	}
	if f.fn, ok = field(fn, 7); !ok {
		return errors.New("Invalid function number")
	}
	return nil
}

// id reads the value of -d, [VENDOR]:[DEVICE][:CLASS[:PROGIF]]. A digit x of
// the class stands for each digit.
func (f *filter) id(s string) error {
	f.vendor, f.device, f.iface, f.class, f.mask = nil, nil, nil, 0, 0
	parts := strings.Split(s, ":")
	switch {
	case len(parts) < 2:
		return errors.New("At least two fields must be given")
	case len(parts) > 4:
		return errors.New("Too many fields")
	}
	var ok bool
	if f.vendor, ok = field(parts[0], 0xffff); !ok {
		return errors.New("Invalid vendor ID")
	}
	if f.device, ok = field(parts[1], 0xffff); !ok {
		return errors.New("Invalid device ID")
	}
	if len(parts) > 2 && parts[2] != "" && parts[2] != "*" {
		digits := strings.TrimPrefix(strings.TrimPrefix(parts[2], "0x"), "0X")
		if len(digits) == 0 || len(digits) > 8 {
			return errors.New("Invalid class code")
		}
		f.mask = 0xffffffff
		for _, c := range digits {
			f.class, f.mask = f.class<<4, f.mask<<4
			if c == 'x' || c == 'X' {
				continue
			}
			n, err := strconv.ParseUint(string(c), 16, 4)
			if err != nil {
				return errors.New("Invalid class code")
			}
			f.class, f.mask = f.class|uint32(n), f.mask|0xf
		}
	}
	if len(parts) > 3 {
		if f.iface, ok = field(parts[3], 0xff); !ok {
			return errors.New("Invalid programming interface code")
		}
	}
	return nil
}

// keep reports whether the filter keeps the device d.
func (f *filter) keep(d *device) bool {
	same := func(want *uint32, v uint32) bool { return want == nil || *want == v }
	return same(f.domain, d.addr.domain) && same(f.bus, uint32(d.addr.bus)) && same(f.dev, uint32(d.addr.dev)) &&
		same(f.fn, uint32(d.addr.fn)) && same(f.vendor, d.vendor) && same(f.device, d.device) &&
		same(f.iface, d.progIf) && d.class&f.mask == f.class&f.mask
}
