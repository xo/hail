// Package clear is the applet clear, which follows clear of ncurses (D47,
// D51). It writes the string of the terminfo entry of the terminal that
// clears the screen, and the one that clears the scrollback.
package clear

import (
	"bufio"
	"context"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Clear is the applet clear.
var Clear = &applet.Command{Name: "clear", Run: run}

// run runs clear.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var term string
	var keep bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "clear the screen of the terminal",
		VersionShort: "V",
		Flags: ox.Flags().
			String("term", "use the terminal TYPE, not $TERM", ox.Short("T"), ox.Spec("TYPE"), ox.ShortOnly(), ox.Bind(&term)).
			Bool("keep", "keep the scrollback", ox.Short("x"), ox.ShortOnly(), ox.Bind(&keep)),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "")
	}
	if term == "" {
		v, ok := inv.Env.Lookup("TERM")
		if !ok {
			_, _ = inv.Stderr.Write([]byte("TERM environment variable not set.\n"))
			return applet.Exit(1)
		}
		term = v
	}
	ti, err := tinfo.Load(inv, term)
	if err != nil {
		_, _ = inv.Stderr.Write([]byte("'" + term + "': unknown terminal type.\n"))
		return applet.Exit(1)
	}
	s := tinfo.String(ti, terminfo.ClearScreen)
	if s == "" {
		return applet.Exit(1)
	}
	if !keep {
		s += tinfo.Ext(ti, "E3")
	}
	out := bufio.NewWriter(inv.Stdout)
	if _, err := ti.Puts(out, s, 1, 0); err != nil {
		return inv.WriteError(err)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
