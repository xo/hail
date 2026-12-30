package interp

// This file follows src/wellknownvars.rs of brush-core: the variables
// whose value the shell computes each time a script reads them, such as
// RANDOM and SECONDS, and the variables that describe the system, such as
// HOSTTYPE and UID.

import (
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xo/hail/expand"
)

// dynamicVar names how the shell computes the value of a variable.
type dynamicVar int

// The variables whose value the shell computes.
const (
	dynNone dynamicVar = iota
	dynRandom
	dynSRandom
	dynSeconds
	dynEpochSeconds
	dynEpochRealtime
	dynBashPid
	dynArgv0
	dynMonoSeconds
	dynAliases
	dynCmds
	dynHistCmd
	dynShellOpts
	dynBashOpts
	dynDirStack
)

// randState holds the generator of $RANDOM, as bash makes it: the minimal
// standard generator of Park and Miller.
type randState struct {
	seed uint32
	last int
	// reseed is true in a subshell that has not read $RANDOM yet. bash
	// seeds the generator again in a subshell, so that a subshell gives
	// other numbers than its parent.
	reseed bool
}

// next returns the next value of $RANDOM, from 0 to 32767. It never gives
// the same value twice in a row, as in bash.
func (r *randState) next() int {
	for {
		r.seed = intrand32(r.seed)
		v := int((r.seed>>16)^(r.seed&0xffff)) & 0x7fff
		if v != r.last {
			r.last = v
			return v
		}
	}
}

// intrand32 is one step of the minimal standard generator, x = 16807 * x
// mod (2^31 - 1), computed in parts so that no step overflows.
func intrand32(last uint32) uint32 {
	if last == 0 {
		last = 123459876
	}
	h := int64(last) / 127773
	l := int64(last) - 127773*h
	t := 16807*l - 2836*h
	if t < 0 {
		t += 0x7fffffff
	}
	return uint32(t)
}

// seedRandom seeds the generator of $RANDOM from the clock and the process
// ID, as bash does when it starts.
func (s *Shell) seedRandom() {
	now := time.Now()
	s.random.seed = uint32(now.Unix()) ^ uint32(now.Nanosecond()/1000) ^ uint32(s.pid)
	s.random.last = 0
}

// initDynamicVars declares the variables of the shell that the shell
// computes, and those that describe the system.
func (s *Shell) initDynamicVars() {
	s.started = time.Now()
	s.seedRandom()
	if v, ok := s.vars.get("BASH_ARGV0"); ok {
		// bash assigns BASH_ARGV0 from the environment as any other
		// variable, and the assignment sets $0.
		s.name = v
	}
	for _, d := range []struct {
		name    string
		kind    dynamicVar
		integer bool
	}{
		{"RANDOM", dynRandom, true},
		{"SRANDOM", dynSRandom, true},
		// SECONDS becomes an integer when the shell first computes it
		// or a script assigns it, as in bash.
		{"SECONDS", dynSeconds, false},
		{"EPOCHSECONDS", dynEpochSeconds, false},
		{"EPOCHREALTIME", dynEpochRealtime, false},
		{"BASHPID", dynBashPid, true},
		{"BASH_ARGV0", dynArgv0, false},
		{"BASH_MONOSECONDS", dynMonoSeconds, false},
		{"HISTCMD", dynHistCmd, true},
	} {
		old := s.vars.scopes[0].vars[d.name]
		v := &variable{dynamic: d.kind, integer: d.integer, set: true, unseen: old == nil}
		s.vars.scopes[0].vars[d.name] = v
	}
	for name, kind := range map[string]dynamicVar{"SHELLOPTS": dynShellOpts, "BASHOPTS": dynBashOpts} {
		// bash keeps these readonly, and gives them the options that
		// are on each time a script reads them. One that came from the
		// environment stays exported.
		old := s.vars.scopes[0].vars[name]
		v := &variable{dynamic: kind, set: true, readonly: true}
		v.exported = old != nil && old.exported
		s.vars.scopes[0].vars[name] = v
	}
	if v := s.vars.scopes[0].vars["PPID"]; v != nil {
		// PPID is a readonly integer, as in bash.
		v.integer, v.readonly = true, true
	}
	for name, kind := range map[string]dynamicVar{"BASH_ALIASES": dynAliases, "BASH_CMDS": dynCmds} {
		v := &variable{dynamic: kind}
		v.makeAssoc()
		v.set = true
		s.vars.scopes[0].vars[name] = v
	}
	if _, ok := s.vars.get("SHELL"); !ok {
		if ids, ok := s.ids(); ok {
			if sh, ok := s.passwdField("", strconv.Itoa(ids.UID), 6); ok {
				s.setVar("SHELL", sh)
			}
		}
	}
	// With hostcomplete on, as it starts, bash breaks words at "@" too.
	_, inherited := s.vars.scopes[0].vars["COMP_WORDBREAKS"]
	s.setVar("COMP_WORDBREAKS", " \t\n\"'@><=;|&(:")
	if v := s.vars.scopes[0].vars["COMP_WORDBREAKS"]; v != nil && !inherited {
		v.unseen = true
	}
	s.setSpecialArray("DIRSTACK", []string{s.dir}, true)
	s.vars.scopes[0].vars["DIRSTACK"].dynamic = dynDirStack
	host := s.hostName()
	for name, value := range map[string]string{
		"HOSTTYPE": hostType(),
		"OSTYPE":   osType(),
		"MACHTYPE": machType(),
		"HOSTNAME": host,
	} {
		if _, ok := s.vars.scopes[0].vars[name]; !ok && value != "" {
			s.setVar(name, value)
		}
	}
	ids, known := s.ids()
	for name, id := range map[string]int{"UID": ids.UID, "EUID": ids.EUID} {
		if !known || id < 0 {
			continue
		}
		v := s.vars.declare(name)
		v.value, v.set, v.integer, v.readonly = strconv.Itoa(id), true, true, true
	}
}

