// Package runparts is the applet run-parts, which follows run-parts of
// debianutils (D47, D51). It runs the programs in folders, in the order of
// their names.
package runparts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// RunParts is the applet run-parts.
var RunParts = &applet.Command{Name: "run-parts", Run: run}

// options holds the options of run-parts.
type options struct {
	test        bool
	list        bool
	verbose     bool
	report      bool
	reverse     bool
	exitOnError bool
	stdin       bool
	lsb         bool
	newSession  bool
	regex       string
	regexSet    bool
	umask       string
	umaskSet    bool
	args        []string
	after       string
	before      string
}

// The names that run-parts takes by default, and the rules of
// --lsbsysinit: the names of LANANA, the hierarchical names, the names of
// Debian, and the names that dpkg leaves, which it skips.
var (
	traditional  = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	lanana       = regexp.MustCompile(`^[a-z0-9]+$`)
	hierarchical = regexp.MustCompile(`^_?([a-z0-9_.]+-)+[a-z0-9]+$`)
	debian       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	dpkg         = regexp.MustCompile(`dpkg-(old|dist|new|tmp)$`)
)

// backquote writes the text of the framework with the quote of the line
// "Try `run-parts --help'", as run-parts writes it.
type backquote struct {
	w io.Writer
}

func (b backquote) Write(p []byte) (int, error) {
	s := strings.Replace(string(p), "Try '", "Try `", 1)
	if _, err := io.WriteString(b.w, s); err != nil {
		return 0, err
	}
	return len(p), nil
}

// run runs run-parts.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{}
	stderr := inv.Stderr
	inv.Stderr = backquote{stderr}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "run the programs in each DIRECTORY, in the order of their names",
		Operands:     "DIRECTORY...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("test", "write the names of the programs that would run, and run none", ox.Bind(&o.test)).
			Bool("list", "write the names of all the files that pass the rules of names", ox.Bind(&o.list)).
			Bool("verbose", "write the name of each program before it runs", ox.Short("v"), ox.Bind(&o.verbose)).
			Bool("debug", "accepted, and ignored", ox.Short("d")).
			Bool("report", "write the name of a program before its first output", ox.Bind(&o.report)).
			Bool("reverse", "run the programs in the reverse order", ox.Bind(&o.reverse)).
			Bool("exit-on-error", "stop after the first program that fails", ox.Bind(&o.exitOnError)).
			Bool("stdin", "give each program a copy of the standard input", ox.Bind(&o.stdin)).
			Bool("lsbsysinit", "take the names that the LSB allows", ox.Bind(&o.lsb)).
			Bool("new-session", "run each program in a session of its own", ox.Bind(&o.newSession)).
			String("regex", "take the names that match the extended regular expression PATTERN", ox.Spec("PATTERN"), ox.BindSet(&o.regex, &o.regexSet)).
			String("umask", "run the programs with the umask UMASK, in octal; 022 by default", ox.Short("u"), ox.Spec("UMASK"), ox.BindSet(&o.umask, &o.umaskSet)).
			Array("arg", "give ARGUMENT to each program; once for each argument", ox.Short("a"), ox.Spec("ARGUMENT"), ox.Bind(&o.args)).
			String("after", "run PROG after each program", ox.Short("A"), ox.Spec("PROG"), ox.Bind(&o.after)).
			String("before", "run PROG before each program", ox.Short("B"), ox.Spec("PROG"), ox.Bind(&o.before)),
	})
	if !ok {
		inv.Stderr = stderr
		return res
	}
	switch {
	case o.test && o.list:
		res = inv.Usage(1, "--list and --test can not be used together")
	case len(operands) == 0:
		res = inv.Usage(1, "missing operand")
	}
	inv.Stderr = stderr
	if res.Status != 0 {
		return res
	}
	umask := fs.FileMode(0o022)
	if o.umaskSet {
		n, err := strconv.ParseUint(o.umask, 8, 32)
		if err != nil || n > 0o777 {
			inv.Errorf("bad umask value")
			return applet.Exit(1)
		}
		umask = fs.FileMode(n)
	}
	match := func(name string) bool { return traditional.MatchString(name) }
	switch {
	case o.regexSet:
		re, err := regexp.Compile(o.regex)
		if err != nil {
			_, _ = fmt.Fprintf(inv.Stderr, "Unable to build regexp: %s\n", err)
			return applet.Exit(1)
		}
		match = re.MatchString
	case o.lsb:
		match = func(name string) bool {
			return lanana.MatchString(name) || hierarchical.MatchString(name) && !dpkg.MatchString(name) || debian.MatchString(name)
		}
	}
	files := collect(ctx, inv, operands, match)
	if o.reverse {
		slices.Reverse(files)
	}
	r := &runner{inv: inv, o: o, umask: umask}
	if o.stdin && !o.test && !o.list {
		data, err := io.ReadAll(inv.Stdin)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		r.input = data
	}
	return r.runAll(ctx, files)
}

