package who

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/ox"
)

// Pinky is the applet pinky.
var Pinky = &applet.Command{Name: "pinky", Run: runPinky}

// pinkyOptions holds what the flags of pinky ask for.
type pinkyOptions struct {
	long        bool
	noIdle      bool
	noHeading   bool
	noFullname  bool
	noWhere     bool
	noProject   bool
	noPlan      bool
	noHomeShell bool
}

// runPinky runs pinky, a small finger: a line for each user who is logged
// in, or with -l a report on each user that it names.
func runPinky(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o pinkyOptions
	set := func(f func()) func(*ox.Context) { return func(*ox.Context) { f() } }
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write what is known about users",
		Operands: "[USER]...",
		Flags: ox.Flags().
			Hook("l", "write the long format for the USERs", set(func() { o.long = true }), ox.Short("l"), ox.ShortOnly()).
			Hook("b", "leave out the home folder and the shell in the long format", set(func() { o.noHomeShell = true }), ox.Short("b"), ox.ShortOnly()).
			Hook("h", "leave out the project file in the long format", set(func() { o.noProject = true }), ox.Short("h"), ox.ShortOnly()).
			Hook("p", "leave out the plan file in the long format", set(func() { o.noPlan = true }), ox.Short("p"), ox.ShortOnly()).
			Hook("s", "write the short format, the default", set(func() { o.long = false }), ox.Short("s"), ox.ShortOnly()).
			Hook("f", "leave out the line of headings in the short format", set(func() { o.noHeading = true }), ox.Short("f"), ox.ShortOnly()).
			Hook("w", "leave out the full name in the short format", set(func() { o.noFullname = true }), ox.Short("w"), ox.ShortOnly()).
			Hook("i", "leave out the full name and the remote host in the short format", set(func() { o.noFullname, o.noWhere = true, true }), ox.Short("i"), ox.ShortOnly()).
			Hook("q", "leave out the full name, the remote host and the idle time in the short format", set(func() { o.noFullname, o.noWhere, o.noIdle = true, true, true }), ox.Short("q"), ox.ShortOnly()).
			Hook("lookup", "look up the canonical name of each host", set(func() {})),
	})
	if !ok {
		return res
	}
	out := bufio.NewWriter(inv.Stdout)
	if o.long {
		if len(operands) == 0 {
			return inv.Usage(1, "no username specified; at least one must be specified when using -l")
		}
		for _, name := range operands {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			longEntry(inv, out, &o, name)
		}
	} else {
		recs, err := utmp.Read(ctx, inv, utmp.Path, utmp.UserOnly)
		if err != nil {
			return applet.Canceled(ctx)
		}
		shortPinky(inv, out, &o, recs, operands)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// shortPinky writes the heading and a line for each record of a user, or
// of a user that names holds when it is not empty.
func shortPinky(inv *applet.Invocation, out *bufio.Writer, o *pinkyOptions, recs []utmp.Record, names []string) {
	format := newTimeFormat(inv)
	if !o.noHeading {
		fmt.Fprintf(out, "%-8s", "Login")
		if !o.noFullname {
			fmt.Fprintf(out, " %-19s", "Name")
		}
		fmt.Fprintf(out, " %-9s", " TTY")
		if !o.noIdle {
			fmt.Fprintf(out, " %-6s", "Idle")
		}
		fmt.Fprintf(out, " %-*s", format.width, "When")
		if !o.noWhere {
			out.WriteString(" Where")
		}
		out.WriteByte('\n')
	}
	var now int64
	for i := range recs {
		r := &recs[i]
		if len(names) > 0 && !contains(names, r.User) {
			continue
		}
		t := statLine(inv, r.Line)
		mesg := byte('?')
		if t.ok {
			mesg = '*'
			if t.writable {
				mesg = ' '
			}
		}
		pad8(out, r.User)
		if !o.noFullname {
			if u, err := lookup(inv, r.User); err == nil {
				fmt.Fprintf(out, " %-19.19s", fullName(u.Gecos, u.Name))
			} else {
				fmt.Fprintf(out, " %19s", "        ???")
			}
		}
		out.WriteByte(' ')
		out.WriteByte(mesg)
		pad8(out, r.Line)
		if !o.noIdle {
			idle := "?????"
			if t.ok && t.atime != 0 {
				if now == 0 {
					now = inv.Now().Unix()
				}
				idle = pinkyIdle(now - t.atime)
			}
			fmt.Fprintf(out, " %-6s", idle)
		}
		out.WriteString(" " + format.of(inv, r.Sec))
		if !o.noWhere && r.Host != "" {
			out.WriteString(" " + r.Host)
		}
		out.WriteByte('\n')
	}
}

// contains reports whether names holds name.
func contains(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// pad8 writes s in a column of 8, or whole when it is longer.
func pad8(out *bufio.Writer, s string) {
	fmt.Fprintf(out, "%-8s", s)
}

// pinkyIdle returns the idle time secs as pinky writes it: blank under a
// minute, hours and minutes under a day, and days with a "d" otherwise.
func pinkyIdle(secs int64) string {
	switch {
	case secs < 60:
		return "     "
	case secs < 24*60*60:
		return fmt.Sprintf("%02d:%02d", secs/3600, secs%3600/60)
	}
	return strconv.FormatInt(secs/(24*60*60), 10) + "d"
}

// fullName returns the full name of a user from the field gecos: the part
// before the first comma, with each "&" replaced by the name of the user
// with its first letter in upper case.
func fullName(gecos, name string) string {
	gecos, _, _ = strings.Cut(gecos, ",")
	if !strings.Contains(gecos, "&") {
		return gecos
	}
	upper := name
	if upper != "" && upper[0] >= 'a' && upper[0] <= 'z' {
		upper = string(upper[0]-'a'+'A') + upper[1:]
	}
	return strings.ReplaceAll(gecos, "&", upper)
}

// longEntry writes the long report on the user name.
func longEntry(inv *applet.Invocation, out *bufio.Writer, o *pinkyOptions, name string) {
	fmt.Fprintf(out, "Login name: %-28sIn real life: ", name)
	u, err := lookup(inv, name)
	if err != nil {
		out.WriteString(" ???\n")
		return
	}
	out.WriteString(" " + fullName(u.Gecos, u.Name) + "\n")
	if !o.noHomeShell {
		fmt.Fprintf(out, "Directory: %-29sShell:  %s\n", u.Home, u.Shell)
	}
	if !o.noProject {
		catFile(inv, out, "Project: ", u.Home, ".project")
	}
	if !o.noPlan {
		catFile(inv, out, "Plan:\n", u.Home, ".plan")
	}
	out.WriteByte('\n')
}

// catFile writes the file name in the folder home after header, when it
// can be opened.
func catFile(inv *applet.Invocation, out *bufio.Writer, header, home, name string) {
	p := home
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	f, err := inv.Open(p + name)
	if err != nil {
		return
	}
	defer f.Close()
	out.WriteString(header)
	_, _ = io.Copy(out, f)
}

// lookup finds the user name in the database of users of inv.
func lookup(inv *applet.Invocation, name string) (applet.User, error) {
	if inv.Host.Users == nil {
		return applet.User{}, applet.ErrNotFound
	}
	return inv.Host.Users.LookupUser(name, 0, false)
}
