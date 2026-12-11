// Package app is the command hail, as a package that another module can
// import (W86). The package main at the root of the module calls Main. A
// module that adds commands of its own to hail, such as a guest of D52,
// has a main of its own that calls Main with WithApplets.
//
// main.go follows src/entry.rs and src/args.rs of brush-shell, startup.go
// reads the startup files by the name of hail and its mode (D19), and
// package repl runs the interactive shell.
package app

import (
	"slices"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Option is an option of Main.
type Option func(*options)

// options holds what the options of Main give.
type options struct {
	applets []*applet.Command
	files   vfs.Namespace
}

// WithApplets adds the commands cmds, which the shell runs by their names
// as it runs its applets. A command of cmds wins over an applet of the
// build with the same name. An interactive shell runs each one as a job of
// its own, as it runs less, so that the command can take the terminal.
//
// Where hail can start a process, a command that the project does not
// know as an applet runs in a copy of hail, as a guest does (D52). In the
// browser, where hail cannot start one, it runs in the process of the
// shell, and must take its files, its environment, its directory, its
// terminal and the programs that it runs from its [applet.Invocation].
func WithApplets(cmds ...*applet.Command) Option {
	return func(o *options) {
		o.applets = append(o.applets, cmds...)
	}
}

// WithFiles gives the file system of the shells that the host page starts,
// in the browser build. Without it, the shells share a new file system in
// memory. The option changes nothing in another build, where the shell
// reaches the files of the system.
func WithFiles(ns vfs.Namespace) Option {
	return func(o *options) {
		o.files = ns
	}
}

// apply applies the options opts to the registry of the applets and to
// the files of the page.
func apply(opts []Option) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if o.files != nil {
		files = o.files
	}
	if len(o.applets) == 0 {
		return
	}
	extra := make(map[string]*applet.Command, len(o.applets))
	for _, cmd := range o.applets {
		extra[cmd.Name] = cmd
		if !applet.IsKnown(cmd.Name) {
			applet.AddKnown(cmd.Name, applet.Info{Program: cmd.Name, Job: applet.JobAlways, Process: true})
		}
	}
	builtin := lookupApplet
	lookupApplet = func(name string) *applet.Command {
		if cmd, ok := extra[name]; ok {
			return cmd
		}
		return builtin(name)
	}
	names := appletNames
	appletNames = func() []string {
		list := names()
		for _, cmd := range o.applets {
			if !slices.Contains(list, cmd.Name) {
				list = append(list, cmd.Name)
			}
		}
		return list
	}
	hasApplets = func() bool {
		return true
	}
}

// files is the file system of the shells that the host page starts, in the
// browser build.
var files vfs.Namespace = vfs.NewMem()
