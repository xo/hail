// Package ifne is the applet ifne, which follows ifne of moreutils (D47,
// D51). It runs a program only when the standard input is not empty, and
// with -n only when it is empty.
package ifne

import (
	"context"
	"fmt"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mempipe"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Ifne is the applet ifne.
var Ifne = &applet.Command{Name: "ifne", Run: run}

// run runs ifne.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage:         "run a program when the standard input is not empty",
		Operands:      "COMMAND [ARG]...",
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("n", "run COMMAND when the input is empty, and else copy the input to the output", ox.Short("n"), ox.ShortOnly()),
	}); ok {
		return res
	}
	// Only the first argument can be the option.
	argv := inv.Args[1:]
	whenEmpty := len(argv) > 0 && argv[0] == "-n"
	if whenEmpty {
		argv = argv[1:]
	}
	if len(argv) == 0 {
		fmt.Fprintln(inv.Stderr, "Usage: ifne [-n] command [args]")
		return applet.Exit(1)
	}
	in := &input{ctx: ctx, inv: inv, buf: make([]byte, 32*1024)}
	first, err := in.next()
	if err != nil && err != io.EOF {
		return in.fail(err)
	}
	empty := err == io.EOF
	switch {
	case !empty && whenEmpty:
		if _, err := inv.Stdout.Write(first); err != nil {
			return inv.WriteError(err)
		}
		return in.copyTo(inv.Stdout)
	case !empty:
		return feed(ctx, in, first, argv)
	case whenEmpty:
		res, err := moreutils.Run(ctx, inv, argv)
		return result(ctx, inv, argv[0], res, err)
	}
	return applet.Exit(0)
}

// input is the standard input of ifne.
type input struct {
	ctx context.Context
	inv *applet.Invocation
	buf []byte
}

// next returns the next bytes of the input, which stay valid until the next
// call. It ends with the context.
func (in *input) next() ([]byte, error) {
	for {
		n, stopped, err := in.inv.ReadInput(in.buf, in.ctx.Done())
		switch {
		case stopped:
			return nil, in.ctx.Err()
		case n > 0:
			// The next read gives an error again.
			return in.buf[:n], nil
		case err != nil:
			return nil, err
		}
	}
}

// copyTo copies the rest of the input to w, and returns the result of ifne.
func (in *input) copyTo(w io.Writer) applet.Result {
	for {
		p, err := in.next()
		if err == io.EOF {
			return applet.Exit(0)
		}
		if err != nil {
			return in.fail(err)
		}
		if _, err := w.Write(p); err != nil {
			return in.inv.WriteError(err)
		}
	}
}

// fail returns the result of ifne after the error err of a read.
func (in *input) fail(err error) applet.Result {
	if in.ctx.Err() != nil {
		return applet.Canceled(in.ctx)
	}
	fmt.Fprintf(in.inv.Stderr, "read: %s\n", applet.ErrorText(err))
	return applet.Exit(1)
}

// feed runs argv with first and the rest of the input as its input. When the
// program ends before it read everything, ifne ends as SIGPIPE ends it.
func feed(ctx context.Context, in *input, first []byte, argv []string) applet.Result {
	inv := in.inv
	// The end of a small input does not depend on whether the program reads
	// it.
	pipe := mempipe.New()
	pipe.Patient = true
	child := *inv
	child.Stdin = pipe
	var (
		res    applet.Result
		runErr error
	)
	task := applet.Go(func() {
		// This also ends a write that waits, whatever happens here.
		defer pipe.Close()
		res, runErr = moreutils.Run(ctx, &child, argv)
	})
	var fed applet.Result
	if _, err := pipe.Write(first); err != nil {
		fed = inv.WriteError(err)
	} else {
		fed = in.copyTo(pipe)
	}
	pipe.Finish()
	if err := task.Wait(); err != nil {
		inv.Errorf("%v", err)
		return applet.Exit(1)
	}
	if runErr != nil || ctx.Err() != nil || fed == applet.Exit(0) {
		return result(ctx, inv, argv[0], res, runErr)
	}
	return fed
}

// result returns the result of ifne for that of the program name.
func result(ctx context.Context, inv *applet.Invocation, name string, res applet.Result, err error) applet.Result {
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		fmt.Fprintf(inv.Stderr, "%s: %s\n", moreutils.Shown(inv, 2, name), moreutils.RunErrorText(err))
		return applet.Exit(1)
	}
	return res
}
