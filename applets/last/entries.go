package last

import (
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/utmp"
)

// maxEntries bounds the entries of a system that a run keeps.
const maxEntries = 1 << 20

// entries is the log of a system that gives its logins through a call, as
// macOS does. The end of the output needs the oldest one, so it keeps them.
type entries struct {
	recs []utmp.Record
	next int
}

// newEntries reads the entries of the part h.
func newEntries(h applet.Logins) (*entries, error) {
	e := &entries{}
	err := h.EachLogin(func(l applet.Login) bool {
		e.recs = append(e.recs, record(l))
		return len(e.recs) < maxEntries
	})
	return e, err
}

// record returns the entry l as a record of Linux.
func record(l applet.Login) utmp.Record {
	r := utmp.Record{User: l.User, Line: l.Line, Host: l.Host, PID: l.PID, Sec: l.Time.Unix()}
	r.Addr = utmp.AddrOf(l.Host)
	switch l.Kind {
	case applet.LoginStart:
		r.Type = utmp.UserProcess
	case applet.LoginEnd:
		r.Type = utmp.DeadProcess
	case applet.LoginBoot:
		r.Type, r.User, r.Line = utmp.BootTime, "reboot", "~"
	case applet.LoginShutdown:
		r.Type, r.User, r.Line = utmp.RunLevel, "shutdown", "~"
	case applet.LoginOldTime:
		r.Type, r.User, r.Line = utmp.OldTime, "date", "|"
	case applet.LoginNewTime:
		r.Type, r.User, r.Line = utmp.NewTime, "date", "{"
	default:
		return utmp.Record{Sec: r.Sec}
	}
	return r
}

// Prev returns the next record.
func (e *entries) Prev() (utmp.Record, bool, error) {
	if e.next == len(e.recs) {
		return utmp.Record{}, false, nil
	}
	e.next++
	return e.recs[e.next-1], true, nil
}

// First returns the time of the oldest entry.
func (e *entries) First() time.Time {
	if len(e.recs) == 0 {
		return time.Time{}
	}
	return e.recs[len(e.recs)-1].Time()
}

// Close does nothing.
func (e *entries) Close() error { return nil }
