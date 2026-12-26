// Package lsof is the applet lsof, which follows lsof 4.99.7 (D47, D51). It
// lists the open files of the processes: their folders, programs, maps and
// descriptors. The package openfiles reads them, and the part SocketTable of
// the host gives the sockets.
package lsof

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/sockets"
)

// Lsof is the applet lsof.
var Lsof = &applet.Command{Name: "lsof", Run: run}

// usageText is the usage, in the words of hail.
const usageText = `Usage: lsof [-abhHJjlnNOPQRtUvVwX] [-c COMMAND] [+c WIDTH] [+d FOLDER] [+D FOLDER]
            [-d LIST] [+|-f[gG]] [-F [FIELDS]] [-g [LIST]] [-i [ADDRESS]] [-K [i]]
            [+|-L [COUNT]] [-o [DIGITS]] [-p LIST] [+|-r [SECONDS[cCOUNT][mFORMAT]]]
            [-s [tcp:STATES]] [-S [SECONDS]] [-T [qs]] [-u LIST] [-x [fl]] [--] [NAME]...
`

// helpText explains the options, in the words of hail.
const helpText = `List the open files of the processes. NAME selects a file, or each file of the
file system that is mounted at NAME. A file is listed when one option selects it.

  -a            list only what every option selects
  -b            do not look at the paths of files, which can wait for a server
  -c COMMAND    select the commands that start with COMMAND, or match /REGEX/[bix]
  +c WIDTH      show at most WIDTH characters of a command, or all for 0
  -d LIST       select the descriptors, such as cwd,txt,0-2
  +d FOLDER     select a folder and what is in it
  +D FOLDER     select a folder and everything below it
  -F [FIELDS]   write fields for another program, see -F?
  +f, -f        take each NAME as a file system, or as a file
  +fg, +fG      show the flags of the open files as names, or as numbers
  -g [LIST]     show the groups of processes, and select those in LIST
  -H            show sizes with a unit
  -i [ADDRESS]  select the sockets of IP, as in 4TCP@localhost:80,443
  -J, -j        write JSON, as one object or as one object for each file
  -K, -Ki       list the threads, or leave them out
  -l            show the numbers of users
  +L [COUNT]    show the count of links, and select files with fewer than COUNT
  -n, -P        show the numbers of hosts, and of ports
  -N            select the files of NFS
  -o [DIGITS]   show offsets, in base 10 up to DIGITS digits
  -p LIST       select the processes
  -Q            do not fail when something is not found
  -r SECONDS    repeat the listing, COUNT times with cCOUNT
  +r SECONDS    repeat the listing until it is empty
  -R            show the parents of the processes
  -s            show sizes
  -s tcp:LIST   select the states of TCP
  -t            write only the numbers of the processes
  -T [qs]       show the queues and the state of sockets, or neither
  -u LIST       select the users
  -U            select the sockets of the kind unix
  -V            say what was not found
  -w            write no warnings
  -x [fl]       let +d and +D cross file systems and links
  -X            do not read the sockets of TCP and UDP

A ^ before an item of -c, -d, -g, -p, -s or -u leaves the item out.
`

// moreHelp ends the messages about the command line.
const moreHelp = "Use the option -h for more help.\n"

// run runs lsof.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	names := sockets.NewNames(inv)
	o, err := parse(ctx, inv, names)
	switch {
	case errors.Is(err, errHelp):
		io.WriteString(inv.Stderr, usageText+helpText)
		return applet.Exit(0)
	case errors.Is(err, errVersion):
		inv.WriteVersion()
		return applet.Exit(0)
	case errors.Is(err, errFields):
		io.WriteString(inv.Stderr, fieldHelp)
		return applet.Exit(0)
	case errors.Is(err, errUsage):
		io.WriteString(inv.Stderr, usageText+moreHelp)
		return applet.Exit(1)
	case err != nil:
		return applet.Exit(1)
	}
	g, err := newGatherer(inv, o, names)
	if err != nil {
		inv.Error(err)
		return applet.Exit(1)
	}
	items, ok := g.operands()
	if len(o.names) > 0 && len(items) == 0 && len(o.folders) == 0 {
		return applet.Exit(status(o, false))
	}
	if o.noInet && len(o.inet) > 0 {
		inv.Errorf("-i is useless when -X is specified.")
		io.WriteString(inv.Stderr, usageText+moreHelp)
		return applet.Exit(1)
	}
	g.search = newIndex(append(items, o.folders...))
	p := &printer{g: g, o: o, out: bufio.NewWriter(inv.Stdout), utf8: inv.UTF8()}
	ever := false
	for n := 1; ; n++ {
		g.reset()
		list, err := g.gather(ctx)
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		p.print(ctx, list)
		ever = ever || len(list) > 0
		if o.repeat && (len(list) > 0 || !o.untilNone) {
			if err := p.marker(inv); err != nil {
				inv.Error(err)
				return applet.Exit(1)
			}
		}
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if err := p.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		g.reportMissing()
		if !o.repeat || o.untilNone && len(list) == 0 || o.cycles == n {
			break
		}
		if err := inv.Sleep(ctx, o.delay); err != nil {
			return applet.Canceled(ctx)
		}
	}
	if o.repeat && o.untilNone {
		return applet.Exit(status(o, ever))
	}
	found := g.report(p.out)
	if err := p.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status(o, ok && found))
}

