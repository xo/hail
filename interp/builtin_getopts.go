package interp

// This file follows getopts.rs of brush-builtins: getopts, which reads the
// options of a script or a function one at a time, as getopt of POSIX
// does.

import (
	"strconv"
	"strings"
)

// getoptsUsage is the usage of getopts.
const getoptsUsage = "getopts optstring name [arg ...]"

// getoptState is where getopts stands in a word of bundled options, such as
// -abc. lastInd is the value of OPTIND that getopts set last, and lastVar
// is the variable that held it. When OPTIND differs, the script moved it,
// and getopts starts again at the start of the word that OPTIND names. When
// another variable holds OPTIND, as after local OPTIND=1 in a function, the
// script set OPTIND again, and getopts starts again too.
type getoptState struct {
	charIndex int
	lastInd   int
	lastVar   *variable
}

// builtinGetopts is getopts.
func builtinGetopts(s *Shell, args []string) (int, error) {
	args = args[1:]
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' {
		return s.usageError("getopts", args[0][:2], getoptsUsage), nil
	}
	if len(args) < 2 {
		_, _ = s.files.writer(2).Write([]byte("getopts: usage: " + getoptsUsage + "\n"))
		return 2, nil
	}
	optstring, name := args[0], args[1]
	words := args[2:]
	if len(args) == 2 {
		words = s.params
	}
	silent := strings.HasPrefix(optstring, ":")
	if silent {
		optstring = optstring[1:]
	}
	report := true
	if v, ok := s.vars.get("OPTERR"); ok && strings.TrimSpace(v) == "0" {
		report = false
	}
	ind, reset := 1, true
	if v, ok := s.vars.get("OPTIND"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			ind, reset = n, false
		}
	}
	st := &s.getopt
	if reset || ind != st.lastInd || s.vars.lookup("OPTIND") != st.lastVar {
		st.charIndex = 0
	}
	i := ind - 1
	setInd := func() error {
		st.lastInd = i + 1
		err := s.assignVar("OPTIND", strconv.Itoa(i+1), false)
		st.lastVar = s.vars.lookup("OPTIND")
		return err
	}
	end := func() (int, error) {
		st.charIndex = 0
		i = min(i, len(words))
		_ = s.vars.unset("OPTARG")
		if err := setInd(); err != nil {
			return s.assignFailed(err)
		}
		if st, err := s.getoptsAssign(name, "?"); st != 0 || err != nil {
			return st, err
		}
		return 1, nil
	}
	if st.charIndex == 0 {
		if i >= len(words) {
			return end()
		}
		w := words[i]
		if len(w) < 2 || w[0] != '-' {
			return end()
		}
		if w == "--" {
			i++
			return end()
		}
		st.charIndex = 1
	}
	if i >= len(words) || st.charIndex >= len(words[i]) {
		st.charIndex = 0
		return end()
	}
	w := words[i]
	c := w[st.charIndex]
	st.charIndex++
	next := func() {
		if st.charIndex >= len(w) {
			i++
			st.charIndex = 0
		}
	}
	at := strings.IndexByte(optstring, c)
	var result, optarg string
	hasArg := false
	switch {
	case at < 0 || c == ':':
		next()
		result = "?"
		if silent {
			optarg, hasArg = string(c), true
		} else if report {
			s.getoptsError("illegal option -- " + string(c))
		}
	case at+1 < len(optstring) && optstring[at+1] == ':':
		switch {
		case st.charIndex < len(w):
			optarg, hasArg = w[st.charIndex:], true
			i++
			st.charIndex = 0
			result = string(c)
		case i+1 < len(words):
			optarg, hasArg = words[i+1], true
			i += 2
			st.charIndex = 0
			result = string(c)
		default:
			i++
			st.charIndex = 0
			if silent {
				result, optarg, hasArg = ":", string(c), true
			} else {
				result = "?"
				if report {
					s.getoptsError("option requires an argument -- " + string(c))
				}
			}
		}
	default:
		next()
		result = string(c)
	}
	if err := setInd(); err != nil {
		return s.assignFailed(err)
	}
	if hasArg {
		// bash reports an OPTARG that it cannot set, such as a read-only
		// one, and still sets the variable of the option.
		if err := s.assignVar("OPTARG", optarg, false); err != nil {
			if st, err := s.assignFailed(err); err != nil {
				return st, err
			}
		}
	} else {
		_ = s.vars.unset("OPTARG")
	}
	return s.getoptsAssign(name, result)
}

// getoptsAssign sets the variable of getopts to the option that it found.
func (s *Shell) getoptsAssign(name, value string) (int, error) {
	if !validAssignTarget(name) {
		s.errorf("getopts: `%s': not a valid identifier", name)
		return 1, nil
	}
	if err := s.assignVar(name, value, false); err != nil {
		return s.assignFailed(err)
	}
	return 0, nil
}

// getoptsError prints an error of getopts, after $0 alone, as bash does.
func (s *Shell) getoptsError(msg string) {
	_, _ = s.files.writer(2).Write([]byte(s.name + ": " + msg + "\n"))
}