// refresh computes the value of a variable that the shell computes, before
// a script reads it.
func (s *Shell) refresh(v *variable) {
	if v == nil || v.dynamic == dynNone {
		return
	}
	switch v.dynamic {
	case dynAliases, dynCmds:
		if v.kind != expand.Associative {
			return
		}
		// bash copies its table of aliases or of commands, bucket by
		// bucket, into a table of the same size.
		if v.dynamic == dynAliases {
			v.assoc = newAssocArraySize(aliasBuckets)
			for _, name := range tableOrder(slices.Collect(maps.Keys(s.aliases)), aliasBuckets) {
				v.assoc.set(name, s.aliases[name])
			}
		} else {
			v.assoc = newAssocArraySize(hashBuckets)
			for _, name := range tableOrder(slices.Collect(maps.Keys(s.hash)), hashBuckets) {
				v.assoc.set(name, s.hash[name].path)
			}
		}
		return
	}
	if v.kind != expand.Scalar {
		return
	}
	switch v.dynamic {
	case dynShellOpts:
		v.value = s.opts.shellopts()
	case dynBashOpts:
		v.value = s.opts.bashopts()
	case dynArgv0:
		v.value, _ = s.Param("0")
	case dynMonoSeconds:
		v.value = strconv.FormatInt(monoSeconds(), 10)
	case dynRandom:
		if s.random.reseed {
			s.random.reseed = false
			s.seedRandom()
		}
		v.value = strconv.Itoa(s.random.next())
	case dynSRandom:
		v.value = strconv.FormatUint(uint64(rand.Uint32()), 10)
	case dynSeconds:
		// bash makes SECONDS an integer when it first computes it.
		v.value = strconv.FormatInt(s.secondsBase+int64(time.Since(s.started)/time.Second), 10)
		v.integer = true
	case dynEpochSeconds:
		v.value = strconv.FormatInt(time.Now().Unix(), 10)
	case dynEpochRealtime:
		now := time.Now()
		v.value = strconv.FormatInt(now.Unix(), 10) + s.numberLocale().Decimal() + leftPad(strconv.Itoa(now.Nanosecond()/1000), 6)
	case dynBashPid:
		v.value = strconv.Itoa(s.bashPid)
	case dynHistCmd:
		v.value = strconv.Itoa(s.histCmd())
	}
	v.set = true
}

// assigned runs the effect of an assignment to a variable that the shell
// computes: a value of RANDOM seeds its generator, a value of SECONDS
// counts on from that value, and a value of BASH_ARGV0 sets $0.
func (s *Shell) assigned(v *variable) {
	switch v.dynamic {
	case dynRandom:
		n, _ := strconv.ParseUint(strings.TrimSpace(v.value), 10, 64)
		s.random.seed, s.random.last, s.random.reseed = uint32(n), 0, false
	case dynSeconds:
		n, _ := strconv.ParseInt(strings.TrimSpace(v.value), 10, 64)
		s.secondsBase, s.started = n, time.Now()
		v.integer = true
	case dynArgv0:
		// An assignment to BASH_ARGV0 sets $0, as in bash.
		s.argv0, s.argv0Set = v.value, true
	}
}

// leftPad pads s with zeros on the left to the width n.
func leftPad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

// newPids gives the made-up process IDs of subshells, for $BASHPID and $!.
// A subshell runs in the process of hail, so it has no process ID of its
// own (D6). Every copy of one shell shares the counter.
type newPids struct {
	n atomic.Int64
}

// pidBase is the first made-up process ID. No system gives a process an
// ID as high as this: Linux stays below 2^22, and macOS and the BSDs below
// 100000. So kill cannot send a signal to a real process by mistake when
// a script gives it a made-up process ID.
const pidBase = 1 << 22

// next returns a process ID for a new subshell.
func (p *newPids) next() int {
	return pidBase + int(p.n.Add(1))
}

// hostType returns the type of the processor, as $HOSTTYPE gives it.
func hostType() string {
	arch, _, _ := strings.Cut(machType(), "-")
	return arch
}

// osType returns the system, as $OSTYPE gives it.
func osType() string {
	switch runtime.GOOS {
	case "linux":
		return "linux-gnu"
	case "darwin":
		return "darwin"
	case "windows":
		return "msys"
	}
	return runtime.GOOS
}
