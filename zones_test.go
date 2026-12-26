//go:build (!no_applets || (applet_python && applet_python3)) && !no_applet_python && !no_applet_python3 && (unix || windows) && !tinygo && !386 && !arm && !mips && !mipsle

package main

import (
	"runtime"
	"testing"
)

// zonesProgram prints what Python gives in a few time zones: the variables of
// time, a time in winter, one in summer, and the times around the two changes
// of the clock. CET-1CEST has the dates of the changes in TZ itself.
const zonesProgram = `import os, sys, time
from datetime import date, datetime, timedelta, timezone
class D(datetime): pass
for tz in ("America/New_York", ":America/New_York", "CET-1CEST,M3.5.0,M10.5.0/3",
           "Australia/Lord_Howe", "Asia/Kolkata", "<-03>3", "", "Bogus/Zone"):
    os.environ["TZ"] = tz
    time.tzset()
    print(repr(tz), *time.tzname, time.timezone, time.altzone, time.daylight)
    for s in (1767268800, 1782907200):
        t = time.localtime(s)
        d = datetime.fromtimestamp(s)
        print(" ", time.strftime("%F %T %Z %z %s", t), t.tm_isdst, time.mktime(t) == s, time.ctime(s),
              d.astimezone().isoformat(), d.astimezone().tzname(), d.timestamp() == s,
              D.fromtimestamp(s, timezone.utc).astimezone(), date.fromtimestamp(s))
for tz, clocks in (("America/New_York", ((2026, 3, 8, 1, 59), (2026, 3, 8, 2, 30), (2026, 3, 8, 3, 0),
                                         (2026, 11, 1, 0, 59), (2026, 11, 1, 1, 30), (2026, 11, 1, 2, 0))),
                   ("CET-1CEST,M3.5.0,M10.5.0/3", ((2026, 3, 29, 2, 30), (2026, 10, 25, 2, 30)))):
    os.environ["TZ"] = tz
    time.tzset()
    for c in clocks:
        print(*c, *(int(time.mktime(c + (0, 0, 0, i))) for i in (0, 1)),
              *(int(datetime(*c, fold=f).timestamp()) for f in (0, 1)))
for s in (1772953199, 1772953200, 1793512799, 1793512800):
    os.environ["TZ"] = "America/New_York"
    time.tzset()
    d = datetime.fromtimestamp(s)
    print(d, d.fold, d.astimezone().tzname(), time.localtime(s).tm_gmtoff)
now = time.time()
print(abs(datetime.now().timestamp() - now) < 60, abs(time.mktime(time.localtime()) - now) < 60,
      type(D.now()) is D, type(D.today()) is D, D.now().utcoffset(), datetime.now(timezone.utc).utcoffset())
`

// zoneinfoProgram prints times of zoneinfo, and what it says of names that are
// no zone.
const zoneinfoProgram = `import zoneinfo
from datetime import datetime, timezone
for name in ("Europe/Paris", "America/New_York", "America/Nuuk", "UTC"):
    z = zoneinfo.ZoneInfo(name)
    for t in (datetime(1960, 7, 1), datetime(2026, 1, 1), datetime(2026, 7, 1), datetime(2110, 7, 1)):
        t = t.replace(tzinfo=timezone.utc).astimezone(z)
        print(t, t.tzname(), t.dst())
for name in ("No/Zone", "America/Nope"):
    try: zoneinfo.ZoneInfo(name)
    except zoneinfo.ZoneInfoNotFoundError as e: print(e)
names = zoneinfo.available_timezones()
print(len(names) > 400, "Asia/Tokyo" in names, "UTC" in names)
`

// builtZones makes zoneinfo read the zones that are built into hail, as on a
// system that has none.
const builtZones = `import zoneinfo
zoneinfo.reset_tzpath(["/usr/lib/hail/python3.14/hail-zoneinfo"])
`

// TestPythonZones runs python3 in a few time zones, and compares it with the
// python3 of the host where it is on PATH.
func TestPythonZones(t *testing.T) {
	// The C library of another system gives other values for a time that the
	// clock skips, and its zones can have other names.
	linux := runtime.GOOS == "linux"
	runCases(t, []guestCase{{
		name: "time",
		args: []string{"python3", "-c", zonesProgram},
		out:  zonesOut,
		host: linux,
	}, {
		name: "isolated",
		args: []string{"python3", "-I", "-S", "-c", zonesProgram},
		out:  zonesOut,
	}, {
		name: "zoneinfo",
		args: []string{"python3", "-c", zoneinfoProgram},
		out:  zoneinfoOut,
		host: linux,
	}, {
		name: "zoneinfo of hail",
		args: []string{"python3", "-c", builtZones + zoneinfoProgram},
		out:  zoneinfoOut,
	}, {
		name: "sysconfig",
		args: []string{"python3", "-c", `import sysconfig; print(sysconfig.get_config_var("prefix") is not None)`},
		out:  "True\n",
		host: linux,
	}})
}

