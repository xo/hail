// Package pee is the applet pee, which follows pee of moreutils (D47, D51).
// It gives the standard input to several commands.
package pee

import (
	"context"
	"fmt"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mempipe"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Pee is the applet pee.
var Pee = &applet.Command{Name: "pee", Run: run}

const (
	// statusNoShell is the status of a command whose shell did not start.
	statusNoShell = 127
	// statusKilled is the status that a command adds when a signal ended it.
	statusKilled = 1
)

// command is one command of pee.
type command struct {
	line string
	pipe *mempipe.Pipe
	task *applet.Task
	res  applet.Result
	// done is true when the command reads no more.
	done bool
}

// run runs pee.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage:         "give the standard input to each COMMAND, which the shell runs",
		Operands:      "[COMMAND]...",
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("ignore-sigpipe", "go on when a COMMAND reads no more, which is the default").
			Bool("no-ignore-sigpipe", "end by SIGPIPE when a COMMAND reads no more").
			Bool("ignore-write-errors", "go on after a write that fails, which is the default").
			Bool("no-ignore-write-errors", "end with the status 1 after a write that fails"),
	}); ok {
		return res
	}
	ignorePipe, ignoreErrors := true, true
	lines := inv.Args[1:]
options:
	for len(lines) > 0 {
		switch lines[0] {
		case "--ignore-sigpipe":
			ignorePipe = true
		case "--no-ignore-sigpipe":
			ignorePipe = false
		case "--ignore-write-errors":
			ignoreErrors = true
		case "--no-ignore-write-errors":
			ignoreErrors = false
		default:
			break options
		}
		lines = lines[1:]
	}
	child := *inv
	child.Stdout, child.Stderr = moreutils.ShareWriter(inv.Stdout), moreutils.ShareWriter(inv.Stderr)
	commands := make([]*command, len(lines))
	for i, line := range lines {
		c := &command{line: line, pipe: mempipe.New()}
		c.pipe.Patient = true
		c.start(ctx, child)
		commands[i] = c
	}
	end, ended := feed(ctx, inv, commands, func(c *command) (applet.Result, bool) {
		switch {
		case !ignorePipe && !inv.PipeIgnored:
			return applet.Killed(applet.SIGPIPE), true
		case !ignoreErrors:
			fmt.Fprintf(child.Stderr, "Write error to `%s'\n", moreutils.Shown(inv, 2, c.line))
			return applet.Exit(1), true
		}
		return applet.Result{}, false
	})
	status := 0
	for _, c := range commands {
		c.pipe.Finish()
	}
	for _, c := range commands {
		if err := c.task.Wait(); err != nil {
			inv.Errorf("%v", err)
			c.res = applet.Exit(1)
		}
		if c.res.Signal != 0 {
			status |= statusKilled
		} else {
			status |= c.res.Status
		}
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case ended:
		return end
	}
	return applet.Exit(status)
}

// start starts c with the files of inv, which c changes.
func (c *command) start(ctx context.Context, inv applet.Invocation) {
	inv.Stdin = c.pipe
	c.task = applet.Go(func() {
		defer c.pipe.Close()
		res, err := moreutils.Shell(ctx, &inv, c.line)
		if err != nil {
			if ctx.Err() == nil {
				inv.Errorf("sh: %s", moreutils.RunErrorText(err))
			}
			res = applet.Exit(statusNoShell)
		}
		c.res = res
	})
}

// feed gives the input of inv to each of commands. When a command reads no
// more, feed asks broken for the end of pee, and goes on with the others when
// broken returns false. feed returns true with the result when pee ends
// before the end of the input.
func feed(ctx context.Context, inv *applet.Invocation, commands []*command, broken func(*command) (applet.Result, bool)) (applet.Result, bool) {
	buf := make([]byte, 32*1024)
	for {
		n, stopped, err := inv.ReadInput(buf, ctx.Done())
		if stopped {
			return applet.Result{}, false
		}
		for _, c := range commands {
			if c.done || n == 0 {
				continue
			}
			if _, werr := c.pipe.Write(buf[:n]); werr != nil {
				c.done = true
				if res, end := broken(c); end {
					return res, true
				}
			}
		}
		switch {
		case err == io.EOF:
			return applet.Result{}, false
		case err != nil:
			inv.Errorf("read error: %s", applet.ErrorText(err))
			return applet.Exit(1), true
		}
	}
}
