package applet

import (
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/xo/hail/internal/sigdie"
)

// This file holds what an applet needs that goes on as a process of its
// own, such as ssh-agent: the command that starts it again, the signals
// that end it, and the protection of the secrets in its memory.

// SelfOf returns the command that starts the applet name as a process of
// its own, when Self is the command of another applet of the same program.
// It is nil when the program holds one applet only.
func (inv *Invocation) SelfOf(name string) []string {
	if len(inv.Self) != 2 || !strings.HasPrefix(inv.Self[1], "--applet=") {
		return nil
	}
	return []string{inv.Self[0], "--applet=" + name}
}

// Hail returns the path of the binary of hail that runs the applet, in the
// shell or as a whole process, or "" in a standalone binary of an applet.
// sshd starts its sessions in hail when it runs from hail. Any other applet
// runs a program through Runner.
func (inv *Invocation) Hail() string {
	if self := inv.SelfOf(""); self != nil {
		return self[0]
	}
	return ""
}

// WatchSignals returns a channel that gets each signal of sigs that the
// process gets, in place of what the signal does, until the program calls
// stop. An applet in the shell gets a nil channel: the shell ends its
// context, with a [SignalCause].
func (inv *Invocation) WatchSignals(sigs ...syscall.Signal) (ch <-chan os.Signal, stop func()) {
	if !inv.Whole || len(sigs) == 0 {
		return nil, func() {}
	}
	c := make(chan os.Signal, 8)
	list := make([]os.Signal, len(sigs))
	for i, s := range sigs {
		list[i] = s
	}
	release := inv.unfinished.take(sigs)
	signal.Notify(c, list...)
	return c, sync.OnceFunc(func() {
		signal.Stop(c)
		release()
	})
}

// Unignored returns the signals of sigs that the process does not ignore. A
// wrapper watches only these, so that its program still ignores the others,
// as the programs of a list that ends with & do.
func (inv *Invocation) Unignored(sigs ...syscall.Signal) []syscall.Signal {
	var out []syscall.Signal
	for _, s := range sigs {
		if !sigdie.Ignored(s) {
			out = append(out, s)
		}
	}
	return out
}

// GuardMemory keeps the memory of the process from other processes of the
// user and from a core file, as far as the system can, for an applet that
// holds secrets for a long time. It does nothing for an applet in the
// shell.
func (inv *Invocation) GuardMemory() {
	if inv.Whole {
		guardMemory()
	}
}
