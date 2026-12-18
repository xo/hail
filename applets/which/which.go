// Package which is the applet which, which follows GNU which (D47, D51).
// It finds commands in PATH, and reads aliases and shell functions from the
// standard input when it is asked to.
package which

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Which is the applet which.
var Which = &applet.Command{Name: "which", Run: run}

// statusUsage is the status of a usage error.
const statusUsage = 255

// options holds the options of which.
type options struct {
	all           bool
	readAlias     bool
	readFunctions bool
	showDot       bool
	showTilde     bool
	skipDot       bool
	skipTilde     bool
	ttyOnly       bool
}

// run runs which.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{}
	// --tty-only makes which ignore the options after it when the standard
	// output is not a terminal.
	set := func(p *bool) func(*ox.Context) {
		return func(*ox.Context) {
			if !o.ttyOnly || inv.IsTerminal(1) {
				*p = true
			}
		}
	}
	unset := func(p *bool) func(*ox.Context) {
		return func(*ox.Context) {
			if !o.ttyOnly || inv.IsTerminal(1) {
				*p = false
			}
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the full path of each COMMAND",
		Operands:     "COMMAND...",
		Status:       statusUsage,
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("v", "show the version and exit", func(c *ox.Context) error {
				return &applet.Stop{Status: printVersion(inv)}
			}, ox.Short("v"), ox.ShortOnly()).
			Hook("skip-dot", "skip the folders of PATH that start with a dot", set(&o.skipDot)).
			Hook("skip-tilde", "skip the folders of PATH that start with a tilde", set(&o.skipTilde)).
			Hook("show-dot", "write a path from a folder of PATH that starts with a dot as it is", set(&o.showDot)).
			Hook("show-tilde", "write a tilde for the home folder", set(&o.showTilde)).
			Hook("tty-only", "ignore the options after this one when the output is not a terminal", func(*ox.Context) { o.ttyOnly = true }).
			Hook("all", "write every match in PATH, not only the first", set(&o.all), ox.Short("a")).
			Hook("read-alias", "read the aliases of the shell from the standard input", set(&o.readAlias), ox.Short("i")).
			Hook("skip-alias", "do not read aliases, even with --read-alias", unset(&o.readAlias)).
			Hook("read-functions", "read the functions of the shell from the standard input", set(&o.readFunctions)).
			Hook("skip-functions", "do not read functions, even with --read-functions", unset(&o.readFunctions)),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(statusUsage, "")
	}
	var aliases, functions []string
	if o.readAlias || o.readFunctions {
		var err error
		if aliases, functions, err = readShell(ctx, inv.Stdin); err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		if !o.readAlias {
			aliases = nil
		}
		if !o.readFunctions {
			functions = nil
		}
	}
	w := &finder{inv: inv, o: o, out: bufio.NewWriter(inv.Stdout), path: inv.Env.Get("PATH")}
	if home, ok := inv.Env.Lookup("HOME"); ok {
		w.home = strings.TrimRight(home, "/")
	}
	if ids, err := w.ids(); err == nil {
		w.root = ids.EUID == 0
	}
	failed := 0
	for _, name := range operands {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		found := false
		if line, value, ok := findAlias(aliases, name); ok {
			w.out.WriteString(line + "\n")
			if word := firstWord(value); word != "" {
				w.find(word, "\t")
			}
			found = true
		}
		if !found || o.all {
			if body, ok := findFunction(functions, name); ok {
				w.out.WriteString(body)
				found = true
			}
		}
		if !found || o.all {
			ok, searched := w.find(name, "")
			switch {
			case ok:
				found = true
			case !found:
				base := name[strings.LastIndexByte(name, '/')+1:]
				_, _ = fmt.Fprintf(inv.Stderr, "%s: no %s in (%s)\n", inv.Name(), base, searched)
				failed++
			}
		}
	}
	if err := w.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(min(failed, 255))
}

// printVersion writes the version through the framework, for -v.
func printVersion(inv *applet.Invocation) int {
	saved := inv.Args
	inv.Args = []string{inv.Name(), "--version"}
	defer func() { inv.Args = saved }()
	_, res, _ := inv.Parse(applet.Spec{})
	return res.Status
}

// finder finds commands in PATH.
type finder struct {
	inv  *applet.Invocation
	o    *options
	out  *bufio.Writer
	path string
	home string
	root bool
}

// ids returns the ids of the process, from the part Users of the host.
func (w *finder) ids() (applet.IDs, error) {
	if w.inv.Host.Users == nil {
		return applet.IDs{}, errors.ErrUnsupported
	}
	return w.inv.Host.Users.IDs()
}

