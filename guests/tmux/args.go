//go:build !tinygo && !js && !wasip1

package tmux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xo/ox"

	"github.com/xo/hail/guests/tmux/internal/client"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/logfile"
	"github.com/xo/hail/guests/tmux/internal/server"
	"github.com/xo/hail/guests/tmux/internal/systemd"
)

// serverWord is the first argument of a process that is a server. Only
// startServer gives it.
const serverWord = "\x01server"

// Program is one start of tmux. It reads nothing of the process around it but
// its user, its limits and its signals.
type Program struct {
	// Args are the name of the program and its arguments.
	Args []string
	// Stdin, Stdout and Stderr are the files of the program. Run can close
	// them.
	Stdin, Stdout, Stderr *os.File
	// Dir is the directory of the program, as an absolute path.
	Dir string
	// Env is the environment, as NAME=VALUE.
	Env []string
	// Self is the command that starts this program again: its path, and any
	// arguments before those of tmux. The server is such a second process.
	Self []string
}

// setup is what the arguments and the environment say.
type setup struct {
	*Program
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

// Run runs the program and returns its exit status. It never ends the process.
func (p *Program) Run() int {
	if len(p.Args) > 1 && p.Args[1] == serverWord {
		return p.runServer()
	}
	s := &setup{Program: p, env: new(environ.Env), configQuiet: true}
	for _, v := range p.Env {
		s.env.Put(v, 0)
	}
	s.home = homeDir(s.getenv)
	cwd := p.workingDir(s.getenv("PWD"))
	if cwd != "" {
		s.env.Set("PWD", 0, cwd)
	}
	s.config = s.expandPaths(configPaths)

	args, status, ok := s.parse()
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
	log := logfile.New(s.logLevel, p.Dir)
	log.Open("client")
	defer log.Close()
	fd, err := systemd.SocketFD(os.Getpid(), s.getenv)
	if err != nil {
		s.errorf("%v\n", err)
		return 1
	}
	return client.Run(client.Config{
		Args: args, ShellCommand: s.shellCommand, Flags: s.flags, Features: int32(s.features), SocketPath: s.socketPath,
		Stdin: p.Stdin, Stdout: p.Stdout, Stderr: p.Stderr, Dir: cwd, Env: p.Env, Log: log,
		StartServer: s.startServer, Activated: fd != 0,
	})
}

func (p *Program) errorf(format string, args ...any) { _, _ = fmt.Fprintf(p.Stderr, format, args...) }

func (s *setup) getenv(name string) string {
	e, _ := s.env.Find(name)
	return e.Value
}

// name returns the name of the program for its messages.
func (p *Program) name() string {
	if len(p.Args) == 0 {
		return "tmux"
	}
	return filepath.Base(p.Args[0])
}

func (p *Program) usage(status int) int {
	w := p.Stdout
	if status != 0 {
		w = p.Stderr
	}
	_, _ = fmt.Fprintf(w, "usage: %s [-2CDhlNuVv] [-c shell-command] [-f file] [-L socket-name]\n"+
		"            [-S socket-path] [-T features] [command [flags]]\n", p.name())
	return status
}

// errStop ends the reading of the flags, after one that ends the program.
var errStop = errors.New("the program ends")

// parse reads the flags, and returns the arguments after them. When ok is
// false, the program ends with status.
func (s *setup) parse() (args []string, status int, ok bool) {
	if len(s.Args) > 0 && strings.HasPrefix(s.Args[0], "-") {
		s.flags |= flags.Login
	}
	o := &commandLine{setup: s}
	err := ox.RunError(context.Background(),
		ox.Usage(s.name(), "the terminal multiplexer"), ox.Getopt(), ox.StopAtArg(), ox.Args(s.Args[min(len(s.Args), 1):]...),
		ox.Pipe(s.Stdin, s.Stdout, s.Stderr), o.flags(), ox.Exec(func(_ context.Context, a []string) error {
			args = a
			return nil
		}))
	var fe *ox.FlagError
	switch {
	case errors.Is(err, errStop):
		return nil, o.status, false
	case errors.As(err, &fe) && errors.Is(fe.Kind, ox.ErrMissingArgument):
		s.errorf("%s: option requires an argument -- %s\n", s.name(), strings.TrimPrefix(fe.Arg, "-"))
		return nil, s.usage(1), false
	case errors.As(err, &fe):
		// tmux has no long flag, so --name is an unknown flag -.
		s.errorf("%s: unknown option -- %.1s\n", s.name(), strings.TrimPrefix(fe.Arg, "-"))
		return nil, s.usage(1), false
	case err != nil:
		s.errorf("%s: %v\n", s.name(), err)
		return nil, 1, false
	}
	if len(args) > 0 && (s.shellCommand != "" || s.flags&flags.NoFork != 0) {
		return nil, s.usage(1), false
	}
	if !o.hasSocket && !o.hasLabel {
		s.socketPath, _, _ = strings.Cut(s.getenv("TMUX"), ",")
	}
	if s.socketPath == "" && !o.hasSocket {
		path, err := s.socketFor(o.label, o.hasLabel)
		if err != nil {
			s.errorf("%v\n", err)
			return nil, 1, false
		}
		s.socketPath = path
		s.flags |= flags.DefaultSocket
	}
	return args, 0, true
}

// commandLine holds what the flags say beside the setup. Hooks fill it in the
// order of the command line.
type commandLine struct {
	*setup
	label             string
	hasLabel, hasFile bool
	hasSocket         bool
	// status is the exit status with errStop.
	status int
}

// flags returns the flags of tmux. Each one has a letter only.
func (o *commandLine) flags() *ox.FlagSet {
	fs := ox.Flags()
	letter := func(name, letter, usage string, f func()) {
		fs = fs.Hook(name, usage, func(*ox.Context) error {
			f()
			return nil
		}, ox.Short(letter), ox.ShortOnly())
	}
	text := func(name, letter, usage string, f func(string)) {
		fs = fs.Var(name, usage, ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
			f(v)
			return nil
		}), ox.Short(letter), ox.ShortOnly())
	}
	set := func(f uint64) func() { return func() { o.setup.flags |= f } }
	letter("colors", "2", "the terminal has 256 colors", func() { feature.Parse("256", ":,", &o.features, nil) })
	text("command", "c", "run a shell command", func(v string) { o.shellCommand = v })
	letter("control", "C", "start in control mode", func() {
		if o.setup.flags&flags.Control != 0 {
			o.setup.flags |= flags.ControlControl
		}
		o.setup.flags |= flags.Control
	})
	letter("foreground", "D", "run the server in the foreground", set(flags.NoFork))
	text("file", "f", "read this file for the configuration", func(v string) {
		if !o.hasFile {
			o.config, o.hasFile = nil, true
		}
		o.config = append(o.config, v)
		o.configQuiet = false
	})
	fs = fs.Hook("usage", "show the usage and exit", func(*ox.Context) error {
		o.status = o.usage(0)
		return errStop
	}, ox.Short("h"), ox.ShortOnly())
	letter("login", "l", "act as a login shell", set(flags.Login))
	text("label", "L", "use the socket with this name", func(v string) { o.label, o.hasLabel = v, true })
	letter("no-start", "N", "start no server", set(flags.NoStartServer))
	letter("quiet", "q", "has no effect", func() {})
	text("socket", "S", "use this socket", func(v string) { o.socketPath, o.hasSocket = v, true })
	text("features", "T", "the terminal has these features", func(v string) { feature.Parse(v, ":,", &o.features, nil) })
	letter("utf8", "u", "the terminal takes UTF-8", set(flags.UTF8))
	// C tmux reads this one and prints its usage.
	fs = fs.Hook("unlink", "has no use", func(*ox.Context) error {
		o.status = o.usage(1)
		return errStop
	}, ox.Short("U"), ox.ShortOnly())
	letter("verbose", "v", "write a log", func() { o.logLevel++ })
	return fs.Hook("version", "show the version and exit", func(*ox.Context) error {
		_, _ = fmt.Fprintf(o.Stdout, "tmux %s\n", server.Version)
		return errStop
	}, ox.Short("V"), ox.ShortOnly())
}

