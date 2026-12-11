package applet

import (
	"syscall"
)

// HostFiler is an optional method of a file of an invocation, such as
// inv.Stdin of an applet that runs in the shell. HostFile returns the
// reader or the writer that the caller of the shell gave for the file, such
// as the console of a host page, so that the part Terms of that host finds
// its terminal behind the file.
type HostFiler interface {
	HostFile() any
}

// TerminalChecker is an optional method of [Terminals]. IsTerminal reports
// whether the file f is a terminal, as isatty(3) says. A part Terms without
// it answers through Attr: a file is a terminal when Attr does not fail.
type TerminalChecker interface {
	IsTerminal(f any) bool
}

// IsTerminal reports whether the descriptor fd of inv is a terminal, as
// isatty says. It finds the file with [Invocation.Descriptor] and asks the
// part Terms of the host, so that a test can give a terminal. When Terms is
// nil, no descriptor is a terminal.
func (inv *Invocation) IsTerminal(fd int) bool {
	f, ok := inv.Descriptor(fd)
	t := inv.Host.Terms
	if !ok || t == nil {
		return false
	}
	if c, ok := t.(TerminalChecker); ok {
		return c.IsTerminal(f)
	}
	_, err := t.Attr(f)
	return err == nil
}

// TerminalSize returns the size of the window of the terminal on the
// descriptor fd of inv, from the part Terms of the host. It fails with
// ENOTTY when the descriptor is not a terminal.
func (inv *Invocation) TerminalSize(fd int) (WinSize, error) {
	if !inv.IsTerminal(fd) {
		return WinSize{}, syscall.ENOTTY
	}
	f, _ := inv.Descriptor(fd)
	return inv.Host.Terms.Size(f)
}
