// Package tee is the applet tee, which follows tee of GNU coreutils (D47,
// D51). It copies the standard input to the standard output and to each
// file.
package tee

import (
	"context"
	"errors"
	"io"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Tee is the applet tee.
var Tee = &applet.Command{Name: "tee", Run: run}

// The modes of --output-error.
const (
	modeDefault = iota
	modeWarn
	modeWarnNoPipe
	modeExit
	modeExitNoPipe
)

// output is one place that tee writes to.
type output struct {
	name string
	w    io.Writer
}

// run runs tee.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var appendTo, ignoreInt bool
	mode := modeDefault
	words := []string{"warn", "warn-nopipe", "exit", "exit-nopipe"}
	outputError := func(_ *ox.Context, s string) error {
		if s == "" && !argmatch.HasValue(inv.Args[1:], "output-error") {
			mode = modeWarn
			return nil
		}
		i := argmatch.Match(s, words, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--output-error", s, i, words, nil)
		}
		mode = modeWarn + i
		return nil
	}
	names, res, ok := inv.Parse(applet.Spec{
		Usage:    "copy the standard input to the standard output and to each file",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("append", "add to the files, and do not empty them first", ox.Short("a"), ox.Bind(&appendTo)).
			Bool("ignore-interrupts", "ignore the interrupt signal", ox.Short("i"), ox.Bind(&ignoreInt)).
			Hook("p", "same as --output-error=warn-nopipe", func(*ox.Context) { mode = modeWarnNoPipe },
				ox.Short("p"), ox.ShortOnly()).
			Var("output-error", "what to do after an error of a write: warn, warn-nopipe, exit or exit-nopipe; warn without MODE", ox.HookT,
				ox.Default(outputError), ox.OptionalValue("MODE")),
	})
	if !ok {
		return res
	}
	status := 0
	outs := []*output{{name: "standard output", w: inv.Stdout}}
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
	if appendTo {
		flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
	}
	for _, name := range names {
		f, err := inv.OpenFile(name, flag, 0o666)
		if err != nil {
			inv.Error(err)
			if mode == modeExit || mode == modeExitNoPipe {
				return applet.Exit(1)
			}
			status = 1
			continue
		}
		defer f.Close()
		outs = append(outs, &output{name: name, w: f})
	}
	// stopped reports whether a signal that tee does not ignore ended ctx.
	stopped := func() bool {
		if ctx.Err() == nil {
			return false
		}
		var sc *applet.SignalCause
		return !ignoreInt || !errors.As(context.Cause(ctx), &sc) || sc.Signal != syscall.SIGINT
	}
	buf := make([]byte, 64*1024)
	live := len(outs)
	for live > 0 {
		if stopped() {
			return applet.Canceled(ctx)
		}
		n, err := inv.Stdin.Read(buf)
		if n > 0 {
			for i, o := range outs {
				if o == nil {
					continue
				}
				_, werr := o.w.Write(buf[:n])
				if werr == nil {
					continue
				}
				pipe := applet.IsPipe(werr)
				switch {
				case pipe && mode == modeDefault && !inv.PipeIgnored:
					return applet.Killed(applet.SIGPIPE)
				case pipe && (mode == modeWarnNoPipe || mode == modeExitNoPipe):
				case mode == modeExit || mode == modeExitNoPipe:
					inv.Errorf("%s: %s", inv.QuoteFile(o.name), applet.ErrorText(werr))
					return applet.Exit(1)
				default:
					inv.Errorf("%s: %s", inv.QuoteFile(o.name), applet.ErrorText(werr))
					status = 1
				}
				outs[i] = nil
				live--
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			inv.Errorf("read error: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
	}
	return applet.Exit(status)
}
