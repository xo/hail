package applet

import "fmt"

// ModeTranslator is an optional part of [Terminals], for a system whose
// settings of a terminal have other bits than those of Linux, such as macOS.
// It gives the settings in the bits of Linux, as x86 and ARM have them. A
// setting that Linux does not have stays as it is.
type ModeTranslator interface {
	// LinuxAttr returns the settings of the terminal f.
	LinuxAttr(f any) (Termios, error)
	// SetLinuxAttr changes the settings of the terminal f. when is SetNow,
	// SetDrain or SetFlush.
	SetLinuxAttr(f any, when int, t Termios) error
}

// TerminalAttr returns the settings of the terminal f in the bits of Linux, on
// each system that has such settings. It fails with an error that wraps
// errors.ErrUnsupported on Windows, whose console has none.
func (inv *Invocation) TerminalAttr(f any) (Termios, error) {
	switch t := inv.Host.Terms.(type) {
	case nil:
		return Termios{}, fmt.Errorf("tcgetattr: %w", unsupported)
	case ModeTranslator:
		return t.LinuxAttr(f)
	default:
		return t.Attr(f)
	}
}

// SetTerminalAttr changes the settings of the terminal f to t, which holds the
// bits of Linux. when is SetNow, SetDrain or SetFlush.
func (inv *Invocation) SetTerminalAttr(f any, when int, t Termios) error {
	switch terms := inv.Host.Terms.(type) {
	case nil:
		return fmt.Errorf("tcsetattr: %w", unsupported)
	case ModeTranslator:
		return terms.SetLinuxAttr(f, when, t)
	default:
		return terms.SetAttr(f, when, t)
	}
}

// bitPair is a flag of the settings of a terminal, on Linux and on another
// system.
type bitPair struct {
	linux  uint32
	system uint64
}

// toLinux returns the flags of Linux for the flags of the other system.
func toLinux(flags uint64, pairs []bitPair) uint32 {
	var out uint32
	for _, p := range pairs {
		if flags&p.system == p.system {
			out |= p.linux
		}
	}
	return out
}

// fromLinux returns the flags old of the other system with each flag that
// pairs names changed to its value in the flags of Linux.
func fromLinux(old uint64, flags uint32, pairs []bitPair) uint64 {
	for _, p := range pairs {
		if flags&p.linux == p.linux {
			old |= p.system
		} else {
			old &^= p.system
		}
	}
	return old
}
