//go:build unix

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/xo/rline"
	"golang.org/x/sys/unix"
)

// signalWait is how long the signal step waits for each signal.
const signalWait = 2 * time.Second

// probeSignal sends SIGINT to the probe itself, and runs a child so that
// SIGCHLD arrives, and waits for each through os/signal.
func probeSignal(context.Context) error {
	ch := make(chan os.Signal, 8)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGCHLD)
	defer signal.Stop(ch)
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		return fmt.Errorf("sending SIGINT: %w", err)
	}
	if err := waitSignal(ch, syscall.SIGINT); err != nil {
		return err
	}
	if err := runTrue(); err != nil {
		return err
	}
	return waitSignal(ch, syscall.SIGCHLD)
}

// waitSignal waits for want on ch, and drops any other signal.
func waitSignal(ch <-chan os.Signal, want os.Signal) error {
	timeout := time.After(signalWait)
	for {
		select {
		case got := <-ch:
			if got == want {
				return nil
			}
		case <-timeout:
			return fmt.Errorf("waiting for %v: none in %v", want, signalWait)
		}
	}
}

// childScript is what the child of the terminal step runs. It reads a line
// from the terminal, which only works while its group is in the foreground.
const childScript = `printf 'child: pid %s, pgid %s\n' "$$" "$(ps -o pgid= -p $$ | tr -d ' ')"
printf 'child, type a line: '
read -r line
printf 'child read: %s\n' "$line"`

// probeTerminal reads a line with rline, colored by transit, then gives the
// terminal to a child in its own process group, takes it back, and reads a
// second line.
func probeTerminal(ctx context.Context) error {
	fd := int(os.Stdin.Fd())
	if _, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err != nil {
		return fmt.Errorf("reading the foreground group of standard input: %w. The step needs a terminal", err)
	}
	hl, err := newHighlighter()
	if err != nil {
		return err
	}
	p, err := rline.New(
		rline.WithPrompt("", "> "),
		rline.WithHistory(false),
		rline.WithHighlighter(rline.HighlighterFunc(func(l *rline.LineStyle) {
			spans, err := hl.spans(ctx, []byte(l.Text()))
			if err != nil {
				return
			}
			for _, s := range spans {
				l.Style(s.start, s.end-s.start, style(s.name))
			}
		})),
	)
	if err != nil {
		return fmt.Errorf("starting rline: %w", err)
	}
	defer p.Close()
	for name, spec := range styles {
		p.DefineStyle(name, spec)
	}
	first, err := p.ReadLine("probe-1$ ")
	if err != nil {
		return fmt.Errorf("reading the first line: %w", err)
	}
	shell := unix.Getpgrp()
	err = p.Release(func(tty *os.File) error {
		return runInForeground(fd, shell, tty)
	})
	if err != nil {
		return err
	}
	second, err := p.ReadLine("probe-2$ ")
	if err != nil {
		return fmt.Errorf("reading the second line: %w", err)
	}
	_, _ = fmt.Fprintf(p, "first line: %q\nsecond line: %q\n", first, second)
	return nil
}

// runInForeground runs childScript in a process group of its own, with the
// terminal on fd given to that group, and then gives the terminal back to
// the group shell.
func runInForeground(fd, shell int, tty *os.File) error {
	pid, wait, err := startForeground(fd, tty)
	if err != nil {
		return err
	}
	pgid, perr := unix.Getpgid(pid)
	fg, ferr := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	werr := wait()
	// The group of the child ended, and the terminal still names it. A shell
	// takes the terminal back with TIOCSPGRP, and ignores SIGTTOU while it
	// does, because the shell is not in the foreground group yet.
	signal.Ignore(syscall.SIGTTOU)
	serr := unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, shell)
	signal.Reset(syscall.SIGTTOU)
	back, berr := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	switch {
	case perr != nil:
		return fmt.Errorf("reading the group of the child: %w", perr)
	case ferr != nil:
		return fmt.Errorf("reading the foreground group while the child ran: %w", ferr)
	case werr != nil:
		return fmt.Errorf("waiting for the child: %w", werr)
	case serr != nil:
		return fmt.Errorf("taking the terminal back: %w", serr)
	case berr != nil:
		return fmt.Errorf("reading the foreground group after the child: %w", berr)
	case pgid == shell:
		return errors.New("checking the group of the child: it ran in the group of the probe")
	case fg != pgid:
		return fmt.Errorf("checking the foreground while the child ran: group %d, want the group of the child, %d", fg, pgid)
	case back != shell:
		return fmt.Errorf("checking the foreground after the child: group %d, want the group of the probe, %d", back, shell)
	}
	fmt.Fprintf(tty, "probe: child group %d had the terminal, and group %d has it back\n", pgid, shell)
	return nil
}

// styles are the rline styles of the terminal step.
var styles = map[string]string{
	"hail-keyword":  "bold ansi-fuchsia",
	"hail-string":   "ansi-lime",
	"hail-comment":  "ansi-gray",
	"hail-variable": "ansi-red",
	"hail-function": "bold ansi-blue",
	"hail-operator": "ansi-teal",
	"hail-constant": "ansi-olive",
}

// style gives the rline style of a capture name, or none.
func style(name string) string {
	switch ansi(name) {
	case "1;35":
		return "hail-keyword"
	case "32":
		return "hail-string"
	case "90":
		return "hail-comment"
	case "31":
		return "hail-variable"
	case "1;34":
		return "hail-function"
	case "36":
		return "hail-operator"
	case "33":
		return "hail-constant"
	}
	return ""
}
