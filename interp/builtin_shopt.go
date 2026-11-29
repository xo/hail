package interp

// This file follows shopt.rs of brush-builtins: shopt, which lists and
// changes the options of shopt, and with -o the options of set -o.

import (
	"strings"
)

// shoptUsage is the usage of shopt.
const shoptUsage = "shopt [-pqsu] [-o] [optname ...]"

// builtinShopt is shopt.
func builtinShopt(s *Shell, args []string) (int, error) {
	flags, names, bad := parseFlags(args[1:], "pqsuo")
	if bad != "" {
		return s.usageError("shopt", bad, shoptUsage), nil
	}
	if flags['s'] && flags['u'] {
		s.errorf("shopt: cannot set and unset shell options simultaneously")
		return 1, nil
	}
	setO := flags['o']
	valid := func(name string) bool {
		if setO {
			return isSetOption(name)
		}
		return isShoptOption(name)
	}
	get := func(name string) bool {
		if setO {
			return s.opts.on(name)
		}
		return s.opts.shopt[name]
	}
	invalid := func(name string) {
		if setO {
			s.errorf("shopt: %s: invalid option name", name)
			return
		}
		s.errorf("shopt: %s: invalid shell option name", name)
	}
	if flags['s'] || flags['u'] {
		on := flags['s']
		if len(names) == 0 {
			// shopt -s and shopt -u with no name list the options that are
			// on, or off.
			return s.listShopt(setO, flags['p'], func(v bool) bool { return v == on })
		}
		status := 0
		for _, name := range names {
			if !valid(name) {
				invalid(name)
				status = 1
				continue
			}
			if setO {
				_ = s.setOptionBuiltin(name, on)
				continue
			}
			_ = s.Shopt(name, on)
		}
		return status, nil
	}
	if len(names) == 0 {
		if flags['q'] {
			return 0, nil
		}
		return s.listShopt(setO, flags['p'], func(bool) bool { return true })
	}
	status := 0
	var b strings.Builder
	for _, name := range names {
		if !valid(name) {
			invalid(name)
			status = 1
			continue
		}
		on := get(name)
		if !on {
			status = 1
		}
		if !flags['q'] {
			b.WriteString(shoptLine(name, on, setO, flags['p'], 20))
		}
	}
	if st, err := s.writeOut("shopt", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// listShopt prints the options whose state keep selects: the options of
// shopt, or of set -o with setO. With commands, each line is a command
// that sets the option again.
func (s *Shell) listShopt(setO, commands bool, keep func(bool) bool) (int, error) {
	var b strings.Builder
	if setO {
		for _, opt := range setOptions {
			if on := s.opts.on(opt.name); keep(on) {
				b.WriteString(shoptLine(opt.name, on, true, commands, 15))
			}
		}
	} else {
		for _, name := range shoptNames {
			if on := s.opts.shopt[name]; keep(on) {
				b.WriteString(shoptLine(name, on, false, commands, 20))
			}
		}
	}
	return s.writeOut("shopt", b.String())
}

// shoptLine returns the line that shopt prints for an option: its name,
// padded to width, and its state, or with commands the command that sets
// it again. bash pads the names to 15 only in a list of every option of
// set -o.
func shoptLine(name string, on, setO, commands bool, width int) string {
	if commands {
		switch {
		case setO && on:
			return "set -o " + name + "\n"
		case setO:
			return "set +o " + name + "\n"
		case on:
			return "shopt -s " + name + "\n"
		}
		return "shopt -u " + name + "\n"
	}
	state := "off"
	if on {
		state = "on"
	}
	if len(name) < width {
		name += strings.Repeat(" ", width-len(name))
	}
	return name + "\t" + state + "\n"
}

// isShoptOption reports whether name is an option of shopt.
func isShoptOption(name string) bool {
	for _, n := range shoptNames {
		if n == name {
			return true
		}
	}
	return false
}
