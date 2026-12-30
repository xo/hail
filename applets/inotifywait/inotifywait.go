// Package inotifywait is the applet inotifywait, which follows inotifywait of
// inotify-tools (W337). It waits for changes of files, which the part
// Watcher of the host tells: with inotify on Linux, with kqueue on macOS and
// the BSD systems, and with ReadDirectoryChangesW on Windows. The options come
// from the manual, and the output and the messages from runs of the program.
// No code of inotify-tools is in it.
package inotifywait

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Inotifywait is the applet inotifywait.
var Inotifywait = &applet.Command{Name: "inotifywait", Run: run}

// The statuses of inotifywait.
const (
	statusFailure = 1
	statusTimeout = 2
)

// events holds the names of -e with their events. The names of the output are
// the same in upper case.
var events = []struct {
	name string
	mask applet.WatchMask
}{
	{"access", applet.WatchAccess},
	{"modify", applet.WatchModify},
	{"attrib", applet.WatchAttrib},
	{"close_write", applet.WatchCloseWrite},
	{"close_nowrite", applet.WatchCloseNoWrite},
	{"close", applet.WatchCloseWrite | applet.WatchCloseNoWrite},
	{"open", applet.WatchOpen},
	{"moved_from", applet.WatchMovedFrom},
	{"moved_to", applet.WatchMovedTo},
	{"move", applet.WatchMovedFrom | applet.WatchMovedTo},
	{"move_self", applet.WatchMoveSelf},
	{"create", applet.WatchCreate},
	{"delete", applet.WatchDelete},
	{"delete_self", applet.WatchDeleteSelf},
	{"unmount", applet.WatchUnmount},
}

// eventNames returns the names of the events mask with sep between them. An
// event of close has the name CLOSE too, and one of a directory ISDIR.
func eventNames(mask applet.WatchMask, sep string) string {
	var names []string
	for _, e := range events {
		if e.name != "move" && mask&e.mask != 0 {
			names = append(names, strings.ToUpper(e.name))
		}
	}
	if mask&applet.WatchIsDir != 0 {
		names = append(names, "ISDIR")
	}
	return strings.Join(names, sep)
}

// options holds the options of inotifywait.
type options struct {
	monitor, daemon, oneshot bool
	recursive, noFollow      bool
	csv, syslog, noNewline   bool
	quiet                    int
	mask                     applet.WatchMask
	// eventSet is true after -e, even for no event.
	eventSet bool
	format   *string
	timefmt  *string
	timeout  int64
	outfile  string
	fromfile string
	// filters holds the patterns, by the names of their options.
	filters map[string]string
	// exists is "true", "false" or "", and typ the type of --type.
	exists, typ string
	// foreground is true for the copy of hail that -d starts.
	foreground bool
	// fanotify is the name of an option that asks for fanotify.
	fanotify string
}

// waiter is one run of inotifywait.
type waiter struct {
	inv *applet.Invocation
	o   options
	log *sysLog
	// out gets the events.
	out io.Writer
	// skip and only are the patterns of --exclude and --include, or nil.
	skip, only *regex.Regexp
}

// say writes a line about the run, or sends it to the log with -s.
func (w *waiter) say(format string, args ...any) {
	if w.log != nil {
		w.log.send(infoPriority, fmt.Sprintf(format, args...))
		return
	}
	_, _ = io.WriteString(w.inv.Stderr, quotestyle.Message(w.inv, format, args...)+"\n")
}

// fail writes the message of an error, and returns the status of a failure.
func (w *waiter) fail(format string, args ...any) applet.Result {
	if w.log != nil {
		w.log.send(errorPriority, fmt.Sprintf(format, args...))
	} else {
		_, _ = io.WriteString(w.inv.Stderr, quotestyle.Message(w.inv, format, args...)+"\n")
	}
	return applet.Exit(statusFailure)
}

