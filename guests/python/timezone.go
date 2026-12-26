//go:build !tinygo && !js && !wasip1

package python

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	python "github.com/goccy/go-python"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/guests/internal/host"
)

// timePrelude is the Python code that gives the module time the time zone of
// hail. The C library of WASI knows UTC only, so that of go-python v0.4.0
// gives UTC for each TZ (W250). It runs before each program, in the namespace
// of prelude, because the interpreter has the module time already.
//
// hail finds the zone, as for its applets, and gives its offset at one time
// with the two changes of the clock around it. The prelude keeps the last few
// of them, so that a loop does not call hail for each time.
const timePrelude = `
import time as _time

_gmtime, _mktime, _strftime, _asctime = _time.gmtime, _time.mktime, _time.strftime, _time.asctime
_struct_time = _time.struct_time
_offsets = []

def _hail_offset(secs):
    """Returns (start, end, offset, isdst, name) of the zone at secs."""
    for o in _offsets:
        if o[0] <= secs < o[1]:
            return o
    start, end, offset, isdst, name = _hail_zone_at(secs).split(" ", 4)
    o = int(start), int(end), int(offset), int(isdst), name
    _offsets.insert(0, o)
    del _offsets[4:]
    return o

def _hail_utc(naive, isdst):
    """Returns the time when a clock shows naive, as mktime of glibc does."""
    offset = _hail_offset(naive)[2]
    o = _hail_offset(naive - offset)
    if o[2] != offset:
        offset, before = o[2], offset
        o = _hail_offset(naive - offset)
        if o[2] != offset:
            # The clock never shows this time.
            return naive - (max if isdst > 0 else min)(offset, before)
    if isdst < 0 or o[3] == (isdst > 0):
        return naive - offset
    # Take the offset of the nearest time with the other isdst.
    secs = naive - offset
    down = up = o
    for _ in range(64):
        near = [(abs(secs - edge), n) for edge, n in ((down[0], down), (up[1], up))
                if -(1 << 62) < edge < 1 << 62]
        if not near:
            break
        if min(near, key=lambda n: n[0])[1] is down and -(1 << 62) < down[0]:
            o = down = _hail_offset(down[0] - 1)
        else:
            o = up = _hail_offset(up[1])
        if o[3] == (isdst > 0):
            return naive - o[2]
    return naive - offset - (3600 if isdst > 0 else -3600)

def localtime(seconds=None, /):
    t = _gmtime(seconds)
    if seconds is None:
        secs = int(_mktime(t))
    else:
        secs = int(seconds // 1)
    o = _hail_offset(secs)
    return _struct_time(_gmtime(secs + o[2])[:8] + (o[3], o[4], o[2]))

def mktime(seconds, /):
    naive = seconds
    if isinstance(seconds, tuple) and len(seconds) >= 9:
        naive = tuple(seconds)[:8] + (-1,)
    return float(_hail_utc(int(_mktime(naive)), seconds[8]))

def strftime(format, time_tuple=None, /):
    t = time_tuple
    if t is None:
        t = localtime()
    elif isinstance(t, tuple) and len(t) >= 9 and getattr(t, "tm_zone", None) is None and t[8] in (0, 1):
        t = _struct_time(tuple(t)[:9] + (_names[t[8]], 0))
    if isinstance(format, str) and "%s" in format:
        # The C library of WASI takes the fields for UTC.
        format = "%%".join(p.replace("%s", "%d" % mktime(t)) for p in format.split("%%"))
    return _strftime(format, t)

def asctime(time_tuple=None, /):
    return _asctime(localtime() if time_tuple is None else time_tuple)

def ctime(seconds=None, /):
    return _asctime(localtime(seconds))

def tzset():
    _hail_set_zone(_hail_zone(os.environ.get("TZ")))

def _hail_set_zone(text):
    global _names
    zone, alt, daylight, std, dst, *names = text.split("\0")
    _names = tuple(names)
    _offsets.clear()
    _time.timezone, _time.altzone, _time.daylight = int(zone), int(alt), int(daylight)
    _time.tzname = (std, dst)

tzset.__doc__ = """tzset()

Initialize, or reinitialize, the local timezone to the value stored in
os.environ['TZ']."""
for _f in (localtime, mktime, strftime, asctime, ctime, tzset):
    _f.__doc__ = getattr(getattr(_time, _f.__name__, _f), "__doc__")
    _f.__module__ = "time"
    setattr(_time, _f.__name__, _f)
_hail_set_zone(_hail_zone_now)
`

