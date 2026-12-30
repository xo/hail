// Package clear is the applet clear, which follows clear of ncurses (D47,
// D51). It writes the string of the terminfo entry of the terminal that
// clears the screen, and the one that clears the scrollback.
package clear

import (
	"bufio"
	"context"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/ttyset"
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
		term = tinfo.Term(inv)
		if _, ok := inv.Env.Lookup("TERM"); !ok && term == "" {
			_, _ = inv.Stderr.Write([]byte("TERM environment variable not set.\n"))
			return applet.Exit(1)
		}
	}
	tty, closer, err := ttyset.Open(inv, false)
	if err != nil {
		return inv.WriteError(err)
	}
	defer closer()
	ti, err := tinfo.Setup(inv, term, tty.Size())
	if err != nil {
		tinfo.WriteError(inv, term, err)
		return applet.Exit(1)
	}
	lines := max(ti.Nums[terminfo.Lines], 1)
	out := bufio.NewWriter(inv.Stdout)
	wipe := ti.Strings[terminfo.ClearScreen]
	_ = tinfo.Puts(out, ti, string(wipe), lines, tty.Baud())
	if !keep {
		_ = tinfo.Puts(out, ti, tinfo.Ext(ti, "E3"), lines, tty.Baud())
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if wipe == nil {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}
