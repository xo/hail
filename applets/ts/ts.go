// Package ts is the applet ts, which follows ts of moreutils (D47, D51). It
// puts a timestamp in front of each line of its input. With -r it turns the
// timestamps in the input into the time since then, or into another
// format.
package ts

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/ox"
)

// Ts is the applet ts.
var Ts = &applet.Command{Name: "ts", Run: run}

// usage is the line that ts writes after an error of its arguments.
const usage = "usage: ts [-r] [-i | -s] [-m] [format]\n"

// usageStatus is the status of an error of the arguments. ts ends with die
// of Perl, which gives 255.
const usageStatus = 255

// options holds the flags of ts.
type options struct {
	rel, inc, since bool
	format          string
	hasFormat       bool
}

// run runs ts.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	// --help and --version are the texts of hail (D53). ts itself refuses
	// them as unknown options.
	if len(inv.Args) == 2 && (inv.Args[1] == "--help" || inv.Args[1] == "--version") {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "put a timestamp in front of each line of the standard input",
			Operands: "[FORMAT]",
			Flags: ox.Flags().
				Bool("r", "turn the timestamps in the input into the time since then, or into FORMAT", ox.Short("r"), ox.ShortOnly()).
				Bool("i", "write the time since the last line", ox.Short("i"), ox.ShortOnly()).
				Bool("s", "write the time since the start", ox.Short("s"), ox.ShortOnly()).
				Bool("m", "use the monotonic clock for -i and -s", ox.Short("m"), ox.ShortOnly()),
		})
		return res
	}
	o, ok := parseArgs(inv)
	if !ok {
		_, _ = io.WriteString(inv.Stderr, usage)
		return applet.Exit(usageStatus)
	}
	loc := inv.Zone()
	in := bufio.NewReader(inv.Stdin)
	start := inv.Now()
	last := start
	for {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		line, err := in.ReadString('\n')
		if line != "" {
			var out string
			if o.rel {
				out = relative(line, o, inv.Now(), loc)
			} else {
				now := inv.Now()
				var stamp string
				switch {
				case o.inc:
					stamp = formatTime(time.Unix(0, 0).UTC().Add(now.Sub(last)), o.format)
					last = now
				case o.since:
					stamp = formatTime(time.Unix(0, 0).UTC().Add(now.Sub(start)), o.format)
				default:
					stamp = formatTime(now.In(loc), o.format)
				}
				out = stamp + " " + line
			}
			// ts writes each line at once, so that a pipeline sees it.
			if _, werr := io.WriteString(inv.Stdout, out); werr != nil {
				return inv.WriteError(werr)
			}
		}
		if err == io.EOF {
			return applet.Exit(0)
		}
		if err != nil {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.Name(), applet.ErrorText(err))
			return applet.Exit(1)
		}
	}
}

// parseArgs reads the arguments as Getopt::Long of Perl reads them for ts:
// the flags -r, -i, -s and -m, each with one dash or two, in any place
// unless POSIXLY_CORRECT is set, and one format. It writes each unknown
// flag to the standard error, and returns false after an error.
func parseArgs(inv *applet.Invocation) (options, bool) {
	var o options
	var operands []string
	ok := true
	args := inv.Args[1:]
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			operands = append(operands, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			if posix {
				operands = append(operands, args[i:]...)
				break
			}
			operands = append(operands, a)
			continue
		}
		name := strings.TrimPrefix(a[1:], "-")
		name, _, value := strings.Cut(name, "=")
		var flag *bool
		switch strings.ToLower(name) {
		case "r":
			flag = &o.rel
		case "i":
			flag = &o.inc
		case "s":
			flag = &o.since
		case "m":
			// -m reads the monotonic clock for -i and -s. The clock of
			// the invocation already gives the monotonic time to
			// time.Time.Sub.
			flag = new(bool)
		}
		switch {
		case flag == nil:
			fmt.Fprintf(inv.Stderr, "Unknown option: %s\n", strings.ToLower(name))
			ok = false
		case value:
			fmt.Fprintf(inv.Stderr, "Option %s does not take an argument\n", strings.ToLower(name))
			ok = false
		default:
			*flag = true
		}
	}
	if !ok || len(operands) > 1 {
		return o, false
	}
	if len(operands) == 1 {
		o.format, o.hasFormat = operands[0], true
	}
	if !o.hasFormat && !o.rel {
		o.format = "%b %d %H:%M:%S"
		if o.inc || o.since {
			o.format = "%H:%M:%S"
		}
	}
	return o, true
}

// formatTime returns the time t in the format format, as strftime of glibc
// gives it, with the conversions %.S, %.s and %.T of ts, which add the
// microseconds to %S, %s and %T. ts replaces them in the text of the
// format before strftime reads it, so "%%.S" gives "%S" and the
// microseconds, as in ts.
func formatTime(t time.Time, format string) string {
	if strings.Contains(format, "%.") {
		micro := fmt.Sprintf(".%06d", t.Nanosecond()/1000)
		format = strings.NewReplacer("%.S", "%S"+micro, "%.s", "%s"+micro, "%.T", "%T"+micro).Replace(format)
	}
	s, err := date.String(t, format)
	if err != nil {
		return format
	}
	return s
}
