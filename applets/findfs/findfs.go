// Package findfs is the applet findfs, which follows findfs of util-linux
// 2.42.4 (D51). It writes the name of the device that has a label or a UUID.
// It looks for the links of udev first, and then reads the devices of the
// system with the package applets/internal/disks.
package findfs

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/hail/applets/internal/ulopt"
)

// Findfs is the applet findfs.
var Findfs = &applet.Command{Name: "findfs", Run: run}

// The statuses of findfs.
const (
	exitNotFound = 1
	exitUsage    = 2
)

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:       "find the device with a label or a UUID",
		Operands:    "{LABEL|UUID|PARTLABEL|PARTUUID}=VALUE",
		Status:      exitUsage,
		LongOptions: []string{"version", "help"},
	})
	if !ok {
		return res
	}
	if len(operands) != 1 {
		ulopt.Usage(inv, "bad usage")
		return applet.Exit(exitUsage)
	}
	arg := operands[0]
	if !strings.Contains(arg, "=") {
		// What is no tag is the name of a device already.
		return write(inv, arg)
	}
	p, err := find(ctx, inv, arg)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if err != nil {
		if inv.IsTerminal(2) {
			arg = sysdev.Clean(arg, "")
		}
		if errors.Is(err, errors.ErrUnsupported) {
			inv.Errorf("unable to resolve '%s': %s", arg, err)
		} else {
			inv.Errorf("unable to resolve '%s'", arg)
		}
		return applet.Exit(exitNotFound)
	}
	return write(inv, p)
}

// find returns the device that has the tag arg, such as LABEL=root.
func find(ctx context.Context, inv *applet.Invocation, arg string) (string, error) {
	tag, value, ok := mounts.SplitTag(arg)
	if !ok || tag == "ID" {
		return "", mounts.ErrNoTag
	}
	return mounts.FindTag(ctx, inv, disks.New(inv), tag, value)
}

// write writes the line s. A terminal gets no control character of it (D82).
func write(inv *applet.Invocation, s string) applet.Result {
	if inv.IsTerminal(1) {
		s = sysdev.Clean(s, "")
	}
	if _, err := io.WriteString(inv.Stdout, s+"\n"); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
