package unshare

// This file holds the maps of ranges of IDs: --map-users, --map-groups,
// --map-auto and --map-subids.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
)

// idRange maps count IDs from outer, outside the user namespace, to inner,
// inside it. Its arithmetic wraps at 2^32, as that of unshare does.
type idRange struct {
	inner, outer, count uint32
	// auto is true for a range of auto, which keeps its count when it
	// makes room for the ID of --map-user or --map-group.
	auto bool
}

// idRanges holds the ranges of the user IDs or of the group IDs.
type idRanges struct {
	// given is true after an option, even when its ranges are empty.
	given  bool
	ranges []idRange
}

// empty reports whether no range holds an ID.
func (rs *idRanges) empty() bool {
	for _, r := range rs.ranges {
		if r.count > 0 {
			return false
		}
	}
	return true
}

// add reads the value v of --map-users, or of --map-groups when isGroup is
// true: a range, auto, subids or all.
func (rs *idRanges) add(inv *applet.Invocation, v string, isGroup bool) error {
	rs.given = true
	switch v {
	case "auto", "subids":
		file := "/etc/subuid"
		if isGroup {
			file = "/etc/subgid"
		}
		start, count, err := firstSubID(inv, file)
		if err != nil {
			return err
		}
		r := idRange{inner: start, outer: start, count: count}
		if v == "auto" {
			r.inner, r.auto = 0, true
		}
		rs.ranges = append(rs.ranges, r)
		return nil
	case "all":
		file := "/proc/self/uid_map"
		if isGroup {
			file = "/proc/self/gid_map"
		}
		all, err := ownIDs(inv, file)
		if err != nil {
			return err
		}
		rs.ranges = append(rs.ranges, all...)
		return nil
	}
	r, ok := parseRange(v)
	if !ok {
		return fmt.Errorf("invalid mapping '%s'", v)
	}
	rs.ranges = append(rs.ranges, r)
	return nil
}

// parseRange reads a range: INNER:OUTER:COUNT, or the old form
// OUTER,INNER,COUNT.
func parseRange(s string) (idRange, bool) {
	sep := ":"
	if !strings.Contains(s, sep) {
		sep = ","
	}
	f := strings.Split(s, sep)
	if len(f) != 3 {
		return idRange{}, false
	}
	var n [3]uint32
	for i, v := range f {
		id, ok := cNumber(v)
		if !ok {
			return idRange{}, false
		}
		n[i] = id
	}
	if sep == "," {
		n[0], n[1] = n[1], n[0]
	}
	return idRange{inner: n[0], outer: n[1], count: n[2]}, true
}

// cNumber reads a decimal number as strtoul of C reads it: after white
// space, with a sign, and with the largest number in place of one that is
// too large. It returns the low 32 bits.
func cNumber(s string) (uint32, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	minus := strings.HasPrefix(s, "-")
	if minus || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return math.MaxUint32, true
	}
	if minus {
		n = -n
	}
	return uint32(n), true
}

// maxIDFile is the most that the applet reads of /etc/subuid, of
// /etc/subgid and of a map.
const maxIDFile = 16 << 20

// scanLines calls fn for each line of the file at path until fn returns
// false.
func scanLines(inv *applet.Invocation, path string, fn func(line string) bool) error {
	fail := func(err error) error {
		return fmt.Errorf("could not open '%s': %s", path, applet.ErrorText(err))
	}
	f, err := inv.Open(path)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(io.LimitReader(f, maxIDFile))
	for {
		line, err := r.ReadString('\n')
		if line != "" && !fn(strings.TrimSuffix(line, "\n")) {
			return nil
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return fail(err)
		}
	}
}