// datetimePrelude is the Python code that gives the classes of _datetime the
// time zone of hail. It runs when the program imports the module, with the
// functions of timePrelude in its namespace. The C code of the classes calls
// the C library itself, and the classes refuse a new attribute, so the code
// changes the dictionary behind each class. No code looked up one of the methods
// before that, so no cache of the interpreter holds the old one. The code below
// takes the old ones from the dictionary for the same reason.
const datetimePrelude = `
def _hail_datetime(module):
    import gc
    date, datetime = module.date, module.datetime
    timedelta, timezone = module.timedelta, module.timezone
    epoch, second = datetime(1970, 1, 1), timedelta(seconds=1)
    # An attribute of a class would go into the cache.
    methods = datetime.__dict__
    now_in, fromtimestamp_in = methods["now"], methods["fromtimestamp"]
    timestamp_utc, to_zone = methods["timestamp"], methods["astimezone"]

    def zone(secs):
        """Returns the zone at secs with a fixed offset."""
        o = _hail_offset(secs)
        return timezone(timedelta(seconds=o[2]), o[4])

    def seconds(self, fold):
        """Returns the time of a datetime without a zone (PEP 495)."""
        naive = (datetime.replace(self, tzinfo=None) - epoch) // second
        first, last = (_hail_offset(naive + s)[2] for s in (-86400, 86400))
        times = [naive - o for o in (first, last)]
        shown = [t for t in times if t + _hail_offset(t)[2] == naive]
        if not shown:
            return min(times) if fold else max(times)
        return max(shown) if fold else min(shown)

    def local(cls, utc):
        """Returns the local time of utc, a datetime without a zone."""
        secs = (utc - epoch) // second
        offset = _hail_offset(secs)[2]
        change = offset - _hail_offset(secs - 86400)[2]
        fold = change < 0 and _hail_offset(secs + change)[2] == offset - change
        t = utc + timedelta(seconds=offset)
        args = t.year, t.month, t.day, t.hour, t.minute, t.second, t.microsecond, None
        return cls(*args, fold=1) if fold else cls(*args)

    def now(cls, tz=None):
        if tz is not None:
            return now_in.__get__(None, cls)(tz)
        ns = _time.time_ns()
        return local(cls, epoch + timedelta(seconds=ns // 10**9, microseconds=ns // 1000 % 10**6))

    def fromtimestamp(cls, timestamp, tz=None):
        if tz is not None:
            return fromtimestamp_in.__get__(None, cls)(timestamp, tz)
        return local(cls, datetime.replace(
            fromtimestamp_in.__get__(None, datetime)(timestamp, timezone.utc), tzinfo=None))

    def timestamp(self):
        if self.tzinfo is not None and self.utcoffset() is not None:
            return timestamp_utc(self)
        return seconds(self, self.fold) + self.microsecond / 1e6

    def astimezone(self, tz=None):
        aware = self
        if self.tzinfo is None or self.utcoffset() is None:
            secs, other = (seconds(self, f) for f in (self.fold, 1 - self.fold))
            if secs != other and (other > secs) == bool(self.fold):
                # The clock never shows this time.
                secs = other
            aware = self.replace(tzinfo=zone(secs))
        if tz is None:
            tz = zone((aware - epoch.replace(tzinfo=timezone.utc)) // second)
        return to_zone(aware, tz)

    def date_fromtimestamp(cls, timestamp, /):
        return cls(*localtime(timestamp)[:3])

    def today(cls):
        return cls.fromtimestamp(_time.time())

    date_fromtimestamp.__name__ = "fromtimestamp"
    for cls, functions in ((datetime, (now, fromtimestamp, timestamp, astimezone)),
                           (date, (date_fromtimestamp, today))):
        methods = gc.get_referents(cls.__dict__)[0]
        for f in functions:
            old = methods[f.__name__]
            f.__doc__, f.__module__ = old.__doc__, None
            f.__qualname__ = cls.__name__ + "." + f.__name__
            methods[f.__name__] = f if f in (timestamp, astimezone) else classmethod(f)
`

