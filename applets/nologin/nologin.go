// Package nologin is the applet nologin, which follows nologin of
// util-linux (D47, D51). It refuses a login politely: it prints
// /etc/nologin.txt, or a line of its own, and fails.
package nologin

import (
	"context"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Nologin is the applet nologin.
var Nologin = &applet.Command{Name: "nologin", Run: run}

// message is the line that nologin prints without /etc/nologin.txt.
const message = "This account is currently not available.\n"

// run runs nologin.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	ignore := func(*ox.Context, string) {}
	none := func(*ox.Context) {}
	_, res, ok := inv.Parse(applet.Spec{
		Usage:        "refuse a login politely",
		HelpShort:    "h",
		VersionShort: "V",
		LongOptions: []string{"command", "init-file", "interactive", "login", "noprofile",
			"norc", "posix", "rcfile", "restricted", "help", "version"},
		Flags: ox.Flags().
			Var("command", "do nothing, as su -c does", ox.HookT, ox.Default(ignore), ox.Short("c"), ox.Spec("COMMAND")).
			Var("init-file", "ignored, as the shells take it", ox.HookT, ox.Default(ignore), ox.Spec("FILE")).
			Hook("interactive", "ignored", none, ox.Short("i")).
			Hook("login", "ignored", none, ox.Short("l")).
			Hook("noprofile", "ignored", none).
			Hook("norc", "ignored", none).
			Hook("posix", "ignored", none).
			Var("rcfile", "ignored", ox.HookT, ox.Default(ignore), ox.Spec("FILE")).
			Hook("restricted", "ignored", none, ox.Short("r")),
	})
	if !ok {
		return res
	}
	f, err := inv.Open("/etc/nologin.txt")
	if err != nil {
		if _, err := io.WriteString(inv.Stdout, message); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(1)
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	for {
		if ctx.Err() != nil {
			break
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			if _, err := inv.Stdout.Write(buf[:n]); err != nil {
				return inv.WriteError(err)
			}
		}
		if rerr != nil {
			break
		}
	}
	return applet.Exit(1)
}
