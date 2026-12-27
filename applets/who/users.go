package who

import (
	"bufio"
	"context"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/utmp"
)

// Users is the applet users.
var Users = &applet.Command{Name: "users", Run: runUsers}

// runUsers runs users. It writes the names of the users who are logged in,
// in sorted order, on one line.
func runUsers(ctx context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the names of the users who are logged in",
		Operands: "[FILE]",
	})
	if !ok {
		return res
	}
	if len(operands) > 1 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[1]))
	}
	recs, err := readUtmp(ctx, inv, operands, utmp.UserOnly)
	if err != nil {
		return applet.Canceled(ctx)
	}
	names := make([]string, len(recs))
	for i := range recs {
		names[i] = strings.TrimRight(recs[i].User, " ")
	}
	slices.Sort(names)
	out := bufio.NewWriter(inv.Stdout)
	for i, name := range names {
		out.WriteString(name)
		if i < len(names)-1 {
			out.WriteByte(' ')
		} else {
			out.WriteByte('\n')
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
