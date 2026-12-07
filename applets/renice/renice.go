// Package renice is the applet renice, which follows renice of util-linux
// (D47, D51). It changes the nice values of processes, process groups and
// the processes of users, through the parts Priority and Users of the host.
package renice

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Renice is the applet renice.
var Renice = &applet.Command{Name: "renice", Run: run}

// kinds names the kinds of IDs, by the values of which.
var kinds = map[int]string{
	applet.PrioProcess: "process ID",
	applet.PrioGroup:   "process group ID",
	applet.PrioUser:    "user ID",
}

// run runs renice.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "-V", "--version":
			// The flags of renice are not flags of getopt, so ox reads
			// only the help and the version.
			_, res, _ := inv.Parse(applet.Spec{
				Usage:        "change the nice values of processes: [-n|--relative] PRIORITY [-p|-g|-u] ID...",
				Operands:     "[-n|--priority|--relative] PRIORITY [-p|--pid|-g|--pgrp|-u|--user] ID...",
				HelpShort:    "h",
				VersionShort: "V",
				Flags:        ox.Flags(),
			})
			return res
		}
	}
	relative := false
	if len(args) > 0 {
		switch args[0] {
		case "-n", "--priority":
			args = args[1:]
		case "--relative":
			relative, args = true, args[1:]
		}
	}
	if len(args) < 2 {
		return inv.Usage(1, "not enough arguments")
	}
	prio, err := strconv.Atoi(args[0])
	if err != nil {
		return inv.Usage(1, "invalid priority '%s'", args[0])
	}
	pr := inv.Host.Priority
	out := bufio.NewWriter(inv.Stdout)
	failed := false
	which := applet.PrioProcess
	for _, arg := range args[1:] {
		switch arg {
		case "-p", "--pid":
			which = applet.PrioProcess
			continue
		case "-g", "--pgrp":
			which = applet.PrioGroup
			continue
		case "-u", "--user":
			which = applet.PrioUser
			continue
		}
		who, ok := id(inv, which, arg)
		if !ok {
			failed = true
			continue
		}
		if pr == nil {
			inv.Errorf("failed to get priority for %d (%s): %s", who, kinds[which], applet.ErrorText(errors.ErrUnsupported))
			failed = true
			continue
		}
		old, err := pr.Priority(which, who)
		if err != nil {
			inv.Errorf("failed to get priority for %d (%s): %s", who, kinds[which], applet.ErrorText(err))
			failed = true
			continue
		}
		next := prio
		if relative {
			next += old
		}
		if err := pr.SetPriority(which, who, next); err != nil {
			inv.Errorf("failed to set priority for %d (%s): %s", who, kinds[which], applet.ErrorText(err))
			failed = true
			continue
		}
		// The kernel holds the value between -20 and 19, so renice reads
		// it again.
		now, err := pr.Priority(which, who)
		if err != nil {
			now = next
		}
		fmt.Fprintf(out, "%d (%s) old priority %d, new priority %d\n", who, kinds[which], old, now)
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
	}
	if failed {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// id reads the ID arg of the kind which: a number, or for a user also a
// name. It writes the error when arg is neither.
func id(inv *applet.Invocation, which int, arg string) (int, bool) {
	if which == applet.PrioUser {
		if inv.Host.Users != nil {
			if u, err := inv.Host.Users.LookupUser(arg, 0, false); err == nil {
				return u.UID, true
			}
		}
		if n, err := strconv.ParseUint(arg, 10, 31); err == nil {
			return int(n), true
		}
		inv.Errorf("unknown user %s", arg)
		return 0, false
	}
	n, err := strconv.ParseInt(arg, 10, 32)
	if err != nil {
		inv.Errorf("bad %s value: %s", kinds[which], arg)
		return 0, false
	}
	return int(n), true
}
