package interp

// This file follows trap.rs of brush-builtins: trap, which sets, resets and
// lists the traps. trap.go holds the traps and runs them.

import (
	"slices"
	"strconv"
	"strings"
)

// trapUsage is the usage of trap.
const trapUsage = "trap [-Plp] [[action] signal_spec ...]"

// builtinTrap is trap.
func builtinTrap(s *Shell, args []string) (int, error) {
	items, rest, oe := parseOpts(args[1:], "lpP")
	if oe != nil {
		return s.optFailed("trap", oe, trapUsage), nil
	}
	list, print, actionOnly, trapCmd := false, false, false, false
	for _, it := range items {
		switch it.c {
		case 'l':
			list = true
		case 'p':
			print, trapCmd = true, true
		case 'P':
			print, actionOnly = true, true
		}
	}
	if list {
		return s.writeOut("trap", signalColumns())
	}
	if trapCmd && actionOnly {
		s.errorf("trap: cannot specify both -p and -P")
		return 2, nil
	}
	if actionOnly && len(rest) == 0 {
		s.errorf("trap: -P requires at least one signal name")
		return 2, nil
	}
	if print || len(rest) == 0 {
		return s.printTraps(rest, actionOnly)
	}
	action := rest[0]
	specs := rest[1:]
	reset := action == "-"
	switch {
	case len(rest) == 1:
		if _, ok := signalNumber(action, true); !ok {
			_, _ = s.files.writer(2).Write([]byte("trap: usage: " + trapUsage + "\n"))
			return 2, nil
		}
		specs, reset = rest, true
	case isUnsignedNumber(action):
		// POSIX reads a first number as a signal, and resets every one.
		specs, reset = rest, true
	}
	status := 0
	for _, spec := range specs {
		n, ok := signalNumber(spec, true)
		if !ok {
			s.errorf("trap: %s: invalid signal specification", spec)
			status = 1
			continue
		}
		if t := s.traps[n]; t != nil && t.fixed {
			// A signal that the shell started with ignored stays so. A
			// reset of SIGINT gives the shell the handler of bash, which
			// ends it, though the trap stays.
			if reset && n == sigINT && (!s.isTop() || !s.opts.interactive && s.fam.hub != nil) {
				s.intReset = true
				s.intFreed = true
			}
			continue
		}
		s.freeSignal(n, reset, action)
		if n == sigINT && (reset || action != "") {
			s.intFreed = true
		}
		if reset {
			delete(s.traps, n)
			continue
		}
		s.traps[n] = &trap{action: action}
	}
	s.trapsChanged()
	return status, nil
}

// trapsChanged tells the receiver of signals and the queue of the process
// what the traps of s are now.
func (s *Shell) trapsChanged() {
	t := s.traps[sigCHLD]
	s.pending.chld.Store(t != nil && t.action != "" && !t.inherited)
	s.syncSignals()
}

// isUnsignedNumber reports whether s is a decimal number with no sign.
func isUnsignedNumber(s string) bool {
	return s != "" && digits(s)
}

// printTraps prints the traps of specs, or every trap, as commands that
// set them again. With actionOnly, it prints the action alone.
func (s *Shell) printTraps(specs []string, actionOnly bool) (int, error) {
	var nums []int
	status := 0
	if len(specs) == 0 {
		for n := range s.traps {
			nums = append(nums, n)
		}
		slices.Sort(nums)
	}
	for _, spec := range specs {
		n, ok := signalNumber(spec, true)
		if !ok {
			s.errorf("trap: %s: invalid signal specification", spec)
			status = 1
			continue
		}
		nums = append(nums, n)
	}
	var b strings.Builder
	for _, n := range nums {
		t := s.traps[n]
		if t == nil {
			continue
		}
		if actionOnly {
			b.WriteString(t.action + "\n")
			continue
		}
		b.WriteString("trap -- " + singleQuote(t.action) + " " + trapName(n) + "\n")
	}
	if st, err := s.writeOut("trap", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// singleQuote quotes s in single quotes, as sh_single_quote of bash does
// for the action of a trap and the value of an alias. A lone "'" becomes
// \', as in bash.
func singleQuote(s string) string {
	if s == "'" {
		return `\'`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// signalColumns returns the signals as trap -l and kill -l list them: in
// columns of five, each as its number and its name.
func signalColumns() string {
	var b strings.Builder
	table := signalTable()
	for i, e := range table {
		n := strconv.Itoa(e.num)
		if len(n) < 2 {
			n = " " + n
		}
		b.WriteString(n + ") " + e.name)
		if i%5 == 4 {
			b.WriteByte('\n')
		} else {
			b.WriteByte('\t')
		}
	}
	// bash ends a short last row with its tab and then a new line.
	if len(table)%5 != 0 {
		b.WriteByte('\n')
	}
	return b.String()
}

// digits reports whether s is empty or holds only decimal digits.
func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
