package proc

// This file holds the maps of the IDs of a user namespace that os/exec
// cannot write. A user that is not root can write a map of one ID only. The
// programs newuidmap and newgidmap of the host write a longer one, from
// outside the namespace, for a process that exists and waits.
//
// A build by TinyGo waits between the fork and execve. A build by Go waits
// in the starter: hail starts the starter in the new user namespace, and
// writes waitPrefix, the start of the request. The starter checks its
// parent and answers with starterReady. hail then gives the namespace its
// maps, and writes the rest of the request. When a map fails, or when hail
// ends, the request ends early, and the starter ends with it.

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// waitPrefix is the first element of the request of a starter that waits
// for its maps. The starter answers it with the code starterReady on its
// pipe of errors.
const (
	waitPrefix   = "nswait\x00"
	starterReady = 'w'
)

// OuterMaps says how hail gives a new user namespace of [Namespaces] its
// maps, from outside, while the child waits. The child goes on when every
// map is there. When a step fails, no program runs and no process stays.
type OuterMaps struct {
	// UIDHelper and GIDHelper are the paths of newuidmap and newgidmap,
	// which write UIDMap and GIDMap. hail writes a map without a helper
	// itself. A helper gets the environment, the directory and the
	// descriptors 0, 1 and 2 of the child.
	UIDHelper, GIDHelper string
	// DenySetgroups denies setgroups(2) in the namespace before hail
	// writes GIDMap, or without a GIDMap.
	DenySetgroups bool
	// Cancel ends the wait for a helper when it closes. Start then ends
	// the helper and fails with [ErrMapsCanceled].
	Cancel <-chan struct{}
	// Mapped is called, when it is not nil, after the last map is there
	// and before the child goes on.
	Mapped func()
}

// needsWait reports whether the maps of ns need a child that waits. Without
// a helper, os/exec can write the same maps, as root does, but it denies
// setgroups(2) only with a GIDMap.
func (o *OuterMaps) needsWait(ns *Namespaces) bool {
	return o.UIDHelper != "" || o.GIDHelper != "" || o.DenySetgroups && len(ns.GIDMap) == 0
}

// ErrMapsCanceled is the error of [Start] after the end of
// [OuterMaps.Cancel].
var ErrMapsCanceled = errors.New("the wait for the maps of the user namespace ended")

// errNoMaps is the error of a starter whose user namespace got no maps.
var errNoMaps = errors.New("starter: no maps for the user namespace")

// HelperError is the error of a helper of [OuterMaps], inside an [NSError]
// of the step NSMaps.
type HelperError struct {
	// Path is the path of the helper.
	Path string
	// Err is the error of its start, or nil when it ran.
	Err error
	// Status is how the helper ended.
	Status Status
}

func (e *HelperError) Error() string {
	if e.Err != nil {
		return "running " + e.Path + ": " + e.Err.Error()
	}
	return e.Path + ": " + e.Status.String()
}

func (e *HelperError) Unwrap() error {
	return e.Err
}

// TimeOffset is the offset of a clock of a new time namespace.
type TimeOffset struct {
	// Clock is "monotonic" or "boottime".
	Clock string
	// Seconds is the offset.
	Seconds int64
}

// text writes o as a request of a starter holds it.
func (o TimeOffset) text() string {
	return o.Clock + ":" + strconv.FormatInt(o.Seconds, 10)
}

// parseTimeOffset reads the offset of a request of a starter.
func parseTimeOffset(s string) (TimeOffset, error) {
	clock, value, _ := strings.Cut(s, ":")
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || clock != "monotonic" && clock != "boottime" {
		return TimeOffset{}, fmt.Errorf("starter: bad offset of a clock %q", s)
	}
	return TimeOffset{Clock: clock, Seconds: n}, nil
}

// timeOffsetsText writes offs as /proc/PID/timens_offsets takes them.
func timeOffsetsText(offs []TimeOffset) []byte {
	var b []byte
	for _, o := range offs {
		b = fmt.Appendf(b, "%s %d 0\n", o.Clock, o.Seconds)
	}
	return b
}

// helperArgs returns the arguments of the helper at path for the map m of
// the process pid.
func helperArgs(path string, pid int, m []IDMap) []string {
	name := path[strings.LastIndexByte(path, '/')+1:]
	args := []string{name, strconv.Itoa(pid)}
	for _, r := range m {
		for _, n := range []int{r.Inner, r.Outer, r.Count} {
			// An int of 32 bits holds a large ID as a negative number.
			args = append(args, strconv.FormatUint(uint64(uint32(n)), 10))
		}
	}
	return args
}

// outerMaps gives the starter pid of attr its maps, after the starter
// checked its parent. reqW is the pipe of its request, and errR its pipe of
// errors.
func outerMaps(pid int, attr *Attr, reqW, errR *os.File) error {
	if _, err := reqW.WriteString(waitPrefix); err != nil {
		return errors.New("the copy of hail that starts the child failed")
	}
	var msg [starterMsg]byte
	if n, _ := readAll(errR, msg[:]); n < starterMsg || msg[0] != starterReady {
		return errors.New("the copy of hail that starts the child failed")
	}
	return giveMaps(pid, attr)
}
