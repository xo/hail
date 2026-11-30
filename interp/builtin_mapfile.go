package interp

// This file follows mapfile.rs of brush-builtins: mapfile and readarray,
// which read lines into the elements of an indexed array.

import (
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
)

// mapfileUsage is the usage of mapfile.
const mapfileUsage = "mapfile [-d delim] [-n count] [-O origin] [-s count] [-t] [-u fd] [-C callback] [-c quantum] [array]"

// builtinMapfile is mapfile and readarray.
func builtinMapfile(s *Shell, args []string) (int, error) {
	name := args[0]
	items, rest, oe := parseOpts(args[1:], "d:n:O:s:tu:C:c:")
	if oe != nil {
		return s.optFailed(name, oe, mapfileUsage), nil
	}
	delim := byte('\n')
	count, origin, skip, quantum := int64(0), int64(0), int64(0), int64(5000)
	trim, hasOrigin, fd, callback := false, false, 0, ""
	number := func(arg, what string) (int64, bool) {
		n, ok := parseNumber(arg)
		if !ok || n < 0 || n > math.MaxUint32 {
			s.errorf("%s: %s: %s", name, arg, what)
			return 0, false
		}
		return n, true
	}
	for _, it := range items {
		var ok bool
		switch it.c {
		case 'd':
			delim = 0
			if it.arg != "" {
				delim = it.arg[0]
			}
			ok = true
		case 'n':
			count, ok = number(it.arg, "invalid line count")
		case 'O':
			origin, ok = number(it.arg, "invalid array origin")
			hasOrigin = true
		case 's':
			skip, ok = number(it.arg, "invalid line count")
		case 't':
			trim, ok = true, true
		case 'u':
			var n int64
			if n, ok = parseNumber(it.arg); !ok || n < 0 || n > math.MaxInt32 {
				s.errorf("%s: %s: invalid file descriptor specification", name, it.arg)
				return 1, nil
			}
			fd = int(n)
			if s.files.get(fd) == nil {
				s.errorf("%s: %d: invalid file descriptor: Bad file descriptor", name, fd)
				return 1, nil
			}
		case 'C':
			callback, ok = it.arg, true
		case 'c':
			quantum, ok = parseNumber(it.arg)
			if !ok || quantum <= 0 || quantum > math.MaxUint32 {
				s.errorf("%s: %s: invalid callback quantum", name, it.arg)
				return 1, nil
			}
		}
		if !ok {
			return 1, nil
		}
	}
	array := "MAPFILE"
	if len(rest) > 0 {
		array = rest[0]
	}
	if array == "" {
		s.errorf("%s: empty array variable name", name)
		return 2, nil
	}
	if !validName(array) {
		s.errorf("%s: `%s': not a valid identifier", name, array)
		return 1, nil
	}
	in, err := s.files.reader(fd)
	if err != nil {
		s.errorf("%s: %d: invalid file descriptor: Bad file descriptor", name, fd)
		return 1, nil
	}
	if !s.arrayRef(array) {
		return 1, nil
	}
	v := s.vars.declare(array)
	if v.readonly {
		s.errorf("%s: readonly variable", array)
		return 1, nil
	}
	if v.kind == expand.Associative {
		s.errorf("%s: %s: not an indexed array", name, array)
		return 1, nil
	}
	v.makeIndexed()
	if !hasOrigin {
		v.clear()
	}
	v.set = true
	r := &byteReader{r: in, f: s.files.get(fd).f}
	defer r.watchSignals(s)()
	// bash keeps the index in an unsigned int of 32 bits, so an index past
	// 4294967295 wraps to 0.
	index, lines := uint32(origin), int64(0)
	for count == 0 || lines < count {
		line, ok := readLine(r, delim)
		if !ok {
			break
		}
		if skip > 0 {
			skip--
			continue
		}
		if trim && len(line) > 0 && line[len(line)-1] == delim {
			line = line[:len(line)-1]
		}
		// bash keeps the line as a string of C, which ends at the first
		// NUL, as the one of mapfile -d ''.
		if i := strings.IndexByte(line, 0); i >= 0 {
			line = line[:i]
		}
		if callback != "" && (lines+1)%quantum == 0 {
			cmd := callback + " " + strconv.FormatUint(uint64(index), 10) + " " + singleQuote(line)
			if _, err := s.evalString(cmd); err != nil {
				return 1, err
			}
		}
		v.idx.set(int64(index), line)
		index++
		lines++
	}
	if r.err != nil {
		return 1, r.err
	}
	return r.status, nil
}

// readLine reads up to and with the delimiter, and returns false when no
// byte remains.
func readLine(r *byteReader, delim byte) (string, bool) {
	var b []byte
	for {
		c, ok := r.readByte()
		if !ok {
			return string(b), len(b) > 0
		}
		b = append(b, c)
		if c == delim {
			return string(b), true
		}
	}
}
