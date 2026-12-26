// Package sysctl is the applet sysctl, which follows sysctl of procps-ng
// (D47, D51). It reads and writes the parameters of the kernel under
// /proc/sys, through the file system of the invocation. macOS and the BSD
// systems have no such folder. There the applet reads and sets the parameters
// through the part Params of the host, by the names of that system, and keeps
// the flags and the form "name = value" of procps-ng.
package sysctl

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Sysctl is the applet sysctl.
var Sysctl = &applet.Command{Name: "sysctl", Run: run}

// root is the folder of the parameters.
const root = "/proc/sys/"

// options holds what the flags of sysctl ask for.
type options struct {
	all, deprecated, dryRun, binary, ignore, names, values bool
	quiet, write, system                                   bool
	// loading is true after -p. The files are its value and the
	// operands, or /etc/sysctl.conf.
	loading bool
	load    []string
	pattern string
}

// systemDirs holds the folders that --system reads, in order.
func systemDirs() []string {
	return []string{"/etc/sysctl.d", "/run/sysctl.d", "/usr/local/lib/sysctl.d", "/usr/lib/sysctl.d", "/lib/sysctl.d"}
}

// run runs sysctl.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	all := func(*ox.Context) { o.all = true }
	load := ox.Default(func(_ *ox.Context, s string) error {
		o.loading = true
		if s != "" && s != "FILE" {
			o.load = append(o.load, s)
		}
		return nil
	})
	args, res, ok := inv.Parse(applet.Spec{
		Usage:        "read and change the parameters of the kernel",
		Operands:     "[VARIABLE[=VALUE]]...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("all", "write every parameter", all, ox.Short("a")).
			Hook("A", "same as -a", all, ox.Short("A"), ox.ShortOnly()).
			Hook("X", "same as -a", all, ox.Short("X"), ox.ShortOnly()).
			Bool("deprecated", "list the old parameters too", ox.Bind(&o.deprecated)).
			Bool("dry-run", "write the parameters and values, and change nothing", ox.Bind(&o.dryRun)).
			Bool("binary", "write each value without a newline", ox.Short("b"), ox.Bind(&o.binary)).
			Bool("ignore", "ignore the parameters that do not exist", ox.Short("e"), ox.Bind(&o.ignore)).
			Bool("names", "write the names only", ox.Short("N"), ox.Bind(&o.names)).
			Bool("values", "write the values only", ox.Short("n"), ox.Bind(&o.values)).
			Var("load", "read the settings from FILE", ox.HookT, ox.Short("p"), ox.OptionalValue("FILE"), load).
			Var("f", "same as -p", ox.HookT, ox.Short("f"), ox.ShortOnly(), ox.OptionalValue("FILE"), load).
			Bool("system", "read the settings from every folder of the system", ox.Bind(&o.system)).
			String("pattern", "select the parameters that match EXPR", ox.Short("r"), ox.Spec("EXPR"), ox.Bind(&o.pattern)).
			Bool("quiet", "do not write the parameters that are set", ox.Short("q"), ox.Bind(&o.quiet)).
			Bool("write", "set the parameters", ox.Short("w"), ox.Bind(&o.write)).
			Hook("o", "does nothing", func(*ox.Context) {}, ox.Short("o"), ox.ShortOnly()).
			Hook("x", "does nothing", func(*ox.Context) {}, ox.Short("x"), ox.ShortOnly()).
			Hook("d", "same as -h", func(*ox.Context) error { return &applet.Stop{Status: 0} }, ox.Short("d"), ox.ShortOnly()),
	})
	if !ok {
		return res
	}
	s := &sysctl{inv: inv, o: o, out: bufio.NewWriter(inv.Stdout), params: inv.Host.Params}
	if o.pattern != "" {
		re, err := regex.Compile(o.pattern, regex.Extended)
		if err != nil {
			inv.Errorf("Unable to compile regex: %s", o.pattern)
			return applet.Exit(1)
		}
		s.re = re
	}
	status := 0
	switch {
	case o.system:
		status = s.loadSystem(ctx)
	case o.loading:
		files := append(o.load, args...)
		if len(files) == 0 {
			files = []string{"/etc/sysctl.conf"}
		}
		for _, f := range files {
			if st := s.loadFile(ctx, f); st != 0 {
				status = st
			}
		}
	case o.all && s.params != nil:
		status = s.showNames(ctx, "", false)
	case o.all:
		status = s.walk(ctx, "")
	case len(args) == 0:
		inv.Errorf("no variables specified")
		io.WriteString(inv.Stderr, "Try `"+inv.ShortName()+" --help' for more information.\n")
		return applet.Exit(1)
	default:
		for _, a := range args {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			var st int
			switch {
			case strings.Contains(a, "="):
				st = s.set(a)
			case o.write:
				inv.Errorf("command line(0): invalid syntax, continuing...")
				st = 1
			default:
				st = s.read(a, false)
			}
			if st != 0 {
				status = st
			}
		}
	}
	if err := s.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// sysctl holds the state of one run.