// firstSubID returns the first range of the user in the file at path, which
// is /etc/subuid or /etc/subgid. A line is NAME:START:COUNT, and holds the
// number of the user in place of the name in some files. The groups too
// belong to the user, as newgidmap reads them.
func firstSubID(inv *applet.Invocation, path string) (start, count uint32, err error) {
	var ids applet.IDs
	users := inv.Host.Users
	if users != nil {
		if ids, err = users.IDs(); err != nil {
			return 0, 0, err
		}
	}
	missing := fmt.Errorf("you (user %d) don't exist.", ids.EUID) //nolint:revive,staticcheck // the text of unshare
	if users == nil {
		return 0, 0, missing
	}
	u, err := users.LookupUser("", ids.EUID, true)
	if err != nil {
		return 0, 0, missing
	}
	found := false
	var bad error
	serr := scanLines(inv, path, func(line string) bool {
		f := strings.SplitN(line, ":", 3)
		if len(f) < 3 {
			return true
		}
		if f[0] != u.Name {
			n, err := strconv.ParseUint(f[0], 10, 32)
			if err != nil || n != uint64(uint32(ids.EUID)) {
				return true
			}
		}
		found = true
		for i, to := range []*uint32{&start, &count} {
			n, err := parseID(f[i+1])
			if err != nil {
				bad = fmt.Errorf("failed to parse subid map: '%s'%w", f[i+1], err)
				return false
			}
			*to = uint32(n)
		}
		return false
	})
	switch {
	case serr != nil:
		return 0, 0, serr
	case bad != nil:
		return 0, 0, bad
	case !found:
		return 0, 0, fmt.Errorf("no line matching user %s in %s", u.Name, path)
	}
	return start, count, nil
}

// ownIDs returns a range for each line of the map of the process at path,
// which maps every ID that the process has to itself.
func ownIDs(inv *applet.Invocation, path string) ([]idRange, error) {
	var out []idRange
	err := scanLines(inv, path, func(line string) bool {
		f := strings.Fields(line)
		if len(f) != 3 {
			return true
		}
		inner, ok1 := cNumber(f[0])
		count, ok2 := cNumber(f[2])
		if ok1 && ok2 {
			out = append(out, idRange{inner: inner, outer: inner, count: count})
		}
		return true
	})
	return out, err
}

// idMap returns the map of the ranges rs, after the map single of
// --map-user or --map-group, which is empty or holds one ID. The ranges
// make room for that ID, as those of unshare do: they leave out its number
// inside the namespace and its number outside, and the numbers after it
// move up. A range that makes room loses one ID at its end. unshare also
// takes one ID from a range that ends just before the number, and hail does
// the same.
func (rs *idRanges) idMap(single []proc.IDMap) []proc.IDMap {
	out := single
	inner, outer := uint32(math.MaxUint32), uint32(math.MaxUint32)
	if len(single) > 0 {
		inner, outer = uint32(single[0].Inner), uint32(single[0].Outer)
	}
	for _, r := range rs.ranges {
		if len(single) > 0 && !r.auto && (inner-r.inner <= r.count || outer-r.outer <= r.count) {
			r.count--
		}
		// Each piece ends at the end of the range or before a number that
		// is left out, so there are never more than a few.
		for r.count > 0 {
			if r.inner == inner {
				r.inner++
			}
			if r.outer == outer {
				r.outer++
			}
			n := min(r.count, inner-r.inner, outer-r.outer)
			out = append(out, proc.IDMap{Inner: int(r.inner), Outer: int(r.outer), Count: int(n)})
			r.inner, r.outer, r.count = r.inner+n, r.outer+n, r.count-n
		}
	}
	return out
}

// outerMaps adds the ranges of o to the maps of ns, which hold the IDs of
// --map-user and --map-group, and says how the maps are written. A user
// that is not root needs newuidmap and newgidmap of the host. It returns a
// result when one of them is missing.
func (o *options) outerMaps(inv *applet.Invocation, ns *proc.Namespaces, ids applet.IDs) *applet.Result {
	deny := o.setgroups == "deny" && len(ns.GIDMap) == 0
	if !o.users.given && !o.groups.given && !deny {
		return nil
	}
	outer := &proc.OuterMaps{DenySetgroups: deny}
	for _, m := range []struct {
		rs     *idRanges
		ids    *[]proc.IDMap
		name   string
		helper *string
	}{
		{&o.users, &ns.UIDMap, "newuidmap", &outer.UIDHelper},
		{&o.groups, &ns.GIDMap, "newgidmap", &outer.GIDHelper},
	} {
		if !m.rs.given {
			continue
		}
		*m.ids = m.rs.idMap(*m.ids)
		if len(*m.ids) == 0 || ids.EUID == 0 {
			continue
		}
		path, err := inv.LookPath(m.name)
		if err != nil {
			r := helperFailed(inv, m.name, err)
			return &r
		}
		*m.helper = inv.Abs(path)
	}
	if o.groups.given {
		// Only a map of one group denies setgroups(2).
		ns.Setgroups = true
	} else if len(ns.GIDMap) > 0 {
		outer.DenySetgroups = true
	}
	ns.Outer = outer
	return nil
}

