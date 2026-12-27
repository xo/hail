package interp

// This file follows ulimit.rs of brush-builtins: ulimit, which shows and
// sets the limits of resources.
//
// A limit belongs to the whole process, so hail does not change its own
// (D7). A limit that ulimit sets is a field of the shell state, which
// ulimit shows and a subshell copies. A child of the shell starts through
// a copy of hail, which sets the limits and then runs the child (D6,
// proc.Attr.Limits). The shell itself and its subshells keep the limits
// of hail.

import (
	"math"
	"strconv"
	"strings"
	"syscall"
)

// ulimitUsage is the usage of ulimit.
const ulimitUsage = "ulimit [-SHabcdefiklmnpqrstuvxPRT] [limit]"

// rlimit is a soft and a hard limit. infinity is no limit.
type rlimit struct {
	soft, hard uint64
}

// infinity is a limit that is no limit, as RLIM_INFINITY.
const infinity = math.MaxUint64

// resource is a resource that ulimit shows: its option, its name, its
// unit, and the number of the system for it, or -1 for one that the system
// reports another way.
type resource struct {
	opt   byte
	desc  string
	units string
	scale uint64
	num   int
}

// findResource returns the resource of the option c.
func findResource(c byte) (resource, bool) {
	for _, r := range resources() {
		if r.opt == c {
			return r, true
		}
	}
	return resource{}, false
}

// unit returns the number of bytes, or of another unit of the system, that 1
// stands for in ulimit for the resource r. A block of -c and -f has 512 bytes
// in the mode of POSIX and 1024 bytes in the mode of bash.
func (s *Shell) unit(r resource) uint64 {
	if r.units == "blocks" && !s.opts.on("posix") {
		return 1024
	}
	return r.scale
}

// limitOf returns the limit of the resource r: the one that ulimit set,
// or the one of the process.
func (s *Shell) limitOf(r resource) (rlimit, error) {
	if l, ok := s.limits[r.opt]; ok {
		return l, nil
	}
	if r.num < 0 {
		// The size of a pipe, in blocks of 512 bytes.
		return rlimit{soft: pipeBlocks, hard: pipeBlocks}, nil
	}
	return getLimit(r.num)
}

// limitAction is one resource of a call of ulimit, with the value to set,
// or none to show the limit.
type limitAction struct {
	r        resource
	value    string
	hasValue bool
}

// builtinUlimit is ulimit.
func builtinUlimit(s *Shell, args []string) (int, error) {
	soft, hard, all := false, false, false
	var actions []limitAction
	rest := args[1:]
words:
	for len(rest) > 0 {
		a := rest[0]
		if a == "--" {
			rest = rest[1:]
			if n := len(actions); n > 0 && !actions[n-1].hasValue && len(rest) > 0 {
				// The value of the last option can follow "--".
				actions[n-1].value, actions[n-1].hasValue = rest[0], true
				rest = rest[1:]
			}
			break
		}
		if len(a) < 2 || a[0] != '-' {
			break
		}
		rest = rest[1:]
		for i := 1; i < len(a); i++ {
			c := a[i]
			switch c {
			case 'S':
				soft = true
				continue
			case 'H':
				hard = true
				continue
			case 'a':
				all = true
				continue
			}
			r, ok := findResource(c)
			if !ok {
				return s.usageError("ulimit", "-"+string(c), ulimitUsage), nil
			}
			act := limitAction{r: r}
			switch {
			case i+1 < len(a):
				act.value, act.hasValue = a[i+1:], true
				actions = append(actions, act)
				continue words
			case len(rest) > 0 && (rest[0] == "" || rest[0][0] != '-'):
				act.value, act.hasValue = rest[0], true
				rest = rest[1:]
			}
			actions = append(actions, act)
		}
	}
	if all {
		return s.printLimits(resources(), soft || !hard)
	}
	if len(actions) == 0 {
		r, _ := findResource('f')
		act := limitAction{r: r}
		if len(rest) > 0 {
			act.value, act.hasValue = rest[0], true
		}
		actions = append(actions, act)
	}
	status := 0
	var b strings.Builder
	for _, act := range actions {
		if !act.hasValue {
			l, err := s.limitOf(act.r)
			if err != nil {
				s.errorf("ulimit: %s: cannot get limit: %s", act.r.desc, errText(err))
				status = 1
				continue
			}
			b.WriteString(limitLine(act.r, l, s.unit(act.r), soft || !hard, len(actions) > 1))
			continue
		}
		if st := s.setLimit(act, soft, hard); st != 0 {
			status = st
			break
		}
	}
	if st, err := s.writeOut("ulimit", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// setLimit sets the limit of a resource, the soft one with soft, the hard
// one with hard, and both with neither. It returns 1 after an error.
func (s *Shell) setLimit(act limitAction, soft, hard bool) int {
	cur, err := s.limitOf(act.r)
	if err != nil {
		s.errorf("ulimit: %s: cannot get limit: %s", act.r.desc, errText(err))
		return 1
	}
	var v uint64
	switch act.value {
	case "unlimited":
		v = infinity
	case "soft":
		v = cur.soft
	case "hard":
		v = cur.hard
	default:
		n, err := strconv.ParseUint(act.value, 10, 64)
		if err != nil && !digits(act.value) || act.value == "" {
			s.errorf("ulimit: %s: invalid number", act.value)
			return 1
		}
		unit := s.unit(act.r)
		if err != nil || unit > 1 && n > math.MaxInt64/unit {
			s.errorf("ulimit: %s: limit out of range", act.value)
			return 1
		}
		v = n * unit
	}
	if !soft && !hard {
		soft, hard = true, true
	}
	next := cur
	if soft {
		next.soft = v
	}
	if hard {
		next.hard = v
	}
	var errno error
	switch {
	case act.r.num < 0:
		errno = syscall.EINVAL
	case next.hard > cur.hard && !isRoot():
		errno = syscall.EPERM
	case next.soft > next.hard:
		errno = syscall.EINVAL
	}
	if errno != nil {
		s.errorf("ulimit: %s: cannot modify limit: %s", act.r.desc, errText(errno))
		return 1
	}
	if s.limits == nil {
		s.limits = make(map[byte]rlimit)
	}
	s.limits[act.r.opt] = next
	return 0
}

// printLimits prints the limits of the resources, each on a line with its
// name, as ulimit -a does.
func (s *Shell) printLimits(rs []resource, soft bool) (int, error) {
	var b strings.Builder
	for _, r := range rs {
		l, err := s.limitOf(r)
		if err != nil {
			continue
		}
		b.WriteString(limitLine(r, l, s.unit(r), soft, true))
	}
	return s.writeOut("ulimit", b.String())
}

// limitLine returns the line of ulimit for the limit l of r: the soft
// limit, or the hard one, as a count of unit, after its name with labels.
func limitLine(r resource, l rlimit, unit uint64, soft, labels bool) string {
	v := l.hard
	if soft {
		v = l.soft
	}
	value := "unlimited"
	if v != infinity {
		value = strconv.FormatUint(v/unit, 10)
	}
	if !labels {
		return value + "\n"
	}
	option := "(-" + string(r.opt) + ") "
	if r.units != "" {
		option = "(" + r.units + ", -" + string(r.opt) + ") "
	}
	desc := r.desc
	if len(desc) < 20 {
		desc += strings.Repeat(" ", 20-len(desc))
	}
	if len(option) < 20 {
		option = strings.Repeat(" ", 20-len(option)) + option
	}
	return desc + " " + option + value + "\n"
}
