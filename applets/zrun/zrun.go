// Package zrun is the applet zrun, which follows zrun of moreutils (D47,
// D51). It runs a program on the contents of compressed files.
package zrun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/bzip2"
	"github.com/xo/hail/applets/gzip"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/applets/lzop"
	"github.com/xo/hail/applets/xz"
	"github.com/xo/hail/applets/zstd"
)

// Zrun is the applet zrun.
var Zrun = &applet.Command{Name: "zrun", Run: run}

// The statuses of zrun, as the reference gives them.
const (
	statusUsage = 255
	// statusUnpack is the status when a file does not decompress.
	statusUnpack = 25
	// statusNotFound is the status when the program is not there, and
	// statusCannot when it cannot start.
	statusNotFound = 2
	statusCannot   = 13
	// statusKilled is the status when a signal ended the program.
	statusKilled = 255
)

// formats holds the extensions that zrun knows, and the applet that reads
// each one.
var formats = []struct {
	ext string
	cmd *applet.Command
}{
	{".gz", gzip.Gzip},
	{".Z", gzip.Gzip},
	{".bz2", bzip2.Bzip2},
	{".xz", xz.Xz},
	{".lzma", xz.Xz},
	{".lzo", lzop.Lzop},
	{".zst", zstd.Zstd},
}

// run runs zrun.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, ok := moreutils.Help(inv, applet.Spec{
		Usage: "run COMMAND with a temporary copy of the contents in the place of each " +
			"argument that ends in .gz, .Z, .bz2, .xz, .lzma, .lzo or .zst",
		Operands:      "COMMAND ARG...",
		StopAtOperand: true,
	}); ok {
		return res
	}
	if len(inv.Args) < 3 {
		fmt.Fprintln(inv.Stderr, "Usage: zrun <command> <args>")
		return applet.Exit(statusUsage)
	}
	var temps []string
	defer func() {
		for _, name := range temps {
			_ = moreutils.Remove(inv, name)
		}
	}()
	argv := []string{inv.Args[1]}
	for _, arg := range inv.Args[2:] {
		cmd, base := format(arg)
		if cmd == nil {
			argv = append(argv, arg)
			continue
		}
		// The files are copies, so a signal can remove them until the end.
		name, f, _, err := moreutils.TempFile(inv, "", "-"+base)
		if err != nil {
			inv.Errorf("cannot make a temporary file: %s", applet.ErrorText(err))
			return applet.Exit(statusNotFound)
		}
		temps = append(temps, name)
		child := *inv
		child.Args = []string{cmd.Name, "-d", "-c", "--", arg}
		child.Applet, child.Direct, child.Whole, child.Descriptors = cmd.Name, false, false, nil
		child.Stdout = f
		res := cmd.Run(ctx, &child)
		cerr := f.Close()
		switch {
		case ctx.Err() != nil:
			return applet.Canceled(ctx)
		case res.Status != 0:
			inv.Errorf("preprocessing for %s terminated with code %d", moreutils.Shown(inv, 2, arg), res.Status)
			return applet.Exit(statusUnpack)
		case cerr != nil:
			inv.Errorf("%s: %s", name, applet.ErrorText(cerr))
			return applet.Exit(statusUnpack)
		}
		argv = append(argv, moreutils.Argument(inv, name))
	}
	// The terminal gives Ctrl-C to the program too. zrun waits for its end,
	// and then removes the files.
	_, stop := inv.WatchSignals(inv.Unignored(applet.SIGINT, applet.SIGQUIT)...)
	defer stop()
	res, err := moreutils.Run(ctx, inv, argv)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s: %s", moreutils.Shown(inv, 2, argv[0]), moreutils.RunErrorText(err))
		if errors.Is(err, fs.ErrNotExist) {
			return applet.Exit(statusNotFound)
		}
		return applet.Exit(statusCannot)
	case res.Signal != 0:
		inv.Errorf("%s terminated abnormally: %d", moreutils.Shown(inv, 2, argv[0]), int(res.Signal))
		return applet.Exit(statusKilled)
	}
	return res
}

// format returns the applet that reads the file arg, and the last part of
// its name without the extension. It returns nil for a file that is not
// compressed.
func format(arg string) (*applet.Command, string) {
	for _, f := range formats {
		if name, ok := strings.CutSuffix(arg, f.ext); ok {
			return f.cmd, name[strings.LastIndexByte(name, '/')+1:]
		}
	}
	return nil, ""
}