// helperFailed gives the message and the result for newuidmap or newgidmap
// that did not start.
func helperFailed(inv *applet.Invocation, name string, err error) applet.Result {
	inv.Errorf("failed to execute %s: %s", name, applet.ErrorText(err))
	return applet.Exit(wrap.Status(err))
}

// mapsError gives the message and the result for maps that were not
// written. newuidmap and newgidmap write a message of their own, and
// unshare then ends with their status.
func (o *options) mapsError(inv *applet.Invocation, err error) applet.Result {
	var he *proc.HelperError
	var pe *fs.PathError
	switch {
	case errors.As(err, &he):
		name := he.Path[strings.LastIndexByte(he.Path, '/')+1:]
		if he.Err != nil {
			return helperFailed(inv, name, he.Err)
		}
		if he.Status.Exited() {
			return applet.Exit(he.Status.Code)
		}
		inv.Errorf("%s failed: %s", name, he.Status)
	case errors.Is(err, errors.ErrUnsupported) && !o.users.given && !o.groups.given:
		inv.Errorf("--setgroups deny without a map of the group is not supported by this build of unshare")
	case errors.Is(err, errors.ErrUnsupported):
		inv.Errorf("a map that newuidmap or newgidmap writes is not supported by this build of unshare")
	case errors.As(err, &pe):
		inv.Errorf("failed to %s %s: %s", pe.Op, pe.Path, applet.ErrorText(pe.Err))
	default:
		inv.Errorf("cannot write the maps of the user namespace: %s", applet.ErrorText(err))
	}
	return applet.Exit(statusFail)
}

// parseOffset reads the offset of a clock as strtoll of C reads it.
func parseOffset(s string) (int64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(t, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, numError(": Numerical result out of range")
	}
	if err != nil {
		return 0, numError("")
	}
	return n, nil
}

// signals watches the signals of a whole process, in place of what they do
// to it, and returns the context of the run, the signals for the program,
// and a function that ends the watch.
//
// While newuidmap or newgidmap runs, a signal ends the run and leaves no
// process behind. After that, a run without --fork gets the default actions
// back. With --fork, unshare ignores SIGINT and SIGTERM while it waits, or
// sends them on with --forward-signals. In the shell, the shell ends the
// context.
func (o *options) signals(ctx context.Context, inv *applet.Invocation, ns *proc.Namespaces) (context.Context, <-chan syscall.Signal, func()) {
	mapped := make(chan struct{})
	if ns.Outer == nil {
		close(mapped)
	} else {
		ns.Outer.Mapped = sync.OnceFunc(func() { close(mapped) })
		ns.Outer.Cancel = ctx.Done()
	}
	if !inv.Whole || ns.Outer == nil && !o.fork {
		return ctx, nil, func() {}
	}
	both, stopBoth := inv.WatchSignals(inv.Unignored(syscall.SIGINT, syscall.SIGTERM)...)
	ends, stopEnds := (<-chan os.Signal)(nil), func() {}
	if ns.Outer != nil {
		ends, stopEnds = inv.WatchSignals(inv.Unignored(wrap.SIGHUP, syscall.Signal(3))...)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	if ns.Outer != nil {
		ns.Outer.Cancel = ctx.Done()
	}
	send := make(chan syscall.Signal)
	done := make(chan struct{})
	task := applet.Go(func() {
		wait := mapped
		for {
			var sig os.Signal
			select {
			case <-done:
				return
			case <-wait:
				wait = nil
				stopEnds()
				if !o.fork {
					stopBoth()
				}
				continue
			case sig = <-both:
			case sig = <-ends:
			}
			s, ok := sig.(syscall.Signal)
			waits := false
			select {
			case <-mapped:
			default:
				waits = true
			}
			switch {
			case !ok:
			case waits || !o.fork:
				cancel(&applet.SignalCause{Signal: s})
			case o.forward:
				select {
				case send <- s:
				case <-done:
					return
				}
			}
		}
	})
	return ctx, send, func() {
		close(done)
		_ = task.Wait()
		stopBoth()
		stopEnds()
		cancel(nil)
	}
}
