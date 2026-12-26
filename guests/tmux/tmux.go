// The guest needs a process of its own, which the browser does not give, and
// tmux starts its programs with the package os, which starts none under TinyGo
// (D111).

//go:build !tinygo && !js && !wasip1

// Package tmux is the guest tmux of hail (D96), a port of tmux, the terminal
// multiplexer, to pure Go. docs/TMUX.md holds the design.
//
// The guest always runs as a copy of hail with the name tmux (D52), and takes
// its arguments, its environment, its directory and its streams from the
// invocation. The server of tmux is one more copy, which the client starts and
// which goes on when the shell ends.
//
// tmux opens files and starts programs with the package os, and not through
// hail (D96).
package tmux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/guests/internal/host"
	"github.com/xo/hail/guests/tmux/internal/client"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/logfile"
	"github.com/xo/hail/guests/tmux/internal/server"
	"github.com/xo/hail/guests/tmux/internal/systemd"
	"github.com/xo/hail/vfs"
)

// Tmux is the guest tmux.
var Tmux = &applet.Command{Name: "tmux", Run: run}

// failure is the status of tmux for a command line that it refuses and for a
// client that cannot start.
const failure = 1

// serverWord is the first argument of a process that is a server. Only
// startServer gives it.
const serverWord = "\x01server"

// errNoSelf is the error of a client that cannot start a server.
var errNoSelf = errors.New("the program does not say how to start it again")

// run runs the tmux command line of inv in this process, which is a copy of
// hail that holds only the guest. The process is the client, or the server that
// a client started.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if res, refused := host.Refuse(inv); refused {
		return res
	}
	p, err := newProgram(inv)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %v\n", inv.ShortName(), err)
		return applet.Exit(failure)
	}
	if len(p.args) > 1 && p.args[1] == serverWord {
		return applet.Exit(p.runServer())
	}
	return applet.Exit(p.runClient(ctx))
}

// program is one run of tmux.
type program struct {
	inv *applet.Invocation

	// args are the name of the program and its arguments.
	args []string
	// stdin, stdout and stderr are the streams of inv. The client passes them
	// to the server, and can close them.
	stdin, stdout, stderr *os.File
	// dir is the directory of inv, and vars its environment, in the form of
	// the system.
	dir  string
	vars []string
}

// newProgram returns the program of inv. It fails when a stream of inv is not a
// file.
func newProgram(inv *applet.Invocation) (*program, error) {
	p := &program{inv: inv, args: arguments(inv.Args, inv.Self), dir: inv.Dir, vars: inv.Env}
	for i, s := range []struct {
		file   **os.File
		stream any
	}{{&p.stdin, inv.Stdin}, {&p.stdout, inv.Stdout}, {&p.stderr, inv.Stderr}} {
		f, ok := s.stream.(*os.File)
		if !ok {
			return nil, fmt.Errorf("descriptor %d is not a file", i)
		}
		*s.file = f
	}
	if runtime.GOOS == "windows" {
		p.dir, p.vars = native(vfs.HostMSYS(), p.dir, p.vars)
		p.vars = withShell(p.vars, inv.Hail())
	}
	return p, nil
}

// arguments returns the arguments args without the option --applet=tmux of
// self. A client on Unix starts the server under the name tmux, and hail gives
// every argument to an applet that runs under its own name (D48).
func arguments(args, self []string) []string {
	if len(self) == 2 && len(args) > 1 && args[1] == self[1] {
		return slices.Delete(slices.Clone(args), 1, 2)
	}
	return args
}

// native returns the directory dir and the environment env of an invocation in
// the form of Windows, because tmux opens files and starts programs without
// hail. A path of the shell that is on no drive and under no mount of m, such as
// /bin/bash, came from Windows in that form, and stays.
func native(m vfs.MSYS, dir string, env []string) (string, []string) {
	m.Root = ""
	out := make([]string, len(env))
	for i, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		list, _ := vfs.EnvPath(name)
		if v := m.NativeVar(dir, name, value); list || vfs.HasDrive(v) || strings.HasPrefix(v, `\\`) {
			kv = name + "=" + v
		}
		out[i] = kv
	}
	return m.NativeBackslash(dir), out
}