// run runs inotifywait.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	w := &waiter{inv: inv, out: inv.Stdout, o: options{filters: map[string]string{}}}
	operands, res, ok := w.parse()
	if !ok {
		return res
	}
	o := &w.o
	if o.daemon && !o.foreground {
		return w.detach(ctx)
	}
	if o.syslog {
		l, err := openLog(ctx, inv)
		if err != nil {
			return w.fail("Couldn't open the system log: %s", applet.ErrorText(err))
		}
		defer l.close()
		w.log = l
	}
	if o.exists != "" {
		return w.waitExists(ctx, operands[0])
	}
	var paths, except []string
	add := func(p string) {
		if rest, ok := strings.CutPrefix(p, "@"); ok {
			except = append(except, rest)
			return
		}
		paths = append(paths, p)
	}
	for _, p := range operands {
		if p != "" {
			add(p)
		}
	}
	if o.fromfile != "" {
		data, err := w.readList()
		if err != nil {
			return w.fail("Couldn't open %s: %s", o.fromfile, applet.ErrorText(err))
		}
		for p := range strings.Lines(data) {
			add(strings.TrimSuffix(p, "\n"))
		}
	}
	if len(paths) == 0 {
		return w.fail("No files specified to watch!")
	}
	if o.outfile != "" {
		f, err := inv.OpenFile(o.outfile, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o666)
		if err != nil {
			return w.fail("Failed to open output file %s", o.outfile)
		}
		defer f.Close()
		w.out = f
	}
	return w.watch(ctx, paths, except)
}

// readList reads the file of --fromfile.
func (w *waiter) readList() (string, error) {
	in := w.inv.Stdin
	if w.o.fromfile != "-" {
		f, err := w.inv.Open(w.o.fromfile)
		if err != nil {
			return "", err
		}
		defer f.Close()
		in = f
	}
	data, err := io.ReadAll(in)
	return string(data), err
}

// watchFailed writes the error err of the watch of p.
func (w *waiter) watchFailed(p string, err error) applet.Result {
	if errors.Is(err, applet.ErrWatchLimit) {
		return w.fail("Failed to watch %s; upper limit on inotify watches reached!\n"+
			"Please increase the amount of inotify watches allowed per user via `/proc/sys/fs/inotify/max_user_watches'.", p)
	}
	return w.fail("Couldn't watch %s: %s", p, applet.ErrorText(rootCause(err)))
}

// rootCause returns the error of the system inside err.
func rootCause(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}

// watch waits for the events of the files paths, without the directories
// except.
func (w *waiter) watch(ctx context.Context, paths, except []string) applet.Result {
	o := &w.o
	fw, err := w.inv.OpenWatch()
	if err != nil {
		if errors.Is(err, syscall.EMFILE) {
			return w.fail("Couldn't initialize inotify: %s\nTry increasing the value of /proc/sys/fs/inotify/max_user_instances", applet.ErrorText(rootCause(err)))
		}
		return w.fail("Couldn't watch files on this system: %s", applet.ErrorText(err))
	}
	defer fw.Close()
	mask := o.mask
	if !o.eventSet || mask == 0 {
		mask = fw.Knows()&applet.WatchAll | applet.WatchUnmount
	}
	for _, e := range events {
		if e.name != "close" && e.name != "move" && mask&e.mask&applet.WatchAll&^fw.Knows() != 0 {
			return w.fail("This system does not tell the event %s of a file.", e.name)
		}
	}
	if o.quiet == 0 {
		if o.recursive {
			w.say("Setting up watches.  Beware: since -r was given, this may take a while!")
		} else {
			w.say("Setting up watches.")
		}
	}
	t := newTree(w, fw, mask, paths, except)
	for _, p := range paths {
		if p == "" {
			// An empty line of --fromfile names no file.
			return w.watchFailed(p, syscall.ENOENT)
		}
		if err := t.root(p); err != nil {
			var pe *pathError
			if errors.As(err, &pe) {
				p, err = pe.path, pe.err
			}
			return w.watchFailed(p, err)
		}
	}
	if o.quiet == 0 {
		w.say("Watches established.")
	}
	if o.timeout < 0 {
		return w.fail("Negative timeout specified - abort!")
	}
	last := w.inv.Now()
	for {
		// An event that the run does not show leaves the time as it is.
		limit := w.limit()
		if limit > 0 {
			if limit -= w.inv.Now().Sub(last); limit <= 0 {
				return applet.Exit(statusTimeout)
			}
		}
		list, timedOut, err := w.wait(ctx, fw, limit)
		switch {
		case timedOut:
			return applet.Exit(statusTimeout)
		case ctx.Err() != nil:
			return applet.Canceled(ctx)
		case err != nil:
			return w.fail("%s", applet.ErrorText(err))
		}
		for _, e := range list {
			st, done, err := w.event(t, e)
			if err != nil {
				return w.inv.WriteError(err)
			}
			if done && !o.monitor {
				return applet.Exit(st)
			}
			if done {
				last = w.inv.Now()
			}
		}
	}
}

