// Command probe checks that the parts hail stands on work when hail is built
// with TinyGo, as W2 of docs/BACKLOG.md asks. It is not part of hail.
//
// Each step names one thing that hail needs from the platform or from a
// sibling repository, and prints ok or the error:
//
//	pipe      two processes joined by a pipe, through os/exec
//	spawn     two processes joined by a pipe, one with a directory of its own
//	          and one in a process group of its own, started with raw system
//	          calls, which is how a shell can start a child under TinyGo
//	signal    SIGINT and SIGCHLD, through os/signal
//	color     a line of bash colored with the bash grammar of transit
//	config    a command line parsed with ox, and a YAML file loaded with it
//	terminal  rline on a real terminal, which gives the terminal to a child
//	          in its own process group and takes it back. Under TinyGo on
//	          Linux, the child starts as in spawn
//
// With no step named, probe runs every step but terminal, which needs a
// person or a pseudo-terminal at the keyboard. Build and run it with each
// compiler:
//
//	go build -o /tmp/probe-go ./internal/cmd/probe
//	tinygo build -o /tmp/probe-tinygo ./internal/cmd/probe
//	/tmp/probe-tinygo
//	/tmp/probe-tinygo terminal
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/xo/ox"
)

// step is one check.
type step struct {
	name string
	run  func(ctx context.Context) error
}

// steps are every check, in the order that probe runs them.
var steps = []step{
	{"pipe", probePipe},
	{"spawn", probeSpawn},
	{"signal", probeSignal},
	{"color", probeColor},
	{"config", probeConfig},
	{"terminal", probeTerminal},
}

// errSkipped is returned by a step that the platform cannot run.
var errSkipped = errors.New("skipped on this platform")

func main() {
	ox.Run(
		ox.Usage("probe", "checks what hail needs from the platform, under Go and TinyGo"),
		ox.Exec(run),
	)
}

// run runs the steps named in args, or every step but terminal.
func run(ctx context.Context, args []string) error {
	for _, name := range args {
		if !slices.ContainsFunc(steps, func(s step) bool { return s.name == name }) {
			return fmt.Errorf("finding step %q: no such step", name)
		}
	}
	failed := 0
	for _, s := range steps {
		switch {
		case len(args) == 0 && s.name == "terminal":
			continue
		case len(args) != 0 && !slices.Contains(args, s.name):
			continue
		}
		err := s.run(ctx)
		switch {
		case errors.Is(err, errSkipped):
			fmt.Printf("%-8s skipped: %v\n", s.name, err)
		case err != nil:
			failed++
			fmt.Printf("%-8s FAIL: %v\n", s.name, err)
		default:
			fmt.Printf("%-8s ok\n", s.name)
		}
	}
	if failed != 0 {
		fmt.Fprintf(os.Stderr, "%d of the steps failed\n", failed)
		os.Exit(1)
	}
	return nil
}
