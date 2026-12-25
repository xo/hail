// The guest needs a process of its own, which the browser does not give,
// and go-python does not build with TinyGo (D65).

//go:build !tinygo && !js && !wasip1

// Package python is the guest python3 of hail (D65). It
// runs CPython 3.14 from github.com/goccy/go-python, which is CPython
// compiled to WebAssembly and translated to Go.
//
// The guest always runs as a copy of hail with the name python3 or python
// (D52). That process gets the environment, the directory and the
// descriptors of the shell. The interpreter reaches the files of the host,
// the network, the resolver and the programs of the host.
//
// The front end follows the package cli of go-python, and adds what the
// guest needs: the working directory of the process, -m, a program on the
// standard input, -u, sys.executable, and the standard library in memory.
// cli.Run starts every interpreter in the directory /, and unpacks the
// standard library into a new directory under the temporary directory at
// each start without removing it.
package python

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	python "github.com/goccy/go-python"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/guests/internal/host"
	"github.com/xo/hail/vfs"
)

// Python3 is the guest python3, and Python is the same guest for the
// scripts that name python.
var (
	Python3 = &applet.Command{Name: "python3", Run: run}
	Python  = &applet.Command{Name: "python", Run: run}
)

// version is the version of CPython in go-python.
const version = "Python 3.14.6"

// usage is the line of usage of python.
const usage = "usage: %s [option] ... [-c cmd | -m mod | file | -] [arg] ...\n"

// help is the text of -h.
const help = `Options (and corresponding environment variables):
-c cmd : program passed in as string (terminates option list)
-h     : print this help message and exit (also -? or --help)
-m mod : run library module as a script (terminates option list)
-u     : force the stdout and stderr streams to be unbuffered
-V     : print the Python version number and exit (also --version)
-B, -b, -d, -E, -I, -O, -P, -q, -R, -s, -S, -v, -x, -W arg and -X opt
       : taken, and they change nothing in this build
Arguments:
file   : program read from script file
-      : program read from stdin (default; interactive mode if a tty)
arg ...: arguments passed to program in sys.argv[1:]
`

