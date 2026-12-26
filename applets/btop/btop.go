// Package btop is the applet btop. It draws the processors, the memory, the
// disks, the network and the processes on the whole terminal, after btop
// 1.4.8 (W261, D91). It reads the options of btop.conf and the themes of
// btop. The drawing, the texts and the default theme are those of hail.
package btop

import (
	"context"
	"errors"
	"io"
	"path"
	"runtime"
	"strconv"
	"strings"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
)

// Btop is the applet btop.
var Btop = &applet.Command{Name: "btop", Run: run}

// settings is what the command line asks for.
type settings struct {
	conf, filter, themes string
	hasFilter            bool
	preset, update       int
	lowColor, forceUTF   bool
	tty, noTTY           bool
	printConfig          bool
}

// parse reads the command line as btop reads it: each flag is an argument of
// its own, a value is the next argument, and the first error or the first
// flag that prints a text ends it.
func parse(inv *applet.Invocation) (settings, applet.Result, bool) {
	o := settings{preset: -1}
	// btop writes its errors to the standard output.
	bad := func(msg string) (settings, applet.Result, bool) {
		io.WriteString(inv.Stdout, "\x1b[1;31merror:\x1b[0m "+msg+"\n\n\x1b[1;4mUsage:\x1b[0m \x1b[1mbtop\x1b[0m [OPTIONS]\n\n"+
			"For more information, try '\x1b[1m--help\x1b[0m'\n")
		return o, applet.Exit(1), false
	}
	args := inv.Args[1:]
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		what := map[string]string{
			"-c": "Config", "--config": "Config", "-f": "Filter", "--filter": "Filter", "-p": "Preset", "--preset": "Preset",
			"-u": "Update", "--update": "Update", "--themes-dir": "Themes directory",
		}[a]
		v := ""
		if what != "" {
			if len(args) == 0 {
				return bad(what + " requires an argument")
			}
			v, args = args[0], args[1:]
		}
		switch what {
		case "Config":
			if o.conf = v; isDir(inv, v) {
				return bad("Config file can't be a directory")
			}
			continue
		case "Filter":
			o.filter, o.hasFilter = v, true
			continue
		case "Themes directory":
			if o.themes = v; !isDir(inv, v) {
				return bad("Themes directory does not exist or is not a directory")
			}
			continue
		case "Preset", "Update":
			digits := strings.TrimLeft(v, "0123456789")
			n, err := strconv.ParseInt(v, 10, 32)
			switch {
			case v == "" || digits != "" && err != nil:
				return bad(what + " must be a positive number")
			case err != nil:
				return bad(what + " argument is out of range: " + v)
			}
			if what == "Preset" {
				o.preset = min(max(int(n), 0), maxPresets)
			} else {
				o.update = min(max(int(n), minUpdate), maxUpdate)
			}
			continue
		}
		switch a {
		case "-h", "--help", "-V", "--version":
			return o, usage(inv, a), false
		case "--default-config":
			o.printConfig = true
			return o, applet.Result{}, true
		case "-d", "--debug":
			// The flag times the parts of btop, which hail does not have.
		case "--force-utf":
			o.forceUTF = true
		case "-l", "--low-color":
			o.lowColor = true
		case "-t", "--tty", "--no-tty":
			if o.tty || o.noTTY {
				return bad("tty mode can't be set twice")
			}
			o.tty = a != "--no-tty"
			o.noTTY = !o.tty
		default:
			return bad("Unknown argument '\x1b[33m" + applet.SafeText(a) + "\x1b[0m'")
		}
	}
	return o, applet.Result{}, true
}

// usage writes the help or the version, for the flag a.
func usage(inv *applet.Invocation, a string) applet.Result {
	fs := ox.Flags().
		String("config", "read and write the options in FILE", ox.Short("c"), ox.Spec("FILE")).
		Bool("debug", "do nothing, because hail has no timers", ox.Short("d")).
		String("filter", "show the processes that TEXT finds", ox.Short("f"), ox.Spec("TEXT")).
		Bool("force-utf", "start in a locale without UTF-8").
		Bool("low-color", "use 256 colors at most", ox.Short("l")).
		String("preset", "start with the preset N, from 0 to 9", ox.Short("p"), ox.Spec("N")).
		Bool("tty", "use 16 colors and simple symbols", ox.Short("t")).
		Bool("no-tty", "do not look for a console, and use every color").
		String("themes-dir", "look for themes in DIR first", ox.Spec("DIR")).
		String("update", "make a new frame every N milliseconds", ox.Short("u"), ox.Spec("N")).
		Bool("default-config", "write the default options and end")
	line := *inv
	line.Args = []string{inv.Args[0], a}
	_, res, _ := line.Parse(applet.Spec{
		Usage:        "show the processors, the memory, the disks, the network and the processes",
		Status:       1,
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        fs,
	})
	return res
}

