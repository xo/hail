// The guest needs a process of its own, which the browser does not give,
// and go-perl does not build with TinyGo. go-perl v0.4.0 does not build
// for a target whose int has 32 bits, because a constant of 8 GB overflows
// it (D65).

//go:build !tinygo && !js && !wasip1 && !386 && !arm && !mips && !mipsle

// Package perl is the guest perl of hail (D65). It runs
// Perl 5.44 from github.com/goccy/go-perl, which is Perl compiled to
// WebAssembly and translated to Go.
//
// The guest always runs as a copy of hail with the name perl (D52). That
// process gets the environment, the directory and the descriptors of the
// shell. The program is that process, as HostProcess of go-perl says: its
// process ID, its user, its signals and its descriptors are those of the
// process, and it reaches the files of the host, the network, the
// resolver, the system logger and the programs of the host. fork makes a
// pseudo-process inside the process, as perl does on Windows.
//
// go-perl keeps the reader of the command line of perl in a package that
// another module cannot import, so the guest has its own reader, in
// switches.go. It gives a goperl.Program to the interpreter.
package perl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	goperl "github.com/goccy/go-perl"
	goperlfs "github.com/goccy/go-perl/fs"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/guests/internal/host"
	"github.com/xo/hail/vfs"
)

// Perl is the guest perl.
var Perl = &applet.Command{Name: "perl", Run: run}

// failure is the status of perl for a command line that it refuses and for
// a program that it cannot start.
const failure = 255

// usage is the text of -h.
const usage = `
Usage: %s [switches] [--] [programfile] [arguments]
  -0[octal/hexadecimal] specify record separator (\0, if no argument)
  -a                    autosplit mode with -n or -p (splits $_ into @F)
  -C[number/list]       enables the listed Unicode features
  -c                    check syntax only (runs BEGIN and CHECK blocks)
  -e commandline        one line of program (several -e's allowed, omit programfile)
  -E commandline        like -e, but enables all optional features
  -f                    don't do $sitelib/sitecustomize.pl at startup
  -F/pattern/           split() pattern for -a switch (//'s are optional)
  -g                    read all input in one go (slurp), rather than line-by-line (alias for -0777)
  -i[extension]         edit <> files in place (makes backup if extension supplied)
  -Idirectory           specify @INC/#include directory (several -I's allowed)
  -l[octnum]            enable line ending processing, specifies line terminator
  -[mM][-]module        execute "use/no module..." before executing program
  -n                    assume "while (<>) { ... }" loop around program
  -p                    assume loop like -n but print line also, like sed
  -s                    enable rudimentary parsing for switches after programfile
  -S                    look for programfile using PATH environment variable
  -t                    enable tainting warnings
  -T                    enable tainting checks
  -U                    allow unsafe operations
  -v                    print version, patchlevel and license
  -w                    enable many useful warnings
  -W                    enable all warnings
  -x[directory]         ignore text before #!perl line (optionally cd to directory)
  -X                    disable all warnings

This build has no -d, -D, -u or -V.

`

// versionProgram prints the text of -v.
var versionProgram = []string{
	`use Config;`,
	`my ($r, $v, $s) = (sprintf('%vd', $^V) =~ /(\d+)\.(\d+)\.(\d+)/);`,
	`print "\nThis is perl $r, version $v, subversion $s ($^V) built for $Config{archname}\n\n";`,
	`print "Perl may be copied only under the terms of either the Artistic License or the\n";`,
	`print "GNU General Public License, which may be found in the Perl 5 source kit.\n\n";`,
	`print "This perl is go-perl, in hail.\n\n";`,
}

// run runs the perl command line of inv in this process, which is a copy
// of hail that holds only the guest.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, refused := host.Refuse(inv); refused {
		return res
	}
	name := inv.ShortName()
	c, err := parseSwitches(inv.Args[1:], inv.Env.Get)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%v.\n", err)
		return applet.Exit(failure)
	}
	switch c.action {
	case actionHelp:
		fmt.Fprintf(inv.Stdout, usage, name)
		return applet.Exit(0)
	case actionVersion:
		c.prog = goperl.Program{Code: versionProgram}
	}
	if c.search && c.prog.File != "" && !strings.Contains(c.prog.File, "/") {
		if path, err := inv.LookPath(c.prog.File); err == nil {
			c.prog.File = path
		}
	}
	p, err := start(inv)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %v\n", name, err)
		return applet.Exit(failure)
	}
	defer p.Close()
	if err := setUp(ctx, p, inv); err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %v\n", name, err)
		return applet.Exit(failure)
	}
	status, err := p.RunProgram(ctx, c.prog)
	return end(inv, name, status, err)
}