// zonesOut is what zonesProgram prints.
const zonesOut = `'America/New_York' EST EDT 18000 14400 1
  2026-01-01 07:00:00 EST -0500 1767268800 0 True Thu Jan  1 07:00:00 2026 2026-01-01T07:00:00-05:00 EST True 2026-01-01 07:00:00-05:00 2026-01-01
  2026-07-01 08:00:00 EDT -0400 1782907200 1 True Wed Jul  1 08:00:00 2026 2026-07-01T08:00:00-04:00 EDT True 2026-07-01 08:00:00-04:00 2026-07-01
':America/New_York' EST EDT 18000 14400 1
  2026-01-01 07:00:00 EST -0500 1767268800 0 True Thu Jan  1 07:00:00 2026 2026-01-01T07:00:00-05:00 EST True 2026-01-01 07:00:00-05:00 2026-01-01
  2026-07-01 08:00:00 EDT -0400 1782907200 1 True Wed Jul  1 08:00:00 2026 2026-07-01T08:00:00-04:00 EDT True 2026-07-01 08:00:00-04:00 2026-07-01
'CET-1CEST,M3.5.0,M10.5.0/3' CET CEST -3600 -7200 1
  2026-01-01 13:00:00 CET +0100 1767268800 0 True Thu Jan  1 13:00:00 2026 2026-01-01T13:00:00+01:00 CET True 2026-01-01 13:00:00+01:00 2026-01-01
  2026-07-01 14:00:00 CEST +0200 1782907200 1 True Wed Jul  1 14:00:00 2026 2026-07-01T14:00:00+02:00 CEST True 2026-07-01 14:00:00+02:00 2026-07-01
'Australia/Lord_Howe' +1030 +11 -37800 -39600 1
  2026-01-01 23:00:00 +11 +1100 1767268800 1 True Thu Jan  1 23:00:00 2026 2026-01-01T23:00:00+11:00 +11 True 2026-01-01 23:00:00+11:00 2026-01-01
  2026-07-01 22:30:00 +1030 +1030 1782907200 0 True Wed Jul  1 22:30:00 2026 2026-07-01T22:30:00+10:30 +1030 True 2026-07-01 22:30:00+10:30 2026-07-01
'Asia/Kolkata' IST IST -19800 -19800 0
  2026-01-01 17:30:00 IST +0530 1767268800 0 True Thu Jan  1 17:30:00 2026 2026-01-01T17:30:00+05:30 IST True 2026-01-01 17:30:00+05:30 2026-01-01
  2026-07-01 17:30:00 IST +0530 1782907200 0 True Wed Jul  1 17:30:00 2026 2026-07-01T17:30:00+05:30 IST True 2026-07-01 17:30:00+05:30 2026-07-01
'<-03>3' -03 -03 10800 10800 0
  2026-01-01 09:00:00 -03 -0300 1767268800 0 True Thu Jan  1 09:00:00 2026 2026-01-01T09:00:00-03:00 -03 True 2026-01-01 09:00:00-03:00 2026-01-01
  2026-07-01 09:00:00 -03 -0300 1782907200 0 True Wed Jul  1 09:00:00 2026 2026-07-01T09:00:00-03:00 -03 True 2026-07-01 09:00:00-03:00 2026-07-01
'' UTC UTC 0 0 0
  2026-01-01 12:00:00 UTC +0000 1767268800 0 True Thu Jan  1 12:00:00 2026 2026-01-01T12:00:00+00:00 UTC True 2026-01-01 12:00:00+00:00 2026-01-01
  2026-07-01 12:00:00 UTC +0000 1782907200 0 True Wed Jul  1 12:00:00 2026 2026-07-01T12:00:00+00:00 UTC True 2026-07-01 12:00:00+00:00 2026-07-01
'Bogus/Zone' Bogus Bogus 0 0 0
  2026-01-01 12:00:00 Bogus +0000 1767268800 0 True Thu Jan  1 12:00:00 2026 2026-01-01T12:00:00+00:00 Bogus True 2026-01-01 12:00:00+00:00 2026-01-01
  2026-07-01 12:00:00 Bogus +0000 1782907200 0 True Wed Jul  1 12:00:00 2026 2026-07-01T12:00:00+00:00 Bogus True 2026-07-01 12:00:00+00:00 2026-07-01
2026 3 8 1 59 1772953140 1772949540 1772953140 1772953140
2026 3 8 2 30 1772955000 1772951400 1772955000 1772951400
2026 3 8 3 0 1772956800 1772953200 1772953200 1772953200
2026 11 1 0 59 1793512740 1793509140 1793509140 1793509140
2026 11 1 1 30 1793514600 1793511000 1793511000 1793514600
2026 11 1 2 0 1793516400 1793512800 1793516400 1793516400
2026 3 29 2 30 1774747800 1774744200 1774747800 1774744200
2026 10 25 2 30 1792891800 1792888200 1792888200 1792891800
2026-03-08 01:59:59 0 EST -18000
2026-03-08 03:00:00 0 EDT -14400
2026-11-01 01:59:59 0 EDT -14400
2026-11-01 01:00:00 1 EST -18000
True True True True None 0:00:00
`

// zoneinfoOut is what zoneinfoProgram prints.
const zoneinfoOut = `1960-07-01 01:00:00+01:00 CET 0:00:00
2026-01-01 01:00:00+01:00 CET 0:00:00
2026-07-01 02:00:00+02:00 CEST 1:00:00
2110-07-01 02:00:00+02:00 CEST 1:00:00
1960-06-30 20:00:00-04:00 EDT 1:00:00
2025-12-31 19:00:00-05:00 EST 0:00:00
2026-06-30 20:00:00-04:00 EDT 1:00:00
2110-06-30 20:00:00-04:00 EDT 1:00:00
1960-06-30 21:00:00-03:00 -03 0:00:00
2025-12-31 22:00:00-02:00 -02 0:00:00
2026-06-30 23:00:00-01:00 -01 1:00:00
2110-06-30 23:00:00-01:00 -01 1:00:00
1960-07-01 00:00:00+00:00 UTC 0:00:00
2026-01-01 00:00:00+00:00 UTC 0:00:00
2026-07-01 00:00:00+00:00 UTC 0:00:00
2110-07-01 00:00:00+00:00 UTC 0:00:00
'No time zone found with key No/Zone'
'No time zone found with key America/Nope'
True True True
`