// status returns the exit status of a search that found everything when ok is
// true.
func status(o *options, ok bool) int {
	if ok || o.quietSearch {
		return 0
	}
	return 1
}

// marker writes the line after a listing of -r.
func (p *printer) marker(inv *applet.Invocation) error {
	o := p.o
	text := "======="
	switch {
	case o.hasMarker:
		s, err := date.String(inv.Now().In(inv.Zone()), o.marker)
		if err != nil {
			return fmt.Errorf("formatting the marker of -r: %w", err)
		}
		if text = escape(s, p.utf8, false); o.fields != "" {
			text = "m" + text
		}
	case o.json || o.jsonLines:
		return nil
	case o.fields != "":
		text = "m"
	}
	p.out.WriteString(text)
	if o.fields != "" && o.nul {
		p.out.WriteByte(0)
	}
	p.out.WriteByte('\n')
	return nil
}

// reset forgets what the last listing found.
func (g *gatherer) reset() {
	o := g.o
	for _, set := range []*idSet{&o.pids, &o.pgids, &o.uids} {
		for _, i := range set.list {
			i.found = false
		}
	}
	for _, c := range o.commands {
		c.found = false
	}
	for _, s := range o.inet {
		s.found = false
	}
	for _, s := range o.states {
		s.found = false
	}
	for _, it := range g.search.items {
		it.found = false
	}
	g.foundNFS, g.foundTasks = false, false
}

// report reports whether the listing found everything that the options name.
// With -V, it writes each thing that it did not find.
func (g *gatherer) report(out io.Writer) bool {
	o, ok := g.o, true
	missing := func(format string, args ...any) {
		ok = false
		if o.verbose {
			fmt.Fprintln(out, "lsof: "+g.safe(fmt.Sprintf(format, args...)))
		}
	}
	for _, c := range slices.Backward(o.commands) {
		if !c.found && c.re == nil {
			missing("command not located: %s", c.text)
		}
	}
	for _, c := range slices.Backward(o.commands) {
		if !c.found && c.re != nil {
			missing("no command found for regex: %s", c.text)
		}
	}
	// The order is that of lsof: files, file systems, and the files of folders.
	all := g.search.items
	named := all[:len(all)-len(o.folders)]
	for i, items := range [][]*item{named, named, all[len(named):]} {
		for _, it := range items {
			switch {
			case it.found || it.whole != (i == 1):
			case it.whole:
				missing("no file system use located: %s", it.name)
			default:
				missing("no file use located: %s", it.name)
			}
		}
	}
	bare, found := false, false
	for _, s := range slices.Backward(o.inet) {
		switch {
		case s.empty() && s.proto == "":
			bare, found = true, found || s.found
		case !s.found:
			missing("Internet address not located: %s", s.text)
		}
	}
	if bare && !found {
		missing("no Internet files located")
	}
	for _, s := range o.states {
		if !s.found && !s.not {
			missing("TCP state not located: %s", s.name)
		}
	}
	if o.nfs && !g.foundNFS {
		missing("no NFS files located")
	}
	for _, i := range o.pids.list {
		if !i.found && !i.not {
			missing("process ID not located: %d", i.n)
		}
	}
	if o.tasksOnly && !g.foundTasks {
		missing("no tasks located")
	}
	for _, i := range o.pgids.list {
		if !i.found && !i.not {
			missing("process group ID not located: %d", i.n)
		}
	}
	for _, i := range o.uids.list {
		switch {
		case i.found || i.not:
		case i.name != "":
			missing("login name (UID %d) not located: %s", i.n, i.name)
		default:
			missing("user ID not located: %d", i.n)
		}
	}
	return ok
}