// start starts an interpreter with the files, the environment, the
// streams, the network and the programs of the process.
func start(inv *applet.Invocation) (*goperl.Perl, error) {
	// go-perl unpacks its standard library once for each user, into the
	// cache directory of the user, and each later start finds it there.
	lib, err := goperl.ExtractStdlib()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" {
		return startWindows(inv, vfs.HostMSYS().Shell(lib))
	}
	return goperl.New(goperl.Config{
		FS:                 goperlfs.NewHostFS(),
		StdlibDir:          lib,
		Env:                inv.Env,
		Stdin:              inv.Stdin,
		Stdout:             inv.Stdout,
		Stderr:             inv.Stderr,
		Dial:               func(string, string, string, int) bool { return true },
		Resolve:            func(string) bool { return true },
		Exec:               func(string, []string) bool { return true },
		Fork:               true,
		HostProcess:        true,
		InheritDescriptors: true,
		Syslog:             true,
	})
}

// startWindows starts an interpreter on Windows, with the standard library in
// the folder lib. go-perl does not know the paths that the shell uses there,
// so hail opens the files. The program is not the process, because go-perl
// then changes the directory of the process to the path of the shell, which
// Windows does not know. commandsProgram says how it starts another program.
func startWindows(inv *applet.Invocation, lib string) (*goperl.Perl, error) {
	env := inv.Env
	if _, ok := env.Lookup("TZ"); !ok {
		env = append(slices.Clone(env), "TZ="+zoneOf(inv))
	}
	return goperl.New(goperl.Config{
		FS:        &shellFS{FS: host.FS{NS: vfs.OS()}, root: volume(host.Shell(inv)), zones: goperlfs.NewMemFS()},
		StdlibDir: lib,
		Env:       env,
		Stdin:     inv.Stdin,
		Stdout:    inv.Stdout,
		Stderr:    inv.Stderr,
		Dial:      func(string, string, string, int) bool { return true },
		Resolve:   func(string) bool { return true },
		Exec:      func(string, []string) bool { return true },
		Fork:      true,
	})
}

// zoneOf returns the time zone of the system as a value of TZ, for an
// interpreter that finds no /etc/localtime.
func zoneOf(inv *applet.Invocation) string {
	return host.Zone(inv.Now(), inv.Zone())
}

// volume returns the root of the volume of the file name, as C:\ of
// C:\bin\hail.exe.
func volume(name string) string {
	return filepath.VolumeName(name) + string(filepath.Separator)
}

// shellFS is [host.FS] in the form that go-perl takes. It also has the time
// zones that are built into hail, for a TZ such as America/New_York, because
// Windows has no files of them.
type shellFS struct {
	host.FS
	root  string
	zones *goperlfs.MemFS
}

// HostRoot returns the folder that go-perl takes the name of a program and its
// directory from. commandsProgram names the file of hail below it.
func (s *shellFS) HostRoot() string { return s.root }

// zoneDir is the first folder where the C library of the interpreter looks for
// a time zone.
const zoneDir = "usr/share/zoneinfo/"

// zone makes the file name in s.zones when it is a time zone, and reports
// whether it did.
func (s *shellFS) zone(name string) bool {
	zone, ok := strings.CutPrefix(name, zoneDir)
	if !ok || zone == "" {
		return false
	}
	if _, err := s.zones.Stat(name); err == nil {
		return true
	}
	loc, err := time.LoadLocation(zone)
	return err == nil && s.zones.MkdirAll(path.Dir(name), 0o755) == nil &&
		s.zones.WriteFile(name, host.ZoneFile(loc), 0o644) == nil
}