type sysctl struct {
	inv *applet.Invocation
	o   options
	out *bufio.Writer
	re  *regex.Regexp
	// params is the part of the host that has the parameters, or nil on a
	// system with /proc/sys.
	params applet.Params
}

// toPath returns the path under /proc/sys of the parameter key. A key
// with a slash uses slashes between its parts and keeps its dots. Another
// key uses dots between its parts.
func toPath(key string) string {
	key = strings.TrimLeft(key, " \t")
	if strings.Contains(key, "/") {
		return root + strings.TrimPrefix(key, "/")
	}
	return root + strings.ReplaceAll(key, ".", "/")
}

// toKey returns the name of the parameter at the path p under /proc/sys.
func toKey(p string) string {
	rel := strings.TrimPrefix(p, root)
	return strings.Map(func(r rune) rune {
		switch r {
		case '/':
			return '.'
		case '.':
			return '/'
		}
		return r
	}, rel)
}

// read writes the parameter key, or every parameter under it when it is a
// folder. It returns the status.
func (s *sysctl) read(key string, quietMissing bool) int {
	inv := s.inv
	if s.params != nil {
		return s.showNames(context.Background(), paramName(key), !quietMissing)
	}
	p := toPath(key)
	fi, err := inv.Stat(p)
	if err != nil {
		if s.o.ignore || quietMissing {
			return 0
		}
		inv.Errorf("cannot stat %s: %s", p, applet.ErrorText(err))
		return 1
	}
	if fi.IsDir() {
		return s.walk(context.Background(), strings.TrimPrefix(p, root))
	}
	if fi.Mode().Perm()&0o400 == 0 {
		return 0
	}
	return s.show(p)
}

// wanted reports whether the expression of -r matches the parameter key, and
// the status for a parameter that it leaves out.
func (s *sysctl) wanted(key string) (ok bool, status int) {
	if s.re == nil {
		return true, 0
	}
	match, err := s.re.Match(key)
	if err != nil {
		s.inv.Errorf("%s: %s", key, err)
		return false, 1
	}
	return match, 0
}

