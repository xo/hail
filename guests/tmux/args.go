//go:build !tinygo && !js && !wasip1

package tmux

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xo/ox"

	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/server"
)

// usage writes how tmux is called, and returns status.
func (p *program) usage(status int) int {
	w := p.stdout
	if status != 0 {
		w = p.stderr
	}
	_, _ = fmt.Fprintf(w, "usage: %s [-2CDhlNuVv] [-c shell-command] [-f file] [-L socket-name]\n"+
		"            [-S socket-path] [-T features] [command [flags]]\n", p.name())
	return status
}

// errStop ends the reading of the flags, after one that ends the program.
var errStop = errors.New("the program ends")

// parse reads the flags, and returns the arguments after them. When ok is
// false, the program ends with status.
func (s *setup) parse(ctx context.Context) (args []string, status int, ok bool) {
	if len(s.args) > 0 && strings.HasPrefix(s.args[0], "-") {
		s.flags |= flags.Login
	}
	o := &commandLine{setup: s}
	err := ox.RunError(ctx,
		ox.Usage(s.name(), "the terminal multiplexer"), ox.Getopt(), ox.StopAtArg(), ox.Args(s.args[min(len(s.args), 1):]...),
		ox.Pipe(s.stdin, s.stdout, s.stderr), o.flags(), ox.Exec(func(_ context.Context, a []string) error {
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
		_, _ = fmt.Fprintf(o.stdout, "tmux %s\n", server.Version)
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
