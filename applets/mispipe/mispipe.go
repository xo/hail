// Package mispipe is the applet mispipe, which follows mispipe of moreutils
// (D47, D51). It pipes one command into another, and ends with the status of
// the first.
package mispipe

import (
	"context"
	"fmt"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mempipe"
	"github.com/xo/hail/applets/internal/moreutils"
)

// Mispipe is the applet mispipe.
var Mispipe = &applet.Command{Name: "mispipe", Run: run}

// statusNoShell is the status of a command whose shell did not start, as
// system(3) gives it.
const statusNoShell = 127

// run runs mispipe.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage:    "pipe COMMAND1 into COMMAND2, and end with the status of COMMAND1. The shell runs both",
		Operands: "COMMAND1 COMMAND2",
	}); ok {
		return res
	}
	if len(inv.Args) != 3 {
		fmt.Fprintln(inv.Stderr, "mispipe: Wrong number of args, aborting")
		return applet.Exit(1)
	}
	// The terminal gives Ctrl-C to both commands too. mispipe waits for the
	// first command, as system(3) does, and then the signal ends mispipe.
	_, stop := inv.WatchSignals(inv.Unignored(applet.SIGINT, applet.SIGQUIT)...)
	pipe := mempipe.New()
	pipe.Patient = true
	first, second := *inv, *inv
	first.Stdout, second.Stdin = pipe, pipe
	first.Stderr = moreutils.ShareWriter(inv.Stderr)
	second.Stderr = first.Stderr
	reader := applet.Go(func() {
		// The first command then gets SIGPIPE, as from a pipe of the
		// system.
		defer pipe.Close()
		_ = shell(ctx, &second, inv.Args[2])
	})
	var res applet.Result
	writer := applet.Go(func() {
		defer stop()
		defer pipe.Finish()
		res = shell(ctx, &first, inv.Args[1])
	})
	for _, t := range []*applet.Task{writer, reader} {
		if err := t.Wait(); err != nil {
			inv.Errorf("%v", err)
			res = applet.Exit(1)
		}
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	// A signal that ended the first command gives 128 and its number, and
	// does not end mispipe.
	return applet.Exit(res.Status)
}

// shell runs the command line line, and gives a message when the shell did
// not start.
func shell(ctx context.Context, inv *applet.Invocation, line string) applet.Result {
	res, err := moreutils.Shell(ctx, inv, line)
	if err != nil {
		if ctx.Err() == nil {
			inv.Errorf("sh: %s", moreutils.RunErrorText(err))
		}
		return applet.Exit(statusNoShell)
	}
	return res
}