// setUTF8 decides whether the terminal of the user takes UTF-8.
func (s *setup) setUTF8() {
	if _, ok := s.env.Find("TMUX"); ok {
		s.flags |= flags.UTF8
		return
	}
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToUpper(s.getenv(name)); v != "" {
			if strings.Contains(v, "UTF-8") || strings.Contains(v, "UTF8") {
				s.flags |= flags.UTF8
			}
			return
		}
	}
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
		SocketPath: s.socketPath, Flags: s.flags, LogLevel: s.logLevel, LogDir: s.Dir,
		ConfigFiles: s.config, ConfigQuiet: s.configQuiet, Dir: s.getenv("PWD"), Home: s.home,
		Shell: s.defaultShell(), Name: s.name(), Self: s.Self, Env: s.env.Environ(),
	}
}

// runServer is the process that startServer starts. The configuration arrives
// on the standard input.
func (p *Program) runServer() int {
	var cfg server.Config
	if err := json.NewDecoder(p.Stdin).Decode(&cfg); err != nil {
		p.errorf("%s: reading the configuration of the server: %v\n", p.name(), err)
		return 1
	}
	_ = p.Stdin.Close()
	if err := p.adopt(&cfg); err != nil {
		p.errorf("%s: %v\n", p.name(), err)
		return 1
	}
	return server.Run(cfg)
}

var errNoSelf = errors.New("the program does not say how to start it again")
