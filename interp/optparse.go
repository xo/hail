package interp

// This file reads the options of a builtin as internal_getopt of bash
// does, for the builtins whose options take values, such as read -d and
// mapfile -n.

import "strings"

// optItem is an option of a builtin, with its value.
type optItem struct {
	c   byte
	arg string
}

// optError is an option that a builtin does not take, or an option that
// lacks its value.
type optError struct {
	opt     string
	missing bool
}

// parseOpts reads the options at the start of args. spec holds the
// letters of the options, each one followed by ":" when it takes a value.
// A value follows its letter in the same word, or is the next word, even a
// word that starts with "-". The options end at "--", at "-", and at the
// first word that does not start with "-".
func parseOpts(args []string, spec string) ([]optItem, []string, *optError) {
	var items []optItem
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			return items, args[1:], nil
		}
		if len(a) < 2 || a[0] != '-' {
			break
		}
		args = args[1:]
		for i := 1; i < len(a); i++ {
			c := a[i]
			at := strings.IndexByte(spec, c)
			if at < 0 || c == ':' {
				return nil, nil, &optError{opt: "-" + string(c)}
			}
			if at+1 >= len(spec) || spec[at+1] != ':' {
				items = append(items, optItem{c: c})
				continue
			}
			switch {
			case i+1 < len(a):
				items = append(items, optItem{c: c, arg: a[i+1:]})
			case len(args) > 0:
				items = append(items, optItem{c: c, arg: args[0]})
				args = args[1:]
			default:
				return nil, nil, &optError{opt: "-" + string(c), missing: true}
			}
			break
		}
	}
	return items, args, nil
}

// optFailed prints the error of an option that parseOpts did not take,
// and the usage of the builtin name, and returns status 2.
func (s *Shell) optFailed(name string, e *optError, usage string) int {
	if e.missing {
		s.markFatal(fatalUsage)
		s.errorf("%s: %s: option requires an argument", name, e.opt)
		_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + usage + "\n"))
		return 2
	}
	return s.usageError(name, e.opt, usage)
}