// zone gives the interpreter the time zone of the invocation. The program can
// call it from more than one goroutine.
type zone struct {
	inv *applet.Invocation

	mu  sync.Mutex
	loc *time.Location
}

// newZone returns the zone of TZ, or of the system.
func newZone(inv *applet.Invocation) *zone {
	return &zone{inv: inv, loc: inv.Zone()}
}

// names returns what time.tzset sets, with a NUL between two values: the
// seconds west of UTC in standard time and in summer time, whether the two
// differ, and the two names. Like CPython, it compares the start and the
// middle of a year, and takes the offset that is farther west for the standard
// time. The last two values are the names that strftime gives for tm_isdst 0 and
// 1. They differ from the other two in Ireland, whose winter has tm_isdst 1.
func (z *zone) names() string {
	const year = (365*24 + 6) * 3600
	start := z.inv.Now().Unix() / year * year
	std, summer := host.OffsetAt(z.loc, start), host.OffsetAt(z.loc, start+year/2)
	if std.East > summer.East {
		std, summer = summer, std
	}
	daylight := 0
	if std.East != summer.East {
		daylight = 1
	}
	text := fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%s", -std.East, -summer.East, daylight, std.Name, summer.Name)
	if std.Summer && !summer.Summer {
		std, summer = summer, std
	}
	return text + "\x00" + std.Name + "\x00" + summer.Name
}

// set is _hail_zone of timePrelude. It takes the value of TZ, or None, and
// returns names of that zone.
func (z *zone) set(args []python.Value, _ map[string]python.Value) (python.Value, error) {
	if len(args) != 1 {
		return nil, errArguments
	}
	tz, set := args[0].(python.StrValue)
	z.mu.Lock()
	defer z.mu.Unlock()
	z.loc = z.inv.LoadZone(tz.String(), set)
	return python.ValueOf(z.names()), nil
}

// at is _hail_zone_at of timePrelude. It takes the seconds since the epoch.
func (z *zone) at(args []python.Value, _ map[string]python.Value) (python.Value, error) {
	if len(args) != 1 {
		return nil, errArguments
	}
	v, ok := args[0].(python.IntValue)
	if !ok {
		return nil, errArguments
	}
	sec, ok := v.Int64()
	if !ok {
		return nil, errArguments
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	o := host.OffsetAt(z.loc, sec)
	summer := 0
	if o.Summer {
		summer = 1
	}
	return python.ValueOf(fmt.Sprintf("%d %d %d %d %s", o.Start, o.End, o.East, summer, o.Name)), nil
}

// errArguments is the error of a call by code other than the prelude.
var errArguments = errors.New("wrong arguments")

// addZone puts what timePrelude needs into its namespace globals.
func addZone(ctx context.Context, p *python.Python, inv *applet.Invocation, globals python.DictValue) error {
	z := newZone(inv)
	for name, f := range map[string]python.GoFunc{"_hail_zone": z.set, "_hail_zone_at": z.at} {
		v, err := p.NewFunction(name, f)
		if err != nil {
			return err
		}
		if err := globals.SetItem(ctx, python.ValueOf(name), v); err != nil {
			return err
		}
	}
	for name, text := range map[string]string{"_hail_zone_now": z.names(), "_hail_datetime_code": datetimePrelude} {
		if err := globals.SetItem(ctx, python.ValueOf(name), python.ValueOf(text)); err != nil {
			return err
		}
	}
	return nil
}
