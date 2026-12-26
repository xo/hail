package interp

import (
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/expand"
)

// zoneCache holds the time zone of the variables TZ and TZDIR, so that a
// loop of printf reads its file once.
type zoneCache struct {
	tz, dir string
	set     bool
	loc     *time.Location
}

// location returns the time zone of the shell, as an applet finds its own
// ([applet.Invocation.LoadZone]): the one that $TZ names, or that of the
// system. Only an exported TZ counts, as in bash, where the C library reads
// TZ from the environment.
func (s *Shell) location() *time.Location {
	c := zoneCache{}
	c.tz, c.set = s.exportedScalar("TZ")
	c.dir, _ = s.exportedScalar("TZDIR")
	if s.zone.loc != nil && s.zone.tz == c.tz && s.zone.set == c.set && s.zone.dir == c.dir {
		return s.zone.loc
	}
	inv := &applet.Invocation{FS: s.ns, Dir: "/", Env: applet.Environ{"TZDIR=" + c.dir}, Host: s.appletHost()}
	c.loc = inv.LoadZone(c.tz, c.set)
	s.zone = c
	return c.loc
}

// exportedScalar returns the value of the exported variable name, and
// whether there is one.
func (s *Shell) exportedScalar(name string) (string, bool) {
	v := s.vars.lookup(name)
	if v == nil || !v.exported || v.kind != expand.Scalar {
		return "", false
	}
	return v.scalar()
}
