package ar

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/arfile"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Ranlib is the applet ranlib, which follows ranlib of GNU binutils 2.47. It
// writes the symbol table of an archive, as ar s does.
var Ranlib = &applet.Command{Name: "ranlib", Run: runRanlib}

// runRanlib runs ranlib.
func runRanlib(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{index: true}
	var touch bool
	args, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the symbol table of an archive, which a linker reads",
		Operands:     "ARCHIVE...",
		HelpShort:    "h",
		VersionShort: "v",
		Flags: ox.Flags().
			Hook("D", "store 0 for the time of the table, which is the default", func(context.Context) error {
				o.real = false
				return nil
			}, ox.Short("D"), ox.ShortOnly()).
			Hook("U", "store the time of the table", func(context.Context) error {
				o.real = true
				return nil
			}, ox.Short("U"), ox.ShortOnly()).
			Bool("t", "only change the time of the table, when it has one", ox.Short("t"), ox.ShortOnly(), ox.Bind(&touch)).
			Hook("V", "show the version", func(context.Context) error {
				inv.WriteVersion()
				return &applet.Stop{}
			}, ox.Short("V"), ox.ShortOnly(), ox.Hidden(true)),
	})
	if !ok {
		return res
	}
	if len(args) == 0 {
		return inv.Usage(1, "no archive")
	}
	status := 0
	for _, name := range args {
		one := *o
		one.archive = name
		a := &archiver{ctx: ctx, inv: inv, o: &one, out: bufio.NewWriter(inv.Stdout)}
		var res applet.Result
		if fi, err := inv.Stat(name); err == nil && fi.IsDir() {
			_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.Name(), quotestyle.Message(inv, "Warning: '%s' is a directory", name))
			res = applet.Exit(1)
		} else if touch {
			res = a.touch()
		} else {
			res = a.run()
		}
		switch {
		case res.Signal != 0 || ctx.Err() != nil:
			return res
		case res.Status != 0:
			status = res.Status
		}
	}
	return applet.Exit(status)
}

// touch writes the time of now into the symbol table of the archive, when the
// archive is newer than the table. A table with the time 0 keeps it.
func (a *archiver) touch() applet.Result {
	name := a.o.archive
	f, err := a.inv.OpenFile(name, vfs.O_RDWR, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return a.fatal("'%s': No such file", name)
	case err != nil:
		return a.fatal("%s: %s", name, applet.ErrorText(err))
	}
	defer func() { _ = f.Close() }()
	if err := a.read(f); err != nil {
		return a.fatal("%s: %s", name, text(err))
	}
	r, err := readerAt(f)
	if err != nil {
		return a.fatal("%s: %s", name, applet.ErrorText(err))
	}
	h := make([]byte, headerLen)
	if _, err := r.ReadAt(h, int64(len(magic))); err != nil || arfile.Field(h, 0, 16) != "/" && arfile.Field(h, 0, 16) != "/SYM64/" {
		return a.fatal("%s: no archive map to update", name)
	}
	date := arfile.Number(arfile.Field(h, 16, 28), 10)
	fi, err := f.Stat()
	if err != nil {
		return a.fatal("%s: %s", name, applet.ErrorText(err))
	}
	if date <= 0 || fi.ModTime().Unix() <= date {
		return applet.Exit(0)
	}
	w, ok := f.(interface {
		WriteAt(p []byte, off int64) (int, error)
	})
	if !ok {
		return a.fatal("%s: %s", name, applet.ErrorText(errors.ErrUnsupported))
	}
	// The time is in the bytes 16 to 28 of the header.
	text := fmt.Sprintf("%-12d", a.inv.Now().Unix())
	if _, err := w.WriteAt([]byte(text), int64(len(magic))+16); err != nil {
		return a.fatal("%s: %s", name, applet.ErrorText(err))
	}
	return applet.Exit(0)
}
