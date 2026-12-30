package moreutils

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
)

// Option is an option of a program that reads its options with the module
// Getopt::Long of Perl.
type Option struct {
	// Names holds the names, without dashes.
	Names []string
	// Set takes the value of the option, and "" for an option without one.
	Set func(value string)
	// Value is true for an option that takes a value.
	Value bool
}

// Options reads the options of inv as Getopt::Long reads them: with one dash
// or two, in any case, by any start of a name that only one option has, and
// between the operands, until "--". It writes a message for each option that
// is wrong, and then returns false.
func Options(inv *applet.Invocation, opts []Option) (operands []string, ok bool) {
	ok = true
	args := inv.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(operands, args[i+1:]...), ok
		}
		if len(a) < 2 || a[0] != '-' {
			operands = append(operands, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a[1:], "-"), "=")
		found := find(opts, name)
		switch {
		case len(found) == 0:
			fmt.Fprintf(inv.Stderr, "Unknown option: %s\n", Shown(inv, 2, name))
			ok = false
		case len(found) > 1:
			fmt.Fprintf(inv.Stderr, "Option %s is ambiguous\n", name)
			ok = false
		case !found[0].Value && hasValue:
			fmt.Fprintf(inv.Stderr, "Option %s does not take an argument\n", name)
			ok = false
		case !found[0].Value:
			found[0].Set("")
		case hasValue:
			found[0].Set(value)
		case i+1 < len(args) && (args[i+1] == "-" || !strings.HasPrefix(args[i+1], "-")):
			i++
			found[0].Set(args[i])
		default:
			fmt.Fprintf(inv.Stderr, "Option %s requires an argument\n", name)
			ok = false
		}
	}
	return operands, ok
}

// find returns the option of opts with the name name, or those that have a
// name that starts with it.
func find(opts []Option, name string) []*Option {
	if name == "" {
		return nil
	}
	name = strings.ToLower(name)
	var found []*Option
	for i := range opts {
		o := &opts[i]
		starts := false
		for _, n := range o.Names {
			if n == name {
				return []*Option{o}
			}
			starts = starts || strings.HasPrefix(n, name)
		}
		if starts {
			found = append(found, o)
		}
	}
	return found
}
