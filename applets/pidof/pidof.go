// Package pidof is the applet pidof, which follows pidof of procps-ng (D47,
// D51). It writes the IDs of the processes that run a program, from the
// part Procs of the host.
package pidof

import (
	"bufio"
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/ox"
)

// Pidof is the applet pidof.
var Pidof = &applet.Command{Name: "pidof", Run: run}

// options holds what the flags of pidof ask for.
type options struct {
	single, checkRoot, quiet, workers, scripts, threads bool
	omit                                                []string
	sep                                                 string
}

// run runs pidof.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{sep: " "}
	omit := ox.Default(func(_ *ox.Context, s string) error {
		o.omit = append(o.omit, strings.Split(s, ",")...)
		return nil
	})
	sep := ox.Default(func(_ *ox.Context, s string) error {
		// An empty separator is a zero byte.
		if s == "" {
			s = "\x00"
		}
		o.sep = s
		return nil
	})
	names, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the IDs of the processes that run each program",
		Operands:     "[PROGRAM]...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("single-shot", "write one ID only for each program", ox.Short("s"), ox.Bind(&o.single)).
			Bool("check-root", "leave out the processes with another root", ox.Short("c"), ox.Bind(&o.checkRoot)).
			Bool("q", "write nothing, and only set the status", ox.Short("q"), ox.ShortOnly(), ox.Bind(&o.quiet)).
			Bool("with-workers", "find the workers of the kernel too", ox.Short("w"), ox.Bind(&o.workers)).
			Bool("x", "find the shells that run the named scripts too", ox.Short("x"), ox.ShortOnly(), ox.Bind(&o.scripts)).
			Var("omit-pid", "leave out the processes PID, or %PPID for the parent", ox.HookT, ox.Short("o"), ox.Spec("PID,..."), omit).
			Bool("lightweight", "list the threads too", ox.Short("t"), ox.Bind(&o.threads)).
			Var("separator", "write SEP between two IDs", ox.HookT, ox.Short("S"), ox.Spec("SEP"), sep).
			Var("d", "same as -S", ox.HookT, ox.Short("d"), ox.ShortOnly(), ox.Spec("SEP"), sep),
	})
	if !ok {
		return res
	}
	// procps reads each omitted process as it reads the flags, so a bad
	// one gives its message before pidof reads /proc.
	var omitted []int
	ppid := false
	for _, s := range o.omit {
		if s == "%PPID" {
			ppid = true
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			inv.Errorf("illegal omit pid value (%s)!\n", s)
			continue
		}
		omitted = append(omitted, n)
	}
	procs, err := proc.Procs(inv)
	if err != nil {
		return applet.Exit(1)
	}
	all, err := proc.All(procs)
	if err != nil {
		return applet.Exit(1)
	}
	slices.Reverse(all)
	self, whole := proc.Self(inv)
	if ppid {
		if p, err := proc.Read(procs, self); err == nil {
			omitted = append(omitted, int(p.Field(proc.FieldPPID)))
		}
	}
	var root string
	if o.checkRoot {
		root, _ = procs.ReadLink(self, "root")
	}
	out := bufio.NewWriter(inv.Stdout)
	found := 0
	for _, name := range names {
		for _, p := range all {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			if whole && p.PID == self || slices.Contains(omitted, p.PID) || p.State() == 'Z' {
				continue
			}
			if o.checkRoot {
				if r, err := procs.ReadLink(p.PID, "root"); err != nil || r != root {
					continue
				}
			}
			if !matches(procs, p, name, o) {
				continue
			}
			if !o.quiet {
				if found > 0 {
					out.WriteString(o.sep)
				}
				out.WriteString(strconv.Itoa(p.PID))
			}
			found++
			if o.single {
				break
			}
		}
	}
	if found > 0 && !o.quiet {
		out.WriteString("\n")
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if found == 0 {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// shells holds the names of the interpreters whose script -x finds.
func shells() []string {
	return []string{"sh", "bash", "dash", "ksh", "zsh", "csh", "tcsh", "hail", "python", "python3", "perl"}
}

// matches reports whether the process p runs the program name: by the
// first argument, the executable or, for a worker of the kernel with -w,
// the name of the command.
func matches(procs applet.Procs, p *proc.Proc, name string, o options) bool {
	args := p.Cmdline()
	exe, _ := procs.ReadLink(p.PID, "exe")
	exe = strings.TrimSuffix(exe, " (deleted)")
	if len(args) == 0 {
		// Linux shows the arguments of every process. macOS and Windows
		// hide those of another user, and the name is what is left.
		if _, err := procs.ReadFile(p.PID, "cmdline"); errors.Is(err, syscall.EPERM) {
			return proc.SameName(exe, name) || proc.SameName(p.Comm, name)
		}
		return o.workers && proc.SameName(p.Comm, name)
	}
	if strings.Contains(name, "/") {
		if args[0] == name || proc.SameName(exe, name) {
			return true
		}
	} else if proc.SameName(proc.Base(args[0]), name) || exe != "" && proc.SameName(path.Base(exe), name) {
		return true
	}
	if o.scripts && len(args) > 1 && slices.Contains(shells(), path.Base(args[0])) {
		if args[1] == name || !strings.Contains(name, "/") && path.Base(args[1]) == name {
			return true
		}
	}
	return false
}