// show writes the parameter at the path p, and returns the status.
func (s *sysctl) show(p string) int {
	inv := s.inv
	key := toKey(p)
	if ok, status := s.wanted(key); !ok {
		return status
	}
	if s.o.names {
		s.out.WriteString(key + "\n")
		return 0
	}
	f, err := inv.Open(p)
	if errors.Is(err, syscall.EIO) {
		return 0
	}
	if err != nil {
		inv.Errorf("permission denied on key '%s'", key)
		return 1
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	// The kernel gives EIO for a stable_secret that nobody has set.
	if errors.Is(err, syscall.EIO) {
		return 0
	}
	if err != nil {
		inv.Errorf("reading key \"%s\": %s", key, applet.ErrorText(err))
		return 1
	}
	s.write(key, data)
	return 0
}

// write writes the value data of the parameter key, in the form that the
// flags ask for.
func (s *sysctl) write(key string, data []byte) {
	switch {
	case s.o.binary:
		s.out.Write(bytes.TrimSuffix(data, []byte("\n")))
	case s.o.values:
		s.out.Write(data)
		if len(data) == 0 || data[len(data)-1] != '\n' {
			s.out.WriteString("\n")
		}
	default:
		text := strings.TrimSuffix(string(data), "\n")
		for _, line := range strings.Split(text, "\n") {
			fmt.Fprintf(s.out, "%s = %s\n", key, line)
		}
	}
}

// deprecated holds the parameters that -a leaves out without
// --deprecated.
func deprecated() []string {
	return []string{"base_reachable_time", "retrans_time"}
}

// walk writes every parameter under the folder rel of /proc/sys, in order,
// and returns the status.
func (s *sysctl) walk(ctx context.Context, rel string) int {
	fsys, name, err := s.inv.Resolve(path.Join(root, rel))
	if err != nil {
		return 0
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return 0
	}
	status := 0
	for _, e := range entries {
		if ctx.Err() != nil {
			return 1
		}
		p := path.Join(root, rel, e.Name())
		if e.IsDir() {
			status |= s.walk(ctx, path.Join(rel, e.Name()))
			continue
		}
		if !s.o.deprecated && slices.Contains(deprecated(), e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().Perm()&0o400 == 0 {
			continue
		}
		status |= s.show(p)
	}
	return status
}

// set sets the parameter of the assignment a, KEY=VALUE, and writes it.
func (s *sysctl) set(a string) int {
	inv := s.inv
	key, val, _ := strings.Cut(a, "=")
	key = strings.TrimSpace(key)
	val = strings.TrimSpace(val)
	if key == "" {
		inv.Errorf("malformed setting \"%s\"", a)
		return 1
	}
	// procps-ng 4.0.7 drops a "-" before a key, and still reports a key
	// that does not exist.
	key = strings.TrimPrefix(key, "-")
	if s.params != nil {
		return s.setParam(paramName(key), val)
	}
	p := toPath(key)
	if _, err := inv.Stat(p); err != nil {
		if s.o.ignore {
			return 0
		}
		inv.Errorf("cannot stat %s: %s", p, applet.ErrorText(err))
		return 1
	}
	if !s.o.dryRun {
		f, err := inv.OpenFile(p, vfs.O_WRONLY|vfs.O_TRUNC, 0)
		if err == nil {
			_, err = io.WriteString(f, val)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			inv.Errorf("setting key \"%s\": %s", toKey(p), applet.ErrorText(err))
			return 1
		}
	}
	s.wrote(toKey(p), val)
	return 0
}

// wrote writes the parameter key that now has the value val.
func (s *sysctl) wrote(key, val string) {
	switch {
	case s.o.quiet:
	case s.o.values:
		s.out.WriteString(val + "\n")
	case s.o.names:
		s.out.WriteString(key + "\n")
	default:
		fmt.Fprintf(s.out, "%s = %s\n", key, val)
	}
}

// loadFile reads the settings of the file name.
func (s *sysctl) loadFile(ctx context.Context, name string) int {
	inv := s.inv
	var r io.Reader = inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("cannot open \"%s\": %s", name, applet.ErrorText(err))
			return 1
		}
		defer f.Close()
		r = f
	}
	// sysctl reads the whole file, and reports each line that is not
	// valid, before it sets anything.
	var settings []string
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		if ctx.Err() != nil {
			return 1
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if !strings.Contains(line, "=") {
			inv.Errorf("%s(%d): invalid syntax, continuing...", name, n)
			continue
		}
		if s.re != nil {
			key, _, _ := strings.Cut(line, "=")
			match, err := s.re.Match(strings.TrimSpace(key))
			if err != nil {
				inv.Errorf("%s(%d): %s", name, n, err)
				return 1
			}
			if !match {
				continue
			}
		}
		settings = append(settings, line)
	}
	status := 0
	for _, line := range settings {
		if st := s.set(line); st != 0 {
			status = st
		}
	}
	return status
}

// loadSystem reads the files of the folders of --system, a name only
// once, in the order of their names, and then /etc/sysctl.conf.
func (s *sysctl) loadSystem(ctx context.Context) int {
	inv := s.inv
	seen := map[string]string{}
	var names []string
	for _, dir := range systemDirs() {
		fsys, rel, err := inv.Resolve(dir)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, rel)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".conf") || seen[e.Name()] != "" {
				continue
			}
			seen[e.Name()] = path.Join(dir, e.Name())
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	files := make([]string, 0, len(names)+1)
	for _, n := range names {
		files = append(files, seen[n])
	}
	if _, err := inv.Stat("/etc/sysctl.conf"); err == nil {
		files = append(files, "/etc/sysctl.conf")
	}
	status := 0
	for _, f := range files {
		if !s.o.quiet {
			fmt.Fprintf(s.out, "* Applying %s ...\n", f)
		}
		if st := s.loadFile(ctx, f); st != 0 {
			status = st
		}
	}
	return status
}
