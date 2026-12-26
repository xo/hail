package lspci

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// The bounds of a file of -F.
const (
	maxDump    = 256 << 20
	maxDevices = 1 << 16
)

// dumpSource gives the devices of a file that lspci -x wrote.
type dumpSource struct {
	inv  *applet.Invocation
	name string
}

// devices reads the file.
func (s dumpSource) devices(int, func(*device) bool) ([]*device, error) {
	if s.name == "" {
		return nil, errors.New("dump: File name not given.")
	}
	f, err := s.inv.Open(s.name)
	if err != nil {
		return nil, fmt.Errorf("dump: Cannot open %s: %s", s.name, reason(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxDump))
	if err != nil {
		return nil, fmt.Errorf("dump: Cannot read %s: %s", s.name, reason(err))
	}
	return parseDump(string(b))
}

// reason returns the text of an error without the name of the file.
func reason(err error) string {
	var p *fs.PathError
	if errors.As(err, &p) {
		err = p.Err
	}
	return applet.ErrorText(err)
}

// parseDump reads the text of a dump. A line with the address of a device
// starts it, lines such as "10: 00 01 02" hold its bytes, and an empty line
// ends it. Each other line is a line of -v, and does not count.
func parseDump(text string) ([]*device, error) {
	type entry struct {
		addr address
		conf config
	}
	var list []*entry
	var last *entry
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		word, rest, spaced := strings.Cut(line, " ")
		if a, ok := parseAddress(word); ok && spaced {
			if len(list) == maxDevices {
				return nil, errors.New("dump: Too many devices")
			}
			last = &entry{addr: a}
			list = append(list, last)
			continue
		}
		if word == "" && !spaced {
			last = nil
			continue
		}
		at, ok := dumpPlace(word)
		if !ok || !spaced || last == nil {
			continue
		}
		for _, digits := range strings.Fields(rest) {
			v, err := strconv.ParseUint(digits, 16, 8)
			if err != nil {
				return nil, errors.New("dump: Malformed line")
			}
			if at >= extendedSize {
				return nil, fmt.Errorf("dump: At most %d bytes of config space are supported", extendedSize)
			}
			// The bytes that the file leaves out read as 0xff, as on a bus
			// where nobody answers.
			for len(last.conf) <= at {
				last.conf = append(last.conf, 0xff)
			}
			last.conf[at] = byte(v)
			at++
		}
	}
	devs := make([]*device, 0, len(list))
	for _, e := range list {
		short := len(e.conf) < headerSize
		for len(e.conf) < headerSize {
			e.conf = append(e.conf, 0xff)
		}
		d := newDevice(e.addr, e.conf)
		d.unreadable = short
		devs = append(devs, d)
	}
	return devs, nil
}

// dumpPlace reads the place at the start of a line of a dump, such as "1f0:".
func dumpPlace(word string) (int, bool) {
	digits, ok := strings.CutSuffix(word, ":")
	if !ok || len(digits) < 2 || len(digits) > 4 {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 16, 16)
	return int(n), err == nil
}
