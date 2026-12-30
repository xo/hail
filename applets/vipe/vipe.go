// Package vipe is the applet vipe, which follows vipe of moreutils (D47,
// D51). It opens an editor on the data in the middle of a pipeline.
package vipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Vipe is the applet vipe.
var Vipe = &applet.Command{Name: "vipe", Run: run}

// The statuses of vipe, as the reference gives them.
const (
	statusUsage = 255
	// statusEditor is the status when the editor fails, or when its file
	// cannot be made or read.
	statusEditor = 2
	// statusTerminal is the status when there is no terminal.
	statusTerminal = 6
)

// run runs vipe.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage: "edit the standard input in an editor, and write the result to the standard output",
		Flags: ox.Flags().
			String("suffix", "give the file of the editor the extension EXT, so that the editor knows its language", ox.Spec("EXT")),
	}); ok {
		return res
	}
	suffix := ""
	if _, ok := moreutils.Options(inv, []moreutils.Option{
		{Names: []string{"suffix"}, Value: true, Set: func(v string) { suffix = v }},
	}); !ok {
		fmt.Fprintln(inv.Stderr, "Usage: vipe [--suffix=extension]")
		return applet.Exit(statusUsage)
	}
	if suffix != "" && !strings.HasPrefix(suffix, ".") {
		suffix = "." + suffix
	}
	if strings.ContainsAny(suffix, "/\\\x00") {
		inv.Errorf("the suffix holds a character that no name of a file has")
		return applet.Exit(statusEditor)
	}
	name, f, done, err := moreutils.TempFile(inv, "", suffix)
	if err != nil {
		inv.Errorf("cannot make a temporary file: %s", applet.ErrorText(err))
		return applet.Exit(statusEditor)
	}
	defer func() { _ = moreutils.Remove(inv, name) }()
	// A terminal has no data to edit, so the editor starts with an empty
	// file.
	if !inv.IsTerminal(0) {
		err = soak(ctx, inv, f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("cannot keep the input: %s", applet.ErrorText(err))
		return applet.Exit(statusEditor)
	}
	tty, err := moreutils.OpenTerminal(inv)
	if err != nil {
		inv.Errorf("no terminal for the editor: %s", applet.ErrorText(err))
		return applet.Exit(statusTerminal)
	}
	child := *inv
	child.Stdin, child.Stdout = tty.In, tty.Out
	// From here on, the file can hold the only copy of what the user wrote.
	done()
	ok := moreutils.Edit(ctx, &child, name)
	tty.Close()
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case !ok:
		return applet.Exit(statusEditor)
	}
	// An editor can put a new file in the place of the old one, so this
	// opens the file by its name.
	edited, err := inv.Open(name)
	if err != nil {
		inv.Errorf("cannot read %s: %s", name, applet.ErrorText(err))
		return applet.Exit(statusEditor)
	}
	defer edited.Close()
	w := &output{w: inv.Stdout}
	if _, err := io.Copy(w, edited); err != nil {
		if w.err != nil {
			return inv.WriteError(w.err)
		}
		inv.Errorf("cannot read %s: %s", name, applet.ErrorText(err))
		return applet.Exit(statusEditor)
	}
	return applet.Exit(0)
}

// soak copies the standard input of inv to w until its end, or until ctx
// ends.
func soak(ctx context.Context, inv *applet.Invocation, w io.Writer) error {
	buf := make([]byte, 64*1024)
	for {
		n, stopped, err := inv.ReadInput(buf, ctx.Done())
		if stopped {
			return ctx.Err()
		}
		if _, werr := w.Write(buf[:n]); werr != nil {
			return werr
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// output is the standard output. It keeps the error of a write, so that vipe
// can tell it from that of a read.
type output struct {
	w   io.Writer
	err error
}

// Write satisfies [io.Writer].
func (o *output) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	if err != nil {
		o.err = err
	}
	return n, err
}