// withShell returns the environment env of tmux on Windows, which has no shell of
// the user in SHELL. So SHELL names the binary hail there. Then hail runs in a
// new pane, and runs the shell commands of tmux. A SHELL that is a path of
// Windows stays, and so does env without hail.
func withShell(env []string, hail string) []string {
	if hail == "" {
		return env
	}
	// The names of variables have no case on Windows.
	isShell := func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, "SHELL")
	}
	if i := slices.IndexFunc(env, isShell); i >= 0 {
		if _, shell, _ := strings.Cut(env[i], "="); vfs.HasDrive(shell) {
			return env
		}
	}
	return append(slices.DeleteFunc(slices.Clone(env), isShell), "SHELL="+hail)
}

// name returns the name of the program for its messages.
func (p *program) name() string {
	if len(p.args) == 0 {
		return "tmux"
	}
	return filepath.Base(p.args[0])
}

// errorf writes a message to the standard error.
func (p *program) errorf(format string, args ...any) { _, _ = fmt.Fprintf(p.stderr, format, args...) }

// setup is what the arguments and the environment say.
type setup struct {
	*program
	env          *environ.Env
	home         string
	flags        uint64
	features     feature.Set
	shellCommand string
	socketPath   string
	config       []string
	configQuiet  bool
	logLevel     int
}

func (s *setup) getenv(name string) string {
	e, _ := s.env.Find(name)
	return e.Value
}

// runClient runs the client, and returns its exit status.
func (p *program) runClient(ctx context.Context) int {
	s := &setup{program: p, env: new(environ.Env), configQuiet: true}
	for _, v := range p.vars {
		s.env.Put(v, 0)
	}
	s.home = s.homeDir()
	cwd := p.workingDir(s.getenv("PWD"))
	if cwd != "" {
		s.env.Set("PWD", 0, cwd)
	}
	s.config = s.expandPaths(configPaths)

	args, status, ok := s.parse(ctx)
	if !ok {
		return status
	}
	s.setUTF8()
	if cwd == "" {
		if cwd = s.home; cwd == "" {
			cwd = "/"
		}
	}
	if s.shellCommand != "" || len(args) == 0 || startsServer(args) {
		s.flags |= flags.StartServer
	}
	log := logfile.New(s.logLevel, p.dir)
	log.Open("client")
	defer log.Close()
	fd, err := systemd.SocketFD(p.inv.PID(), s.getenv)
	if err != nil {
		s.errorf("%v\n", err)
		return failure
	}
	return client.Run(client.Config{
		Args: args, ShellCommand: s.shellCommand, Flags: s.flags, Features: int32(s.features), SocketPath: s.socketPath,
		Stdin: p.stdin, Stdout: p.stdout, Stderr: p.stderr, Dir: cwd, Env: p.vars, Log: log,
		StartServer: s.startServer, Activated: fd != 0,
	})
}

// startsServer reports whether a command can start a server. A command that is
// wrong starts none, and the server that runs says what is wrong.
func startsServer(args []string) bool {
	list, err := new(cmdlang.Parser).Arguments(nil, cmdlang.StringValues(args))
	return err == nil && list.AnyHave(cmdlang.StartServer)
}

// serverConfig returns what a new server needs from this process.
func (s *setup) serverConfig() server.Config {
	return server.Config{
		SocketPath: s.socketPath, Flags: s.flags, LogLevel: s.logLevel, LogDir: s.dir,
		ConfigFiles: s.config, ConfigQuiet: s.configQuiet, Dir: s.getenv("PWD"), Home: s.home,
		Shell: s.defaultShell(), Name: s.name(), Self: s.inv.Self, Env: s.env.Environ(),
	}
}

// runServer is the process that startServer starts, and returns its exit status.
// The configuration arrives on the standard input.
func (p *program) runServer() int {
	var cfg server.Config
	if err := json.NewDecoder(p.stdin).Decode(&cfg); err != nil {
		p.errorf("%s: reading the configuration of the server: %v\n", p.name(), err)
		return failure
	}
	_ = p.stdin.Close()
	if err := p.adopt(&cfg); err != nil {
		p.errorf("%s: %v\n", p.name(), err)
		return failure
	}
	return server.Run(cfg)
}