// isConsole reports whether the terminal name is a console of the system,
// whose font lacks the symbols of the graphs.
func isConsole(name string) bool {
	for _, p := range []string{"/dev/ttyv", "/dev/ttyC", "/dev/ttyE", "/dev/tty"} {
		if n, ok := strings.CutPrefix(name, p); ok {
			return n != "" && n[0] >= '0' && n[0] <= '9'
		}
	}
	return false
}

// run runs btop.
func run(ctx context.Context, inv *applet.Invocation) (res applet.Result) {
	o, res, ok := parse(inv)
	if !ok {
		return res
	}
	if o.printConfig {
		if _, err := io.WriteString(inv.Stdout, newConfig(inv, "").format()); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	file, dir := o.conf, configDir(inv)
	if dir == "" {
		io.WriteString(inv.Stderr, "\x1b[0;31mWarning: \x1b[0mCould not determine config path: Make sure `$XDG_CONFIG_HOME` or `$HOME` is set\n"+
			"\x1b[0;31mWarning: \x1b[0mLogging is disabled, config changes are not persistent\n")
	} else if file == "" {
		file = path.Join(dir, "btop.conf")
	}
	fail := func(msg string) {
		io.WriteString(inv.Stderr, "\x1b[1;91mERROR: \x1b[1;97m"+msg+"\x1b[0m\n")
	}
	// Windows has no variables of a locale, and its console takes UTF-8 and
	// every color.
	windows := runtime.GOOS == "windows"
	if !o.forceUTF && !windows && !inv.UTF8() {
		fail("No UTF-8 locale detected!\nUse --force-utf argument to force start if you're sure your terminal can handle it.")
		return applet.Exit(1)
	}
	if !inv.IsTerminal(0) || !inv.IsTerminal(1) {
		fail("No tty detected!\nbtop++ needs an interactive shell to run.")
		return applet.Exit(1)
	}

	cfg := newConfig(inv, file)
	cfg.own = o.conf == ""
	readErr := cfg.read()
	if readErr != nil {
		// A file that btop cannot read stays as it is.
		cfg.path = ""
	}
	u := &ui{inv: inv, cfg: cfg, c: newCollector(inv, cfg), out: inv.Stdout, selected: -1, preset: -1}
	switch err := u.c.check(); {
	case errors.Is(err, errNoProcs):
		inv.Errorf("%v", err)
		return applet.Exit(1)
	case err != nil:
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	term := inv.Env.Get("TERM")
	u.colors, u.lowColor = depthOf(term, inv.Env.Get("COLORTERM")), o.lowColor
	if windows && term == "" {
		u.colors = depthTrue
	}
	u.forceTTY, u.noTTY = o.tty, o.noTTY
	// A console of a BSD system has a name of its own in TERM.
	u.console = term == "linux" || term == "wsvt25" || term == "cons25"
	if name, err := inv.TTYName(1); err == nil {
		u.console = u.console || isConsole(name)
	}
	u.zone = inv.Zone()
	if o.themes != "" {
		u.dirs = append(u.dirs, o.themes)
	}
	if dir != "" {
		u.dirs = append(u.dirs, path.Join(dir, "themes"))
	}
	u.dirs = append(u.dirs, systemThemes...)
	u.names()
	if o.hasFilter {
		u.c.procs.filter = o.filter
	}
	if o.update > 0 {
		cfg.set("update_ms", strconv.Itoa(o.update))
	}
	if list := cfg.presets(); o.preset >= 0 {
		u.preset = min(o.preset, len(list)-1)
		cfg.apply(list[u.preset])
	}
	switch err := u.look(); {
	case readErr != nil:
		u.menu = &note{"error", []string{"The options are the defaults:", applet.ErrorText(readErr)}}
	case err != nil:
		u.menu = &note{"error", []string{applet.ErrorText(err)}}
	}
	if err := u.show(ctx); err != nil && ctx.Err() == nil {
		return inv.WriteError(err)
	}
	if err := cfg.save(); err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
	} else if o.conf == "" && dir != "" && isDir(inv, dir) {
		// btop makes the folder where a user puts themes.
		_ = makeDir(inv, path.Join(dir, "themes"))
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(0)
}

// names finds the names of the host and of the user for the clock.
func (u *ui) names() {
	if h := u.inv.Host.System; h != nil {
		if n, err := h.Uname(); err == nil {
			u.host = n.Nodename
		}
	}
	if h := u.inv.Host.Users; h != nil {
		if ids, err := h.IDs(); err == nil {
			u.user = u.c.userName(ids.EUID)
		}
	}
}

// show opens the terminal and runs the loop. It gives the terminal back at
// every end, also at a panic.
func (u *ui) show(ctx context.Context) error {
	sess, err := u.inv.OpenSession(u.inv.Stdin, u.inv.Stdout)
	if err != nil {
		return err
	}
	u.sess = sess
	defer sess.Close()
	if err := sess.SetMode(applet.Mode{Suspend: true}); err != nil {
		return err
	}
	ws, err := sess.Size()
	if err != nil {
		ws = applet.WinSize{Rows: 24, Cols: 80}
	}
	u.resize(ws)
	defer u.leave()
	u.enter()
	return u.loop(ctx)
}
