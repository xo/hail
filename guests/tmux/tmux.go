// The guest needs a process of its own, which the browser does not give, and
// github.com/xo/tmux starts its programs with the package os, which starts none
// under TinyGo (D94).

//go:build !tinygo && !js && !wasip1

// Package tmux is the guest tmux of hail (D94). It runs
// github.com/xo/tmux, a port of tmux to pure Go.
//
// The guest always runs as a copy of hail with the name tmux (D52), so it
// takes its environment, its directory and its files from the process. The
// server of tmux is one more copy, which the client starts and which goes on
// when the shell ends.
package tmux

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/tmux"
)

// Tmux is the guest tmux.
var Tmux = &applet.Command{Name: "tmux", Run: run}

// run runs tmux in this process, which is a copy of hail that holds only the
// guest. The process is the client, or the server that a client started.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	if !inv.Whole {
		fmt.Fprintf(inv.Stderr, "%s: runs only as a process of its own\n", inv.ShortName())
		return applet.Exit(126)
	}
	// A directory that is gone has no name, and tmux goes on without one.
	dir, err := os.Getwd()
	if err != nil {
		dir = ""
	}
	p := tmux.Program{
		Args:   arguments(inv.Args, inv.Self),
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Dir:    dir,
		Env:    environment(runtime.GOOS, os.Environ(), inv.Hail()),
		Self:   inv.Self,
	}
	return applet.Exit(p.Run())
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

// environment returns the environment env of tmux on the system goos. Windows
// has no shell of the user in SHELL, so there SHELL names the binary hail. Then
// hail runs in a new pane, and runs the shell commands of tmux. A SHELL that
// is a path of Windows stays.
func environment(goos string, env []string, hail string) []string {
	if goos != "windows" || hail == "" {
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
