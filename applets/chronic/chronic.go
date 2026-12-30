// Package chronic is the applet chronic, which follows chronic of moreutils
// (D47, D51). It runs a program, and shows its output only when the program
// fails.
package chronic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Chronic is the applet chronic.
var Chronic = &applet.Command{Name: "chronic", Run: run}

// The statuses of chronic itself.
const (
	// statusStderr is the status with -e of a program that ended well and
	// wrote to its standard error.
	statusStderr = 2
	// statusNotFound is the status when the program is not there, and
	// statusUsage when it cannot start, or when there is none.
	statusNotFound = 2
	statusUsage    = 255
)

// run runs chronic.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage:         "run a program, and show its output only when it fails",
		Operands:      "COMMAND [ARG]...",
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("e", "show the output too when COMMAND writes to its standard error", ox.Short("e"), ox.ShortOnly()).
			Bool("v", "show the streams and the status under a title each", ox.Short("v"), ox.ShortOnly()),
	}); ok {
		return res
	}
	onStderr, verbose := false, false
	argv := inv.Args[1:]
	for len(argv) > 0 && len(argv[0]) > 1 && argv[0][0] == '-' {
		flags := argv[0][1:]
		argv = argv[1:]
		if flags == "-" {
			break
		}
		for _, c := range []byte(flags) {
			switch c {
			case 'e':
				onStderr = true
			case 'v':
				verbose = true
			default:
				// chronic goes on after a wrong option.
				fmt.Fprintf(inv.Stderr, "Unknown option: %s\n", moreutils.Shown(inv, 2, string([]byte{c})))
			}
		}
	}
	if len(argv) == 0 {
		fmt.Fprintln(inv.Stderr, "usage: chronic COMMAND...")
		return applet.Exit(statusUsage)
	}
	stdout, stderr := newSpool(inv, inv.Stdout), newSpool(inv, inv.Stderr)
	defer stdout.close()
	defer stderr.close()
	child := *inv
	child.Stdout, child.Stderr = stdout, stderr
	res, err := moreutils.Run(ctx, &child, argv)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s: %s", moreutils.Shown(inv, 2, argv[0]), moreutils.RunErrorText(err))
		if errors.Is(err, fs.ErrNotExist) {
			return applet.Exit(statusNotFound)
		}
		return applet.Exit(statusUsage)
	}
	status := res.Status
	shown := status
	if res.Signal != 0 {
		// chronic ends with the status 1. The title RETVAL has the status
		// of a shell, where the reference has 0.
		status, shown = 1, 128+int(res.Signal)
	}
	if onStderr && status == 0 && stderr.size > 0 {
		status = statusStderr
	}
	if status == 0 {
		return applet.Exit(0)
	}
	title := func(s string) error {
		if !verbose {
			return nil
		}
		_, err := io.WriteString(inv.Stdout, s)
		return err
	}
	if err := errors.Join(title("STDOUT:\n"), stdout.show(), title("\nSTDERR:\n")); err != nil {
		return inv.WriteError(err)
	}
	// Nothing can report a standard error that does not work.
	_ = stderr.show()
	if err := title(fmt.Sprintf("\nRETVAL: %d\n", shown)); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}
