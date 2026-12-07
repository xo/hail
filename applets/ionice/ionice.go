// Package ionice is the applet ionice, which follows ionice of util-linux
// (D47, D51). It runs a program with an I/O scheduling class and
// priority, or shows and sets them for processes that run. In a whole
// process, the program replaces the process, as D57 says.
package ionice

import (
	"bufio"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/ox"
)

// Ionice is the applet ionice.
var Ionice = &applet.Command{Name: "ionice", Run: run}

// The classes of I/O scheduling.
const (
	classNone       = 0
	classRealtime   = 1
	classBestEffort = 2
	classIdle       = 3
)

// classNames holds the name of each class, by its number.
var classNames = []string{"none", "realtime", "best-effort", "idle"}

// classShift is the place of the class in an I/O priority.
const classShift = 13

// run runs ionice.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var classText, dataText, pidText, pgidText, uidText string
	tolerant := false
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with an I/O scheduling class, or show and set the class of processes",
		Operands:      "[COMMAND [ARG]...] | -p PID...",
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags: ox.Flags().
			String("class", "the class: 0 or none, 1 or realtime, 2 or best-effort, 3 or idle", ox.Short("c"), ox.Spec("CLASS"), ox.Bind(&classText)).
			String("classdata", "the priority in the class, from 0, the highest, to 7", ox.Short("n"), ox.Spec("NUM"), ox.Bind(&dataText)).
			String("pid", "act on the processes PID...", ox.Short("p"), ox.Spec("PID"), ox.Bind(&pidText)).
			String("pgid", "act on the process groups PGID...", ox.Short("P"), ox.Spec("PGID"), ox.Bind(&pgidText)).
			Bool("ignore", "ignore a failure to set the class", ox.Short("t"), ox.Bind(&tolerant)).
			String("uid", "act on the processes of the users UID...", ox.Short("u"), ox.Spec("UID"), ox.Bind(&uidText)),
	})
	if !ok {
		return res
	}
	which, whoText, whoName := 0, "", ""
	switch {
	case uidText != "":
		which, whoText, whoName = applet.IOPrioUser, uidText, "UID"
	case pgidText != "":
		which, whoText, whoName = applet.IOPrioGroup, pgidText, "PGID"
	case pidText != "":
		which, whoText, whoName = applet.IOPrioProcess, pidText, "PID"
	}
	class, data := classNone, 0
	set := false
	if dataText != "" {
		n, err := strconv.ParseInt(dataText, 10, 32)
		if err != nil {
			inv.Errorf("invalid class data argument: '%s'", dataText)
			return applet.Exit(1)
		}
		data, class, set = int(n), classBestEffort, true
	}
	if classText != "" {
		c, ok := parseClass(classText)
		if !ok {
			inv.Errorf("unknown scheduling class: '%s'", classText)
			return applet.Exit(1)
		}
		class, set = c, true
		if dataText == "" && (c == classRealtime || c == classBestEffort) {
			data = 4
		}
	}
	if set {
		switch class {
		case classNone, classIdle:
			if dataText != "" {
				inv.Errorf("ignoring given class data for %s class", classNames[class])
			}
			data = 0
		case classRealtime, classBestEffort:
		default:
			inv.Errorf("unknown prio class %d", class)
		}
	}
	ioprio := class<<classShift | data
	switch {
	case !set && which == 0 && len(operands) == 0:
		return show(inv, applet.IOPrioProcess, []int{0})
	case which != 0:
		whos := []int{}
		for _, s := range append([]string{whoText}, operands...) {
			n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 32)
			if err != nil || n < 0 {
				inv.Errorf("invalid %s argument: '%s'", whoName, s)
				return applet.Exit(1)
			}
			whos = append(whos, int(n))
		}
		if !set {
			return show(inv, which, whos)
		}
		return setWhos(inv, which, whos, ioprio, tolerant)
	case len(operands) > 0:
		attr := applet.ProcAttr{Replace: true}
		if set {
			attr.Settings.SetIOPrio, attr.Settings.IOPrio = true, ioprio
		}
		res, err := wrap.Run(ctx, inv, operands, attr)
		if _, ok := wrap.Setting(err); ok && tolerant {
			attr.Settings.SetIOPrio = false
			res, err = wrap.Run(ctx, inv, operands, attr)
		}
		if err == nil {
			return res
		}
		if ae, ok := wrap.Setting(err); ok {
			inv.Errorf("ioprio_set failed: %s", applet.ErrorText(ae.Err))
			return applet.Exit(1)
		}
		inv.Errorf("failed to execute %s: %s", operands[0], applet.ErrorText(err))
		if errors.Is(err, wrap.ErrNoRunner) {
			return applet.Exit(wrap.StatusCannot)
		}
		return applet.Exit(wrap.Status(err))
	}
	return inv.Usage(1, "bad usage")
}

// parseClass reads a class, as a number or as a name in any case.
func parseClass(s string) (int, bool) {
	if n, err := strconv.ParseInt(s, 10, 32); err == nil {
		return int(n), true
	}
	for i, name := range classNames {
		if strings.EqualFold(s, name) {
			return i, true
		}
	}
	return 0, false
}

// show writes the class and the priority of each process, group or user
// of whos.
func show(inv *applet.Invocation, which int, whos []int) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	for _, who := range whos {
		var v int
		err := errors.ErrUnsupported
		if inv.Host.Sched != nil {
			v, err = inv.Host.Sched.IOPrio(which, who)
		}
		if err != nil {
			_ = out.Flush()
			inv.Errorf("ioprio_get failed: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		out.WriteString(Format(v) + "\n")
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// Format writes the I/O priority v as ionice shows it, such as "idle" or
// "best-effort: prio 4".
func Format(v int) string {
	class, data := v>>classShift, v&0xff
	name := "unknown"
	if class < len(classNames) {
		name = classNames[class]
	}
	if class == classIdle {
		return name
	}
	return name + ": prio " + strconv.Itoa(data)
}

// setWhos sets the I/O priority ioprio of each process, group or user of
// whos.
func setWhos(inv *applet.Invocation, which int, whos []int, ioprio int, tolerant bool) applet.Result {
	for _, who := range whos {
		err := errors.ErrUnsupported
		if inv.Host.Sched != nil {
			err = inv.Host.Sched.SetIOPrio(which, who, ioprio)
		}
		if err != nil && !tolerant {
			inv.Errorf("ioprio_set failed: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
	}
	return applet.Exit(0)
}
