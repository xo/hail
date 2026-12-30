// Package uptime is the applets uptime and w, which follow procps-ng (D47,
// D51). They read /proc/uptime, /proc/loadavg and the processes through
// the part Procs of the host, and the users who are logged in through the
// file system of the invocation, with the package utmp. As procps-ng built
// with systemd, they read the sessions of systemd-logind when it has any,
// and the utmp file of the system otherwise. Outside Linux, the part Procs
// gives what /proc gives there. A system without that part fails as
// procps-ng fails without /proc.
package uptime

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/ox"
)

// Uptime is the applet uptime.
var Uptime = &applet.Command{Name: "uptime", Run: runUptime}

// runUptime runs uptime. -r and -s act as soon as they are read, as in
// procps-ng, so the flags after them are not read.
func runUptime(ctx context.Context, inv *applet.Invocation) applet.Result {
	_, container := inv.Env.Lookup("PROCPS_CONTAINER")
	pretty := false
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write how long the system is up, the users and the load",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("container", "write the time that the container is up", ox.Short("c"), ox.Bind(&container)).
			Bool("pretty", "write the time up in words", ox.Short("p"), ox.Bind(&pretty)).
			Hook("raw", "write the values as numbers", func(*ox.Context) error {
				return &applet.Stop{Status: raw(ctx, inv)}
			}, ox.Short("r")).
			Hook("since", "write the time of the boot", func(*ox.Context) error {
				return &applet.Stop{Status: since(inv, container)}
			}, ox.Short("s")),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "")
	}
	up, err := upSeconds(inv, container)
	if err != nil {
		return failUp(inv, container, err)
	}
	line := Line(ctx, inv, up, pretty)
	if _, err := fmt.Fprintln(inv.Stdout, line); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// failUp writes that the time up cannot be read, as err of procps-ng
// writes it, and returns the status 1.
func failUp(inv *applet.Invocation, container bool, err error) applet.Result {
	what := "system"
	if container {
		what = "container"
	}
	inv.Errorf("Cannot get %s uptime: %s", what, applet.ErrorText(err))
	return applet.Exit(1)
}

// errRange is the error of /proc/uptime with fewer than two numbers.
var errRange = syscall.ERANGE

// readProc reads the file name of /proc.
func readProc(inv *applet.Invocation, name string) ([]byte, error) {
	procs, err := proc.Procs(inv)
	if err != nil {
		return nil, err
	}
	return procs.ReadFile(0, name)
}

// SystemUp returns the seconds that the system is up, from /proc/uptime.
func SystemUp(inv *applet.Invocation) (float64, error) {
	buf, err := readProc(inv, "uptime")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(buf))
	if len(f) < 2 {
		return 0, errRange
	}
	up, err1 := strconv.ParseFloat(f[0], 64)
	_, err2 := strconv.ParseFloat(f[1], 64)
	if err1 != nil || err2 != nil {
		return 0, errRange
	}
	return up, nil
}

// upSeconds returns the seconds that the system is up, or with container
// the seconds since the process 1 started, as procps-ng gives them.
func upSeconds(inv *applet.Invocation, container bool) (float64, error) {
	up, err := SystemUp(inv)
	if !container || err != nil {
		return up, err
	}
	procs, err := proc.Procs(inv)
	if err != nil {
		return 0, err
	}
	p, err := proc.Read(procs, 1)
	if err != nil {
		return 0, err
	}
	start := float64(p.Field(proc.FieldStart)) / proc.Hz
	return max(up-start, 0), nil
}

// load returns the three averages of the load from /proc/loadavg, or
// zeros when the file cannot be read.
func load(inv *applet.Invocation) (av [3]float64, err error) {
	buf, err := readProc(inv, "loadavg")
	if err != nil {
		return av, err
	}
	f := strings.Fields(string(buf))
	for i := range min(len(f), 3) {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			return av, errRange
		}
		av[i] = v
	}
	if len(f) < 3 {
		return av, errRange
	}
	return av, nil
}

// The seconds in each unit of the pretty format of procps-ng. A year has
// 365 days.
const (
	secsDecade = 60 * 60 * 24 * 365 * 10
	secsYear   = 60 * 60 * 24 * 365
	secsWeek   = 60 * 60 * 24 * 7
	secsDay    = 60 * 60 * 24
)