// find writes the path of each match of name, or of the first one, after
// prefix. It reports whether it found one, and the folders that it
// searched, for the message of a missing command.
//
// A name with a slash is searched in its own folder, with "./" before a
// relative folder, as GNU which does. --skip-dot skips every folder that
// is relative, and --skip-tilde every folder under the home folder.
func (w *finder) find(name, prefix string) (found bool, searched string) {
	base := name
	var dirs []string
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		dir := name[:i]
		if !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "./") {
			dir = "./" + dir
		}
		base, dirs, searched = name[i+1:], []string{dir}, dir
		if i == 0 {
			dirs = []string{"/"}
		}
	} else {
		searched = w.path
		if w.path != "" {
			dirs = strings.Split(w.path, ":")
		}
	}
	for _, dir := range dirs {
		tilde := strings.HasPrefix(dir, "~")
		if w.o.skipDot && !tilde && !strings.HasPrefix(dir, "/") {
			continue
		}
		full := dir
		switch {
		case tilde && w.home != "":
			full = w.home + dir[1:]
		case !strings.HasPrefix(dir, "/"):
			full = path.Join(w.inv.Dir, dir)
		}
		if w.o.skipTilde && (tilde || w.home != "" && (full == w.home || strings.HasPrefix(full, w.home+"/"))) {
			continue
		}
		abs := path.Clean(full + "/" + base)
		if !w.executable(abs) {
			continue
		}
		w.write(prefix, abs, dir == "" || strings.HasPrefix(dir, "."))
		found = true
		if !w.o.all {
			break
		}
	}
	return found, searched
}

// write writes the path abs after prefix: from the working folder when it
// came from a name that starts with a dot and --show-dot is set, and with a
// tilde for the home folder when --show-tilde is set.
func (w *finder) write(prefix, abs string, dot bool) {
	s := abs
	switch {
	case dot && w.o.showDot && strings.HasPrefix(abs, strings.TrimSuffix(w.inv.Dir, "/")+"/"):
		s = "./" + abs[len(strings.TrimSuffix(w.inv.Dir, "/"))+1:]
	case w.o.showTilde && !w.root && w.home != "" && strings.HasPrefix(abs, w.home+"/"):
		s = "~" + abs[len(w.home):]
	}
	w.out.WriteString(prefix + s + "\n")
}

// executable reports whether name is a regular file that the process can
// run.
func (w *finder) executable(name string) bool {
	info, err := w.inv.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		// Windows keeps no mode bits that allow a file to run.
		return w.inv.Runnable(name)
	}
	mode := info.Mode().Perm()
	st, ok := vfs.StatOf(info)
	ids, err := w.ids()
	if !ok || err != nil {
		return mode&0o111 != 0
	}
	switch {
	case ids.EUID == 0:
		return mode&0o111 != 0
	case st.UID == ids.EUID:
		return mode&0o100 != 0
	case st.GID == ids.EGID || contains(ids.Groups, st.GID):
		return mode&0o010 != 0
	}
	return mode&0o001 != 0
}

// contains reports whether list holds n.
func contains(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

// readShell reads the output of alias and declare -f from r: the lines of
// the aliases, and the text of each function.
func readShell(ctx context.Context, r io.Reader) (aliases, functions []string, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var fn *strings.Builder
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		line := sc.Text()
		switch {
		case fn != nil:
			fn.WriteString(line + "\n")
			if line == "}" {
				functions = append(functions, fn.String())
				fn = nil
			}
		case strings.HasSuffix(strings.TrimRight(line, " "), " ()"):
			fn = &strings.Builder{}
			fn.WriteString(strings.TrimRight(line, " ") + "\n")
		default:
			aliases = append(aliases, line)
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, fs.ErrClosed) {
		return nil, nil, err
	}
	return aliases, functions, nil
}

// findAlias returns the first line that defines the alias name, as alias
// NAME='VALUE' or NAME='VALUE', and its value without quotes.
func findAlias(lines []string, name string) (line, value string, ok bool) {
	for _, l := range lines {
		s := strings.TrimLeft(l, " \t")
		if rest, ok := strings.CutPrefix(s, "alias "); ok {
			s = strings.TrimLeft(rest, " \t")
		}
		v, ok := strings.CutPrefix(s, name+"=")
		if !ok {
			continue
		}
		return l, strings.Trim(v, "'\""), true
	}
	return "", "", false
}

// findFunction returns the text of the function name.
func findFunction(functions []string, name string) (string, bool) {
	for _, f := range functions {
		if strings.HasPrefix(f, name+" ()") {
			return f, true
		}
	}
	return "", false
}

// firstWord returns the first word of the value of an alias.
func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
