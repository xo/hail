package ls

import (
	"fmt"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	dt "github.com/xo/hail/applets/internal/date"
)

// sixMonths is half of the mean Gregorian year. A time within it before
// now is recent, and ls shows its hour in place of its year.
const sixMonths = 31556952 / 2 * time.Second

// timeStyles are the named styles of --time-style.
var timeStyles = []string{"full-iso", "long-iso", "iso", "locale"}

// timeFormat holds the formats of the times of -l: old for a time that is
// not recent, and recent.
type timeFormat struct {
	old, recent string
}

// parseTimeStyle reads the style s of --time-style or TIME_STYLE. posix is
// true in the C or POSIX locale, where a style that starts with posix- is
// the style locale. It writes the error of a bad style, and returns false
// for ok. try is true when the line that points to --help follows the
// error.
func parseTimeStyle(inv *applet.Invocation, s string, posix bool) (f timeFormat, ok, try bool) {
	locale := timeFormat{old: "%b %e  %Y", recent: "%b %e %H:%M"}
	for strings.HasPrefix(s, "posix-") {
		if posix {
			return locale, true, false
		}
		s = s[len("posix-"):]
	}
	if t, plus := strings.CutPrefix(s, "+"); plus {
		old, recent, two := strings.Cut(t, "\n")
		if !two {
			return timeFormat{old: t, recent: t}, true, false
		}
		if strings.Contains(recent, "\n") {
			inv.Errorf("invalid time style format %s", inv.Quote(t))
			return timeFormat{}, false, false
		}
		return timeFormat{old: old, recent: recent}, true, false
	}
	switch i := argmatch.Match(s, timeStyles, nil); i {
	case 0:
		return timeFormat{old: "%Y-%m-%d %H:%M:%S.%N %z", recent: "%Y-%m-%d %H:%M:%S.%N %z"}, true, false
	case 1:
		return timeFormat{old: "%Y-%m-%d %H:%M", recent: "%Y-%m-%d %H:%M"}, true, false
	case 2:
		return timeFormat{old: "%Y-%m-%d ", recent: "%m-%d %H:%M"}, true, false
	case 3:
		return locale, true, false
	default:
		what := "invalid"
		if i == -2 {
			what = "ambiguous"
		}
		inv.Errorf("%s argument %s for %s", what, inv.Quote(s), inv.Quote("time style"))
		var b strings.Builder
		b.WriteString("Valid arguments are:\n")
		for _, w := range timeStyles {
			fmt.Fprintf(&b, "  - [posix-]%s\n", w)
		}
		// GNU writes these quotes as they are, in every locale.
		b.WriteString("  - +FORMAT (e.g., +%H:%M) for a 'date'-style format\n")
		_, _ = fmt.Fprint(inv.Stderr, b.String())
		return timeFormat{}, false, true
	}
}

// format returns the time t, in the zone loc, as -l shows it beside the
// time now.
func (f timeFormat) format(t, now time.Time, loc *time.Location) string {
	layout := f.old
	if t.After(now.Add(-sixMonths)) && !t.After(now) {
		layout = f.recent
	}
	s, err := dt.String(t.In(loc), layout)
	if err != nil {
		return "?"
	}
	return s
}