// upText returns the time up, as snprint_uptime_only of procps-ng writes
// it: "6 days,  7:54" or "12 min", or in words with pretty.
func upText(secs float64, pretty bool) string {
	var b strings.Builder
	comma := false
	part := func(v int, unit string) {
		if comma {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%d %s", v, unit)
	}
	plural := func(v int, one, many string) string {
		if v > 1 {
			return many
		}
		return one
	}
	var decades, years, weeks, days, hours, minutes int
	if pretty {
		if secs >= secsDecade {
			decades = int(secs) / secsDecade
			secs -= float64(decades * secsDecade)
		}
		if secs >= secsYear {
			years = int(secs) / secsYear
			secs -= float64(years * secsYear)
		}
		if secs >= secsWeek {
			weeks = int(secs) / secsWeek
			secs -= float64(weeks * secsWeek)
		}
	}
	if secs >= secsDay {
		days = int(secs) / secsDay
		secs -= float64(days * secsDay)
	}
	if secs >= 60*60 {
		hours = int(secs) / (60 * 60)
		secs -= float64(hours * 60 * 60)
	}
	if secs >= 60 {
		minutes = int(secs) / 60
		secs -= float64(minutes * 60)
	}
	if pretty {
		for _, u := range []struct {
			v         int
			one, many string
		}{{decades, "decade", "decades"}, {years, "year", "years"}, {weeks, "week", "weeks"}} {
			if u.v != 0 {
				part(u.v, plural(u.v, u.one, u.many))
				comma = true
			}
		}
	}
	if days != 0 {
		unit := "days"
		if days == 1 {
			unit = "day"
		}
		part(days, unit)
		comma = true
	}
	switch {
	case pretty:
		if hours != 0 {
			part(hours, plural(hours, "hour", "hours"))
			comma = true
		}
		if minutes != 0 || secs <= 60 {
			part(minutes, plural(minutes, "minute", "minutes"))
		}
	case hours != 0:
		if comma {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%2d:%02d", hours, minutes)
	default:
		part(minutes, "min")
	}
	return b.String()
}

// Line returns the line of uptime, which w writes as its first line too:
// the time, the time up, the users and the load, as
// procps_uptime_snprint of procps-ng writes them. With pretty it holds
// only the time up, in words.
func Line(ctx context.Context, inv *applet.Invocation, up float64, pretty bool) string {
	if pretty {
		return "up " + upText(up, true)
	}
	now := inv.Now().In(inv.Zone())
	var b strings.Builder
	fmt.Fprintf(&b, " %02d:%02d:%02d up %s", now.Hour(), now.Minute(), now.Second(), upText(up, false))
	users := utmp.CountUsers(ctx, inv)
	unit := "users"
	if users == 1 {
		unit = "user"
	}
	fmt.Fprintf(&b, ", %2d %s,  ", users, unit)
	av, _ := load(inv)
	l := inv.Numbers()
	b.WriteString("load average: " + l.Fixed(av[0], 2) + ", " + l.Fixed(av[1], 2) + ", " + l.Fixed(av[2], 2))
	return b.String()
}

// raw writes the values of uptime as numbers, for -r, and returns the
// status.
func raw(ctx context.Context, inv *applet.Invocation) int {
	now := inv.Now().Unix()
	up, err := SystemUp(inv)
	if err != nil {
		inv.Errorf("procps_uptime_secs")
		return 1
	}
	users := utmp.CountUsers(ctx, inv)
	av, err := load(inv)
	if err != nil {
		inv.Errorf("procps_loadavg")
		return 1
	}
	if _, err := fmt.Fprint(inv.Stdout, inv.Numbers().Swap(fmt.Sprintf("%d %f %d %.2f %.2f %.2f\n", now, up, users, av[0], av[1], av[2]))); err != nil {
		return inv.WriteError(err).Status
	}
	return 0
}

// since writes the time of the boot, for -s, and returns the status.
func since(inv *applet.Invocation, container bool) int {
	now := inv.Now()
	up, err := upSeconds(inv, container)
	if err != nil {
		return failUp(inv, container, err).Status
	}
	usecs := float64(now.Unix())*1e6 + float64(now.Nanosecond()/1000)
	t := time.Unix(int64(usecs/1e6-up), 0).In(inv.Zone())
	if _, err := fmt.Fprintln(inv.Stdout, t.Format("2006-01-02 15:04:05")); err != nil {
		return inv.WriteError(err).Status
	}
	return 0
}

// writeLine writes s and a newline to out.
func writeLine(out *bufio.Writer, s string) {
	out.WriteString(s)
	out.WriteByte('\n')
}
