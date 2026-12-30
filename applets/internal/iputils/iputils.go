// Package iputils holds what the applets that follow iputils share: ping and
// tracepath (W256, W333).
package iputils

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// Number reads the number s from lo to hi, as strtol of C reads it. A bad
// one gives a message and an [applet.Stop] with the status 1.
func Number(inv *applet.Invocation, s string, lo, hi int64) (int64, error) {
	digits := strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(digits, 10, 64)
	var text string
	switch {
	case errors.Is(err, strconv.ErrRange):
		text = ": Numerical result out of range"
	case err != nil:
	case n < lo || n > hi:
		text = fmt.Sprintf(": out of range: %d <= value <= %d", lo, hi)
	default:
		return n, nil
	}
	_, _ = fmt.Fprintf(inv.Stderr, "%s: invalid argument: '%s'%s\n", inv.Name(), applet.SafeText(s), text)
	return 0, &applet.Stop{Status: 1}
}
