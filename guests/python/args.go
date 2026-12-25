//go:build !tinygo && !js && !wasip1

package python

import (
	"errors"
	"fmt"
	"strings"
)

// mode is what a command line of python runs.
type mode int

// The values of mode.
const (
	// modeStdin runs the program that the standard input holds.
	modeStdin mode = iota
	// modeCommand runs the program of -c.
	modeCommand
	// modeModule runs the module of -m as __main__.
	modeModule
	// modeFile runs a program file.
	modeFile
	// modeVersion prints the version, for -V.
	modeVersion
	// modeHelp prints the usage, for -h.
	modeHelp
)

// command is one parsed command line of python.
type command struct {
	mode mode
	// text is the program of -c, the module of -m or the program file.
	text string
	// args holds the arguments after the program, sys.argv[1:].
	args []string
	// unbuffered is -u.
	unbuffered bool
	// dash is true when the program is "-", which python names in argv.
	dash bool
}

// errUsage is a command line that python refuses. Its text goes before
// the line of usage.
type errUsage struct {
	msg string
}

func (e *errUsage) Error() string {
	return e.msg
}

// noEffect holds the options that python takes and that change nothing
// here. Each one that takes an argument maps to true.
var noEffect = map[byte]bool{
	'B': false, 'E': false, 'I': false, 'O': false, 'P': false, 'R': false,
	'S': false, 'b': false, 'd': false, 'q': false, 's': false, 'v': false,
	'x': false, 'W': true, 'X': true,
}

// parseArgs reads the command line args of python, with args[0] the name
// of the program. It follows the rules of CPython: options of one letter
// can share a word, and -c, -m, -W and -X take the rest of the word or the
// next word.
func parseArgs(args []string) (*command, error) {
	if len(args) > 0 {
		args = args[1:]
	}
	c := &command{}
	for len(args) > 0 {
		a := args[0]
		if a == "-" {
			c.dash = true
			c.args = args[1:]
			return c, nil
		}
		if len(a) < 2 || a[0] != '-' {
			c.mode, c.text, c.args = modeFile, a, args[1:]
			return c, nil
		}
		args = args[1:]
		if strings.HasPrefix(a, "--") {
			switch a {
			case "--":
				if len(args) > 0 && args[0] != "-" {
					c.mode, c.text, c.args = modeFile, args[0], args[1:]
				} else if len(args) > 0 {
					c.dash, c.args = true, args[1:]
				}
				return c, nil
			case "--version":
				c.mode = modeVersion
				return c, nil
			case "--help", "--help-all", "--help-env", "--help-xoptions":
				c.mode = modeHelp
				return c, nil
			}
			return nil, &errUsage{msg: "Unknown option: " + a}
		}
		for i := 1; i < len(a); i++ {
			ch := a[i]
			switch ch {
			case 'c', 'm':
				text := a[i+1:]
				if text == "" {
					if len(args) == 0 {
						return nil, &errUsage{msg: fmt.Sprintf("Argument expected for the -%c option", ch)}
					}
					text, args = args[0], args[1:]
				}
				c.mode, c.text, c.args = modeCommand, text, args
				if ch == 'm' {
					c.mode = modeModule
				}
				return c, nil
			case 'V':
				c.mode = modeVersion
				return c, nil
			case 'h', '?':
				c.mode = modeHelp
				return c, nil
			case 'u':
				c.unbuffered = true
			default:
				takes, ok := noEffect[ch]
				switch {
				case !ok:
					return nil, &errUsage{msg: fmt.Sprintf("Unknown option: -%c", ch)}
				case takes && i+1 == len(a):
					if len(args) == 0 {
						return nil, &errUsage{msg: fmt.Sprintf("Argument expected for the -%c option", ch)}
					}
					args = args[1:]
					i = len(a)
				case takes:
					i = len(a)
				}
			}
		}
	}
	return c, nil
}

// isUsage reports whether err is a command line that python refuses.
func isUsage(err error) bool {
	var u *errUsage
	return errors.As(err, &u)
}
