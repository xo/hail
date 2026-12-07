// Package yes is the applet yes, which follows yes of GNU coreutils (D47,
// D51). It writes its operands, or "y", on a line, again and again, until
// the write fails or the context ends.
package yes

import (
	"context"
	"strings"

	"github.com/xo/hail/applet"
)

// Yes is the applet yes.
var Yes = &applet.Command{Name: "yes", Run: run}

// bufSize is the least size of the block that yes writes at once.
const bufSize = 8 * 1024

// run runs yes.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	words, res, ok := inv.Parse(applet.Spec{
		Usage:    "write a line with the strings, or y, again and again",
		Operands: "[STRING]...",
	})
	if !ok {
		return res
	}
	line := "y\n"
	if len(words) > 0 {
		line = strings.Join(words, " ") + "\n"
	}
	// Fill a block with whole lines, so that each write gives many lines.
	n := 1
	if len(line) < bufSize {
		n = bufSize / len(line)
	}
	buf := []byte(strings.Repeat(line, n))
	for ctx.Err() == nil {
		if _, err := inv.Stdout.Write(buf); err != nil {
			return inv.WriteError(err)
		}
	}
	return applet.Canceled(ctx)
}