// run runs the python command line of inv in this process, which is a copy
// of hail that holds only the guest.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	name := inv.ShortName()
	if !inv.Whole {
		fmt.Fprintf(inv.Stderr, "%s: runs only as a process of its own\n", name)
		return applet.Exit(126)
	}
	c, err := parseArgs(inv.Args)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%v\n"+usage+"Try `python -h' for more information.\n", err, name)
		return applet.Exit(2)
	}
	switch c.mode {
	case modeVersion:
		fmt.Fprintln(inv.Stdout, version)
		return applet.Exit(0)
	case modeHelp:
		fmt.Fprintf(inv.Stdout, usage+help, name)
		return applet.Exit(0)
	case modeStdin:
		if !c.dash && inv.IsTerminal(0) {
			fmt.Fprintf(inv.Stderr, "%s: this build has no interactive mode; give a program with -c, -m or a file\n", name)
			return applet.Exit(2)
		}
	}
	var src []byte
	switch c.mode {
	case modeFile:
		src, err = readFile(inv, c.text)
		if err != nil {
			var pe *os.PathError
			msg := err
			if errors.As(err, &pe) {
				msg = pe.Err
			}
			fmt.Fprintf(inv.Stderr, "%s: can't open file %s: %s\n", name, pyQuote(inv.Abs(c.text)), errnoText(msg))
			return applet.Exit(2)
		}
	case modeStdin:
		if src, err = io.ReadAll(inv.Stdin); err != nil {
			fmt.Fprintf(inv.Stderr, "%s: %v\n", name, err)
			return applet.Exit(1)
		}
	}
	p, err := start(inv)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %v\n", name, err)
		return applet.Exit(1)
	}
	defer p.Close()
	return applet.Exit(report(inv, name, runProgram(ctx, p, inv, c, src)))
}

// environ returns the environment of the interpreter. On Windows it finds no
// file of the time zone of the system, so TZ gives it the zone.
func environ(inv *applet.Invocation) []string {
	if zone := hostZone(inv); zone != "" {
		return append(slices.Clone(inv.Env), "TZ="+zone)
	}
	return inv.Env
}

// hostZone returns the value of TZ that hail gives to the interpreter, or ""
// when the interpreter needs none.
func hostZone(inv *applet.Invocation) string {
	if _, ok := inv.Env.Lookup("TZ"); ok || runtime.GOOS != "windows" {
		return ""
	}
	return host.Zone(inv.Now(), time.Local)
}

// readFile reads the program file name.
func readFile(inv *applet.Invocation, name string) ([]byte, error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// start starts an interpreter with the files, the environment, the
// streams, the network and the programs of the process.
func start(inv *applet.Invocation) (*python.Python, error) {
	fsys, err := newStdlibFS()
	if err != nil {
		return nil, err
	}
	return python.New(python.Config{
		FS:        fsys,
		StdlibDir: stdlibDir,
		Env:       environ(inv),
		Stdin:     inv.Stdin,
		Stdout:    inv.Stdout,
		Stderr:    inv.Stderr,
		Dial:      func(string, string, string, int) bool { return true },
		Resolve:   func(string) bool { return true },
		Exec:      func(string, []string) bool { return true },
	})
}

// runProgram sets up sys and the directory of the interpreter p for the
// command line c, and runs its program. src is the program of a file or of
// the standard input.
func runProgram(ctx context.Context, p *python.Python, inv *applet.Invocation, c *command, src []byte) error {
	sys, err := p.Import(ctx, "sys")
	if err != nil {
		return err
	}
	osmod, err := p.Import(ctx, "os")
	if err != nil {
		return err
	}
	// A new interpreter starts in the directory /.
	if inv.Dir != "" {
		if _, err := osmod.CallMethod(ctx, "chdir", python.ValueOf(inv.Dir)); err != nil {
			return err
		}
	}
	if err := runPrelude(ctx, p, inv); err != nil {
		return err
	}
	if exe := executable(inv); exe != "" {
		if err := sys.SetAttr(ctx, "executable", python.ValueOf(exe)); err != nil {
			return err
		}
	}
	if c.unbuffered {
		for _, stream := range []string{"stdout", "stderr"} {
			if err := reconfigure(ctx, sys, stream); err != nil {
				return err
			}
		}
	}
	// sys.argv[0] and sys.path[0] are as CPython sets them.
	argv0, path0 := "", ""
	switch c.mode {
	case modeCommand:
		argv0 = "-c"
	case modeModule:
		argv0, path0 = "-m", inv.Dir
	case modeFile:
		argv0, path0 = c.text, path.Dir(shellPath(inv.Abs(c.text)))
	case modeStdin:
		if c.dash {
			argv0 = "-"
		}
	}
	if err := setArgv(ctx, p, sys, argv0, c.args); err != nil {
		return err
	}
	if err := insertPath(ctx, sys, path0); err != nil {
		return err
	}
	var runErr error
	switch c.mode {
	case modeModule:
		runErr = runModule(ctx, p, c.text)
	case modeCommand:
		runErr = execMain(ctx, p, python.ValueOf(c.text), "<string>", "")
	case modeFile:
		runErr = execMain(ctx, p, python.ValueOf(src), c.text, c.text)
	default:
		runErr = execMain(ctx, p, python.ValueOf(src), "<stdin>", "")
	}
	// A process of python flushes its streams at its end, before a
	// traceback.
	if err := flush(ctx, sys); err != nil && runErr == nil {
		return err
	}
	return runErr
}

// runPrelude runs the code of prelude in a namespace of its own. On Windows,
// the namespace also gets what the prelude needs to start a program through
// hail: the program file of hail, the TZ that hail set, and the names of the
// applets.
func runPrelude(ctx context.Context, p *python.Python, inv *applet.Invocation) error {
	builtins, err := p.Import(ctx, "builtins")
	if err != nil {
		return err
	}
	globals, err := p.NewDict(ctx)
	if err != nil {
		return err
	}
	var self string
	var names []python.Value
	if runtime.GOOS == "windows" {
		if len(inv.Self) != 0 {
			self = inv.Self[0]
		}
		for _, name := range applet.KnownNames() {
			names = append(names, python.ValueOf(name))
		}
	}
	applets, err := p.NewList(ctx, names...)
	if err != nil {
		return err
	}
	changed, err := p.NewDict(ctx)
	if err != nil {
		return err
	}
	if self != "" {
		for _, kv := range inv.Env {
			name, value, _ := strings.Cut(kv, "=")
			native := os.Getenv(name)
			if native == "" || native == value {
				continue
			}
			pair, err := p.NewList(ctx, python.ValueOf(value), python.ValueOf(native))
			if err != nil {
				return err
			}
			if err := changed.SetItem(ctx, python.ValueOf(name), pair); err != nil {
				return err
			}
		}
	}
	for name, v := range map[string]python.Value{
		"_hail_env":  changed,
		"_hail_self": python.ValueOf(self), "_hail_zone": python.ValueOf(hostZone(inv)), "_hail_applets": applets,
	} {
		if err := globals.SetItem(ctx, python.ValueOf(name), v); err != nil {
			return err
		}
	}
	code, err := builtins.CallMethod(ctx, "compile", python.ValueOf(prelude), python.ValueOf("<hail>"), python.ValueOf("exec"))
	if err != nil {
		return err
	}
	_, err = builtins.CallMethod(ctx, "exec", code, globals)
	return err
}

// flush flushes sys.stdout and sys.stderr, unless the program closed them.
func flush(ctx context.Context, sys python.ModuleValue) error {
	for _, name := range []string{"stdout", "stderr"} {
		v, err := sys.Attr(ctx, name)
		if err != nil {
			return err
		}
		stream, ok := v.(python.ObjectValue)
		if !ok {
			continue
		}
		closed, err := stream.Attr(ctx, "closed")
		if err != nil {
			return err
		}
		if b, ok := closed.(python.BoolValue); ok && b.Bool() {
			continue
		}
		if _, err := stream.CallMethod(ctx, "flush"); err != nil {
			return err
		}
	}
	return nil
}

// reconfigure makes the stream sys.<stream> write through, for -u.
func reconfigure(ctx context.Context, sys python.ModuleValue, stream string) error {
	v, err := sys.Attr(ctx, stream)
	if err != nil {
		return err
	}
	obj, ok := v.(python.ObjectValue)
	if !ok {
		return nil
	}
	_, err = obj.CallMethod(ctx, "reconfigure", python.Kwarg("write_through", python.ValueOf(true)))
	return err
}

// setArgv sets sys.argv to argv0 and args.
func setArgv(ctx context.Context, p *python.Python, sys python.ModuleValue, argv0 string, args []string) error {
	argv := make([]python.Value, 0, len(args)+1)
	argv = append(argv, python.ValueOf(argv0))
	for _, a := range args {
		argv = append(argv, python.ValueOf(a))
	}
	list, err := p.NewList(ctx, argv...)
	if err != nil {
		return err
	}
	return sys.SetAttr(ctx, "argv", list)
}

// insertPath puts dir in front of sys.path, as CPython puts there the
// directory of the program.
func insertPath(ctx context.Context, sys python.ModuleValue, dir string) error {
	v, err := sys.Attr(ctx, "path")
	if err != nil {
		return err
	}
	list, ok := v.(python.ListValue)
	if !ok {
		return nil
	}
	_, err = list.CallMethod(ctx, "insert", python.ValueOf(0), python.ValueOf(dir))
	return err
}

// execMain compiles src, with the name file, and runs it in the module
// __main__. path is the value of __file__, or empty.
func execMain(ctx context.Context, p *python.Python, src python.Value, file, path string) error {
	mainmod, err := p.Import(ctx, "__main__")
	if err != nil {
		return err
	}
	if path != "" {
		if err := mainmod.SetAttr(ctx, "__file__", python.ValueOf(path)); err != nil {
			return err
		}
	}
	globals, err := mainmod.Attr(ctx, "__dict__")
	if err != nil {
		return err
	}
	builtins, err := p.Import(ctx, "builtins")
	if err != nil {
		return err
	}
	code, err := builtins.CallMethod(ctx, "compile", src, python.ValueOf(file), python.ValueOf("exec"))
	if err != nil {
		return err
	}
	_, err = builtins.CallMethod(ctx, "exec", code, globals)
	return err
}

// runModule runs the module mod as __main__, as python -m does.
func runModule(ctx context.Context, p *python.Python, mod string) error {
	runpy, err := p.Import(ctx, "runpy")
	if err != nil {
		return err
	}
	_, err = runpy.CallMethod(ctx, "_run_module_as_main", python.ValueOf(mod), python.ValueOf(true))
	return err
}

// executable returns the path that runs this guest again, for
// sys.executable, or "" when no path does. A link named after the guest
// runs it. hail --applet=python3 has no such path.
func executable(inv *applet.Invocation) string {
	if !inv.Direct || len(inv.Args) == 0 {
		return ""
	}
	exe := inv.Args[0]
	if !strings.Contains(exe, "/") {
		path, err := inv.LookPath(exe)
		if err != nil {
			return ""
		}
		exe = path
	}
	return shellPath(inv.Abs(exe))
}

// shellPath returns the path p in the form of the shell, as in /c/x for C:/x
// on Windows, which the interpreter takes for an absolute path.
func shellPath(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	return vfs.HostMSYS().Shell(p)
}

// report writes what the end of a run err gives, as python does, and
// returns the status: the status of sys.exit, 1 and the traceback for an
// exception that no code caught, and 0 for a run that ended.
func report(inv *applet.Invocation, name string, err error) int {
	if err == nil {
		return 0
	}
	if code, ok := python.ExitCode(err); ok {
		return code
	}
	var pe *python.PythonError
	if errors.As(err, &pe) {
		tb := pe.Traceback
		if tb == "" {
			tb = pe.Error()
		}
		if !strings.HasSuffix(tb, "\n") {
			tb += "\n"
		}
		_, _ = io.WriteString(inv.Stderr, tb)
		return 1
	}
	fmt.Fprintf(inv.Stderr, "%s: %v\n", name, err)
	return 1
}

// pyQuote quotes s as the repr of a str of Python does, for the common
// case of a path.
func pyQuote(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}

// errnoText returns the text of err as python shows an OSError, as in
// [Errno 2] No such file or directory.
func errnoText(err error) string {
	text := err.Error()
	if text != "" {
		text = strings.ToUpper(text[:1]) + text[1:]
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("[Errno %d] %s", int(errno), text)
	}
	return text
}