// Stat returns the information of the file name.
func (s *shellFS) Stat(name string) (os.FileInfo, error) {
	fi, err := s.FS.Stat(name)
	if err != nil && s.zone(name) {
		return s.zones.Stat(name)
	}
	return fi, err
}

// OpenFile opens the file name.
func (s *shellFS) OpenFile(name string, flag int, perm os.FileMode) (goperlfs.File, error) {
	f, err := s.FS.OpenFile(name, flag, perm)
	if err != nil {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE) == 0 && s.zone(name) {
			return s.zones.OpenFile(name, flag, perm)
		}
		return nil, err
	}
	return f, nil
}

// setUpProgram is a routine that puts the interpreter in the directory of
// the process, which a new interpreter does not start in, and sets $^X when
// its second argument is defined.
const setUpProgram = `sub {
    my ($dir, $exe) = @_;
    Internals::start_directory($dir) or die "chdir $dir: $!\n";
    $^X = $exe if defined $exe;
    return;
}`

// setUp runs setUpProgram in the interpreter p for the invocation inv.
func setUp(ctx context.Context, p *goperl.Perl, inv *applet.Invocation) error {
	exe := goperl.Value(goperl.Undef())
	if path := host.Executable(inv); path != "" {
		exe = goperl.ValueOf(path)
	}
	if err := call(ctx, p, setUpProgram, goperl.ValueOf(inv.Dir), exe); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		return setUpCommands(ctx, p, inv)
	case "linux", "darwin":
		return nil
	}
	return setUpKill(ctx, p, inv)
}

// call calls the routine with the source src in the interpreter p.
func call(ctx context.Context, p *goperl.Perl, src string, args ...goperl.Value) error {
	r, err := p.Eval(ctx, src)
	if err != nil {
		return err
	}
	if r.Error != nil {
		return r.Error
	}
	ref, err := goperl.As[goperl.RefValue](r.Value)
	if err != nil {
		return err
	}
	v, err := ref.Deref(ctx)
	if err != nil {
		return err
	}
	routine, err := goperl.As[goperl.CodeValue](v)
	if err != nil {
		return err
	}
	_, err = routine.CallScalar(ctx, args...)
	return err
}

// end returns the result of a run that ended with status and err. A signal
// that ended the program ends the process with the same signal.
func end(inv *applet.Invocation, name string, status int, err error) applet.Result {
	var killed *goperl.SignalError
	if errors.As(err, &killed) {
		if sig, ok := hostSignal(killed.Signal); ok {
			return applet.Killed(sig)
		}
		return applet.Exit(128 + killed.Signal)
	}
	var pe *goperl.PerlError
	switch {
	case err == nil:
		return applet.Exit(status)
	case errors.As(err, &pe):
		msg := pe.Message
		if !strings.HasSuffix(msg, "\n") {
			msg += "\n"
		}
		fmt.Fprint(inv.Stderr, msg)
	default:
		fmt.Fprintf(inv.Stderr, "%s: %v\n", name, err)
	}
	if status == 0 {
		status = failure
	}
	return applet.Exit(status)
}

// linuxSignals names the signals by their numbers on Linux, which go-perl
// gives on every system.
var linuxSignals = [...]string{
	1: "HUP", 2: "INT", 3: "QUIT", 4: "ILL", 5: "TRAP", 6: "ABRT", 7: "BUS",
	8: "FPE", 9: "KILL", 10: "USR1", 11: "SEGV", 12: "USR2", 13: "PIPE",
	14: "ALRM", 15: "TERM", 16: "STKFLT", 17: "CHLD", 18: "CONT", 19: "STOP",
	20: "TSTP", 21: "TTIN", 22: "TTOU", 23: "URG", 24: "XCPU", 25: "XFSZ",
	26: "VTALRM", 27: "PROF", 28: "WINCH", 29: "IO", 30: "PWR", 31: "SYS",
}

// hostSignal returns the signal of this system with the Linux number n.
func hostSignal(n int) (syscall.Signal, bool) {
	if n <= 0 || n >= len(linuxSignals) || linuxSignals[n] == "" {
		return 0, false
	}
	return signame.Parse(linuxSignals[n])
}
