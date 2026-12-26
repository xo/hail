package lsscsi

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// address is the place of a device: its host, channel, target and logical
// unit. A device of NVMe has the number of its controller, the identifier of
// the controller and that of the namespace after the host nvmeHost.
type address struct {
	host, channel, target int
	lun                   uint64
}

// nvmeHost stands for the letter N of a device of NVMe. It is above each host
// of SCSI, so that NVMe comes last.
const nvmeHost = math.MaxInt32

// compare puts the addresses in order.
func (a address) compare(b address) int {
	return cmp.Or(cmp.Compare(a.host, b.host), cmp.Compare(a.channel, b.channel), cmp.Compare(a.target, b.target), cmp.Compare(a.lun, b.lun))
}

// readAddress decodes a name of sysfs such as "2:0:0:1".
func readAddress(s string) (address, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 4 {
		return address{}, false
	}
	var a address
	for i, to := range []*int{&a.host, &a.channel, &a.target} {
		n, err := strconv.ParseUint(parts[i], 10, 31)
		if err != nil {
			return address{}, false
		}
		*to = int(n)
	}
	lun, err := strconv.ParseUint(parts[3], 10, 64)
	a.lun = lun
	return a, err == nil && a.host != nvmeHost
}

// target returns the name of the target in sysfs.
func (a address) targetName() string {
	return fmt.Sprintf("target%d:%d:%d", a.host, a.channel, a.target)
}

// String returns the name of the device in sysfs.
func (a address) String() string {
	return fmt.Sprintf("%d:%d:%d:%d", a.host, a.channel, a.target, a.lun)
}

// tuple returns the address in brackets. hex tells how to write the logical
// unit: 0 in base 10, 1 as the specification does, and 2 with each digit.
func (a address) tuple(hex int) string {
	head := fmt.Sprintf("%d:%d:%d", a.host, a.channel, a.target)
	if a.host == nvmeHost {
		head = fmt.Sprintf("N:%d:%d", a.channel, a.target)
	}
	unit := strconv.FormatUint(a.lun, 10)
	switch {
	case hex > 0 && a.host == nvmeHost && hex == 1:
		unit = fmt.Sprintf("0x%04x", a.lun)
	case hex > 0 && a.host == nvmeHost:
		unit = fmt.Sprintf("0x%08x", a.lun)
	case hex == 1:
		unit = shortLUN(a.lun)
	case hex > 1:
		unit = fmt.Sprintf("0x%016x", wireLUN(a.lun))
	}
	return "[" + head + ":" + unit + "]"
}

// wireLUN returns the number of a logical unit as the bus has it, with the
// first level in the high bits. Linux has the first level in the low bits.
func wireLUN(n uint64) uint64 {
	return n<<48 | n>>16&0xffff<<32 | n>>32&0xffff<<16 | n>>48
}

// shortLUN returns the levels of a logical unit that say something. The two
// high bits of a level tell its form (SAM-5, 4.7). A level that names a bus
// has another level after it. The other forms are the last level, and one of
// them, the extended one, tells its length in the next two bits.
func shortLUN(n uint64) string {
	digits := fmt.Sprintf("%016x", wireLUN(n))
	var b strings.Builder
	b.WriteString("0x")
	for at := 0; at < len(digits); at += 4 {
		if at > 0 {
			b.WriteByte('_')
		}
		level := uint8(n >> (4*at + 8))
		const extended, wellKnown = 3, 0xc1
		size := 4
		if level>>6 == extended && level != wellKnown && level != 0xff {
			size = max(8, 4*int(level>>4&3)+4)
		}
		b.WriteString(digits[at:min(at+size, len(digits))])
		if level>>6 != 0 || level == 0 {
			break
		}
	}
	return b.String()
}

// filter chooses devices. An empty part chooses each.
type filter struct {
	host, channel, target, lun *uint64
}

// readFilter decodes the operands, which are one address with colons or its
// parts.
func readFilter(operands []string) (filter, error) {
	var f filter
	parts := operands
	if len(operands) > 0 {
		s := strings.TrimPrefix(operands[0], "[")
		s, _, _ = strings.Cut(s, "]")
		if strings.Contains(s, ":") || len(operands) == 1 {
			parts = strings.Split(s, ":")
		}
	}
	to := []**uint64{&f.host, &f.channel, &f.target, &f.lun}
	if len(parts) > len(to) {
		return f, errors.New("an address has four parts at most")
	}
	for i, s := range parts {
		if i == 0 {
			s = strings.TrimPrefix(s, "host")
			if strings.HasPrefix(s, "N") {
				n := uint64(nvmeHost)
				f.host = &n
				continue
			}
		}
		if s == "" || strings.ContainsRune("-*?", rune(s[0])) {
			continue
		}
		n, ok := leadingNumber(s)
		if !ok {
			return f, fmt.Errorf("%q is not a number", s)
		}
		*to[i] = &n
	}
	return f, nil
}

// leadingNumber returns the number that s starts with, in base 16 after 0x.
func leadingNumber(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	base, digits := 10, "0123456789"
	if len(s) > 1 && s[0] == '0' && s[1]|0x20 == 'x' {
		s, base, digits = s[2:], 16, "0123456789abcdefABCDEF"
	}
	end := 0
	for end < len(s) && strings.IndexByte(digits, s[end]) >= 0 {
		end++
	}
	n, err := strconv.ParseUint(s[:end], base, 64)
	return n, err == nil
}

// keep reports whether the filter chooses the address a.
func (f filter) keep(a address) bool {
	is := func(want *uint64, n uint64) bool { return want == nil || *want == n }
	return is(f.host, uint64(a.host)) && is(f.channel, uint64(a.channel)) && is(f.target, uint64(a.target)) && is(f.lun, a.lun)
}