// collect returns the files of the folders dirs whose names match, sorted
// by name. A name in two folders comes from the first. A folder that
// cannot be read gives no files.
func collect(ctx context.Context, inv *applet.Invocation, dirs []string, match func(string) bool) []string {
	seen := map[string]bool{}
	type file struct{ name, path string }
	var files []file
	for _, dir := range dirs {
		if ctx.Err() != nil {
			break
		}
		fsys, name, err := inv.Resolve(dir)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, name)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if seen[name] || !match(name) {
				continue
			}
			seen[name] = true
			files = append(files, file{name, dir + "/" + name})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.name, b.name) })
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.path
	}
	return paths
}

// runner runs the programs.
type runner struct {
	inv   *applet.Invocation
	o     *options
	umask fs.FileMode
	input []byte
}

// runAll lists or runs the files.
func (r *runner) runAll(ctx context.Context, files []string) applet.Result {
	inv := r.inv
	status := 0
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		info, err := inv.Stat(f)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		exec := info.Mode().Perm()&0o111 != 0
		if runtime.GOOS == "windows" {
			// Windows keeps no mode bits that allow a file to run.
			exec = inv.Runnable(f)
		}
		if r.o.list || r.o.test {
			if r.o.list || exec {
				if _, err := io.WriteString(inv.Stdout, f+"\n"); err != nil {
					return inv.WriteError(err)
				}
			}
			continue
		}
		if !exec {
			continue
		}
		if r.o.verbose {
			inv.Errorf("executing %s", f)
		}
		if r.o.before != "" {
			_, _ = r.start(ctx, []string{r.o.before, f}, "")
		}
		res, err := r.start(ctx, append([]string{f}, r.o.args...), f)
		switch {
		case err != nil:
			inv.Errorf("failed to exec %s: %s", f, applet.ErrorText(err))
			status = 1
		case res.Signal != 0:
			inv.Errorf("%s exited because of uncaught signal %d", f, int(res.Signal))
			status = 1
		case res.Status != 0:
			inv.Errorf("%s exited with return code %d", f, res.Status)
			status = res.Status
		}
		if r.o.after != "" {
			_, _ = r.start(ctx, []string{r.o.after, f}, "")
		}
		if status != 0 && r.o.exitOnError {
			break
		}
	}
	return applet.Exit(status)
}

// start runs argv with the umask of run-parts. With --report, the name
// report goes before the first output of the program.
func (r *runner) start(ctx context.Context, argv []string, report string) (applet.Result, error) {
	if r.inv.Runner == nil {
		return applet.Result{}, errors.ErrUnsupported
	}
	child := *r.inv
	child.Umask = r.umask
	if r.input != nil {
		child.Stdin = bytes.NewReader(r.input)
	}
	if r.o.report && report != "" {
		h := &header{text: report + ":\n"}
		child.Stdout = &headed{h: h, w: r.inv.Stdout}
		child.Stderr = &headed{h: h, w: r.inv.Stderr}
	}
	if ar, ok := r.inv.Runner.(applet.AttrRunner); ok && r.o.newSession {
		return ar.RunAttr(ctx, &child, argv, applet.ProcAttr{Setsid: true})
	}
	return r.inv.Runner.Run(ctx, &child, argv)
}

// header is the line that --report writes once, before the first output
// of a program on either stream.
type header struct {
	mu   sync.Mutex
	text string
	done bool
}

// headed writes the header before its first write.
type headed struct {
	h *header
	w io.Writer
}

func (h *headed) Write(p []byte) (int, error) {
	h.h.mu.Lock()
	if !h.h.done && len(p) > 0 {
		h.h.done = true
		if _, err := io.WriteString(h.w, h.h.text); err != nil {
			h.h.mu.Unlock()
			return 0, err
		}
	}
	h.h.mu.Unlock()
	return h.w.Write(p)
}