// limit returns the time of -t, or 0 for none.
func (w *waiter) limit() time.Duration {
	const most = int64(1<<63-1) / int64(time.Second)
	return time.Duration(min(w.o.timeout, most)) * time.Second
}

// wait waits for events, at most d when d is not 0.
func (w *waiter) wait(ctx context.Context, fw applet.FileWatch, d time.Duration) (list []applet.WatchEvent, timedOut bool, err error) {
	if d <= 0 {
		list, err = fw.Wait(ctx)
		return list, false, err
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := applet.Go(func() {
		if w.inv.Sleep(wctx, d) == nil {
			cancel()
		}
	})
	list, err = fw.Wait(wctx)
	timedOut = err != nil && ctx.Err() == nil && errors.Is(err, context.Canceled)
	cancel()
	if perr := timer.Wait(); perr != nil {
		return nil, false, perr
	}
	return list, timedOut, err
}

// event writes the event e. done is true when the event ends a run without -m,
// with the status st.
func (w *waiter) event(t *tree, e applet.WatchEvent) (st int, done bool, err error) {
	if e.Mask&applet.WatchOverflow != 0 {
		// The events that the system dropped can hold the one that the caller
		// waits for, so the loss ends a run without -m.
		w.fail("The queue of events was full, and events were lost.")
		t.again()
		return statusFailure, true, nil
	}
	dir, name, ok := t.place(e)
	if !ok {
		return 0, false, nil
	}
	if t.hidden(dir) {
		return 0, false, nil
	}
	t.follow(e, dir, name)
	if e.Mask&applet.WatchIgnored != 0 {
		// The watch ended. This is an event that nobody asked for.
		t.forget(e.ID)
		return statusFailure, true, nil
	}
	if e.Mask&t.mask == 0 && e.Mask&applet.WatchUnmount == 0 {
		return 0, false, nil
	}
	if !w.wanted(dir + name) {
		return 0, false, nil
	}
	if w.o.quiet < 2 {
		if _, err := io.WriteString(w.out, w.line(e, dir, name)); err != nil {
			return 0, false, err
		}
	}
	if e.Mask&t.mask == 0 {
		return statusFailure, true, nil
	}
	return 0, true, nil
}

// wanted reports whether the patterns of --exclude and --include take the
// path p. A search that takes too many steps matches.
func (w *waiter) wanted(p string) bool {
	if w.skip != nil {
		if m, err := w.skip.Match(p); err != nil || m {
			return err != nil
		}
	}
	if w.only != nil {
		m, err := w.only.Match(p)
		return err != nil || m
	}
	return true
}

// shown returns the name s for the output. A terminal gets no control
// character of a name (D82).
func (w *waiter) shown(s string) string {
	if w.o.outfile != "" {
		return s
	}
	return quotestyle.Terminal(w.inv, 1, s)
}

// line returns the line of the event e of the file name in dir.
func (w *waiter) line(e applet.WatchEvent, dir, name string) string {
	dir, name = w.shown(dir), w.shown(name)
	switch {
	case w.o.csv:
		return csvField(dir) + "," + csvField(eventNames(e.Mask, ",")) + "," + csvField(name) + "\n"
	case w.o.format == nil:
		return dir + " " + eventNames(e.Mask, ",") + " " + name + "\n"
	}
	var b strings.Builder
	f := *w.o.format
	for i := 0; i < len(f); i++ {
		if f[i] != '%' || i+1 == len(f) {
			b.WriteByte(f[i])
			continue
		}
		i++
		switch c := f[i]; c {
		case '%':
			b.WriteByte('%')
		case 'w':
			b.WriteString(dir)
		case 'f':
			b.WriteString(name)
		case 'e':
			b.WriteString(eventNames(e.Mask, ","))
		case 'c':
			b.WriteString(strconv.FormatUint(uint64(e.Cookie), 16))
		case '0':
			b.WriteByte(0)
		case 'n':
			b.WriteByte('\n')
		case 'T':
			if w.o.timefmt != nil {
				// A format that the applet cannot use was refused at the
				// start.
				s, _ := date.String(w.inv.Now().In(w.inv.Zone()), *w.o.timefmt)
				b.WriteString(s)
			}
		default:
			if i+1 < len(f) && f[i+1] == 'e' {
				b.WriteString(eventNames(e.Mask, string(c)))
				i++
				continue
			}
			b.WriteByte('%')
			b.WriteByte(c)
		}
	}
	if !w.o.noNewline {
		b.WriteByte('\n')
	}
	return b.String()
}

// csvField returns s as a field of CSV, in quotes when it needs them.
func csvField(s string) string {
	if s == "" || !strings.ContainsAny(s, ",\"\n\r") && s[0] != ' ' {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// detach starts inotifywait again as a process of its own, in a new session,
// and returns while it goes on. An applet cannot leave the process of the
// shell, so this needs the path of hail.
func (w *waiter) detach(ctx context.Context) applet.Result {
	inv := w.inv
	r, ok := inv.Runner.(applet.AttrRunner)
	if inv.Hail() == "" || !ok {
		return w.fail("This program cannot go to the background. Give -m, and & after the command.")
	}
	child := *inv
	null, err := inv.OpenFile("/dev/null", vfs.O_RDWR, 0)
	if err != nil {
		return w.fail("/dev/null: %s", applet.ErrorText(err))
	}
	defer null.Close()
	child.Stdout, child.Stderr = null, null
	if _, ok := inv.Stdin.(*os.File); !ok || w.o.fromfile != "-" {
		child.Stdin = null
	}
	argv := append([]string{inv.Hail(), "--applet=inotifywait", "--foreground"}, inv.Args[1:]...)
	res, err := r.RunAttr(ctx, &child, argv, applet.ProcAttr{Setsid: true, Fork: true, Detach: true, Arg0: "hail"})
	if err != nil {
		return w.fail("%s: %s", inv.Hail(), applet.ErrorText(err))
	}
	return res
}

// parse reads the command line. It returns the operands, or the result of the
// run and false.
func (w *waiter) parse() ([]string, applet.Result, bool) {
	inv, o := w.inv, &w.o
	stop := func(format string, args ...any) error {
		w.fail(format, args...)
		return &applet.Stop{Status: statusFailure}
	}
	event := func(_ *ox.Context, s string) error {
		o.eventSet = true
		for name := range strings.SplitSeq(s, ",") {
			if name == "" {
				continue
			}
			found := false
			for _, e := range events {
				if strings.EqualFold(name, e.name) {
					o.mask |= e.mask
					found = true
				}
			}
			if !found {
				return stop("'%s' is not a valid event!  Run with the '--help' option to see a list of events.", s)
			}
		}
		return nil
	}
	timeout := func(_ *ox.Context, s string) error {
		n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			if s == "" {
				return stop("The provided value is not a valid timeout value.\nPlease specify a long int value.")
			}
			return stop("'%s' is not a valid timeout value.\nPlease specify a long int value.", s)
		}
		o.timeout = n
		return nil
	}
	filter := func(name string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if _, ok := o.filters[name]; ok {
				w.say("--%s: only the last option will be taken into consideration.", name)
			}
			o.filters[name] = s
			return nil
		}
	}
	text := func(p **string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*p = &s
			return nil
		}
	}
	exists := func(_ *ox.Context, s string) error {
		if s != "true" && s != "false" {
			return stop("--exists requires true or false.")
		}
		o.exists = s
		return nil
	}
	typ := func(_ *ox.Context, s string) error {
		if _, ok := fileTypes[s]; !ok {
			return stop("--type requires file, dir, symlink, socket, fifo, block or char.")
		}
		o.typ = s
		return nil
	}
	fan := func(name string) func(*ox.Context) {
		return func(*ox.Context) { o.fanotify = name }
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:     "wait for changes of files",
		Operands:  "[@]FILE...",
		Status:    statusFailure,
		HelpShort: "h",
		Flags: ox.Flags().
			Bool("csv", "write the events as CSV", ox.Short("c"), ox.Bind(&o.csv)).
			Bool("daemon", "go on in the background, with -m, -s and -o", ox.Short("d"), ox.Bind(&o.daemon)).
			Var("event", "wait for the events EVENT only, with commas between them: access, modify, attrib, close_write, close_nowrite, close, open, moved_from, moved_to, move, move_self, create, delete, delete_self or unmount", ox.HookT, ox.Default(event), ox.Short("e"), ox.Spec("EVENT")).
			Var("exclude", "leave out the files whose path matches the extended regular expression PATTERN", ox.HookT, ox.Default(filter("exclude")), ox.Spec("PATTERN")).
			Var("excludei", "the same, for letters of either case", ox.HookT, ox.Default(filter("excludei")), ox.Spec("PATTERN")).
			Var("exists", "wait until the one path exists (true) or does not (false), and write no event", ox.HookT, ox.Default(exists), ox.Spec("true|false")).
			Var("format", "write each event in the format FMT: %w the watched file, %f the file in it, %e the events, %Xe the events with X between them, %T the time, %0 a NUL, %n a newline", ox.HookT, ox.Default(text(&o.format)), ox.Spec("FMT")).
			String("fromfile", "read the files to watch from FILE, one on each line, or from the standard input for -", ox.Spec("FILE"), ox.Bind(&o.fromfile)).
			Var("include", "take only the files whose path matches the extended regular expression PATTERN", ox.HookT, ox.Default(filter("include")), ox.Spec("PATTERN")).
			Var("includei", "the same, for letters of either case", ox.HookT, ox.Default(filter("includei")), ox.Spec("PATTERN")).
			Hook("inotify", "watch the files with inotify, or with what the system has in its place (the default)", func(*ox.Context) { o.fanotify = "" }, ox.Short("I")).
			Bool("monitor", "go on after the first event", ox.Short("m"), ox.Bind(&o.monitor)).
			Bool("no-dereference", "watch a symbolic link and not its target", ox.Short("P"), ox.Bind(&o.noFollow)).
			Bool("no-newline", "write no newline after --format", ox.Bind(&o.noNewline)).
			Bool("oneshot", "end after the first event (the default)", ox.Bind(&o.oneshot)).
			String("outfile", "append the events to FILE", ox.Short("o"), ox.Spec("FILE"), ox.Bind(&o.outfile)).
			Hook("quiet", "write only the events, or nothing at all when given twice", func(*ox.Context) { o.quiet++ }, ox.Short("q")).
			Bool("recursive", "watch the directories below each directory too", ox.Short("r"), ox.Bind(&o.recursive)).
			Bool("syslog", "send the messages to the log of the system", ox.Short("s"), ox.Bind(&o.syslog)).
			Var("timefmt", "the format of %T, as strftime takes it", ox.HookT, ox.Default(text(&o.timefmt)), ox.Spec("FMT")).
			Var("timeout", "end when no event comes for SECONDS seconds, with the status 2", ox.HookT, ox.Default(timeout), ox.Short("t"), ox.Spec("SECONDS")).
			Var("type", "with --exists, take only a path of the type file, dir, symlink, socket, fifo, block or char", ox.HookT, ox.Default(typ), ox.Spec("TYPE")).
			Hook("fanotify", "not supported by this inotifywait", fan("--fanotify"), ox.Short("F"), ox.Hidden(true)).
			Hook("filesystem", "not supported by this inotifywait", fan("--filesystem"), ox.Short("S"), ox.Hidden(true)).
			Hook("mount", "not supported by this inotifywait", fan("--mount"), ox.Short("M"), ox.Hidden(true)).
			Bool("foreground", "stay in the process that -d started", ox.Hidden(true), ox.Bind(&o.foreground)),
	})
	if !ok {
		return nil, res, false
	}
	if msg := w.check(len(operands)); msg != "" {
		return nil, w.fail("%s", msg), false
	}
	if o.daemon {
		o.monitor, o.syslog = true, true
	}
	return operands, applet.Result{}, true
}

// check returns the message of options that do not go together, or "". It also
// compiles the patterns.
func (w *waiter) check(operands int) string {
	o := &w.o
	if o.exists != "" {
		_, exclude := o.filters["exclude"]
		_, excludei := o.filters["excludei"]
		_, include := o.filters["include"]
		_, includei := o.filters["includei"]
		for _, c := range []struct {
			given bool
			name  string
		}{
			{o.monitor, "monitor"}, {o.daemon, "daemon"}, {o.recursive, "recursive"}, {o.fromfile != "", "fromfile"},
			{o.outfile != "", "outfile"}, {o.eventSet, "event"}, {o.csv, "csv"}, {o.format != nil, "format"},
			{o.timefmt != nil, "timefmt"}, {o.noNewline, "no-newline"}, {exclude, "exclude"}, {excludei, "excludei"},
			{include, "include"}, {includei, "includei"}, {o.fanotify != "", strings.TrimPrefix(o.fanotify, "--")},
		} {
			if c.given {
				return "--exists cannot be combined with --" + c.name + "."
			}
		}
		if operands != 1 {
			return "--exists supports watching a single path."
		}
		return ""
	}
	switch {
	case o.typ != "":
		return "--type requires --exists."
	case o.fanotify != "":
		return o.fanotify + " is not supported. This inotifywait does not use fanotify."
	case o.oneshot && (o.monitor || o.daemon):
		return "--oneshot cannot be combined with --monitor or --daemon."
	case o.format != nil && o.csv:
		return "-c and --format cannot both be specified."
	case o.format == nil && o.timefmt != nil:
		return "--timefmt cannot be specified without --format."
	case o.format == nil && o.noNewline:
		return "--no-newline cannot be specified without --format."
	case o.format != nil && o.timefmt == nil && strings.Contains(strings.ReplaceAll(*o.format, "%%", ""), "%T"):
		return "%T is in --format string, but --timefmt was not specified."
	case o.daemon && o.outfile == "":
		return "-o must be specified with -d."
	}
	if o.timefmt != nil {
		if _, err := date.String(w.inv.Now(), *o.timefmt); err != nil {
			return "The format of --timefmt is not valid."
		}
	}
	return w.patterns()
}

// patterns compiles the patterns, and returns a message for a wrong one.
func (w *waiter) patterns() string {
	compile := func(name string, flags regex.Flags) (*regex.Regexp, string) {
		s, ok := w.o.filters[name]
		if !ok {
			return nil, ""
		}
		if w.inv.UTF8() {
			flags |= regex.UTF8
		}
		re, err := regex.Compile(s, regex.Extended|flags)
		if err != nil {
			return nil, "Error in `" + strings.TrimSuffix(name, "i") + "' regular expression."
		}
		return re, ""
	}
	var res [4]*regex.Regexp
	for i, name := range []string{"exclude", "excludei", "include", "includei"} {
		var flags regex.Flags
		if strings.HasSuffix(name, "i") {
			flags = regex.ICase
		}
		re, msg := compile(name, flags)
		if msg != "" {
			return msg
		}
		res[i] = re
	}
	switch {
	case res[0] != nil && res[1] != nil:
		return "--exclude and --excludei cannot both be specified."
	case res[2] != nil && res[3] != nil:
		return "--include and --includei cannot both be specified."
	case (res[0] != nil || res[1] != nil) && (res[2] != nil || res[3] != nil):
		return "include and exclude regexp cannot both be specified."
	}
	w.skip, w.only = res[0], res[2]
	if res[1] != nil {
		w.skip = res[1]
	}
	if res[3] != nil {
		w.only = res[3]
	}
	return ""
}
