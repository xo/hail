// Package sockets holds what the applets ss and netstat share: the reader of
// their options, the names of ports, protocols, hosts and links, and the
// processes that have a socket. The sockets themselves come from the part
// SocketTable of the host.
package sockets

import (
	"fmt"
	"slices"
	"strings"
)

// Option is an option of ss or netstat.
type Option struct {
	// Name is what Getopt gives to its caller. Options with one Name are the
	// same option.
	Name string
	// Short is the letter of the option, or 0.
	Short byte
	// Long is the long name, or "".
	Long string
	// Value says that the option takes a value.
	Value bool
}

// Getopt reads args as getopt_long of glibc reads them, in their order, and
// calls set for each option. The order counts for both programs, where a
// later option can win over an earlier one. It returns the operands. An
// operand can come before an option, unless posix is true. The error has the
// text of glibc, or is an error of set.
func Getopt(args []string, opts []Option, posix bool, set func(name, value string) error) ([]string, error) {
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(rest, args[i+1:]...), nil
		case len(a) < 2 || a[0] != '-':
			if posix {
				return append(rest, args[i:]...), nil
			}
			rest = append(rest, a)
			continue
		case a[1] == '-':
			name, value, eq := strings.Cut(a[2:], "=")
			o, err := findLong(opts, name)
			if err != nil {
				return nil, err
			}
			switch {
			case o.Value && !eq:
				if i++; i == len(args) {
					return nil, fmt.Errorf("option '--%s' requires an argument", o.Long)
				}
				value = args[i]
			case !o.Value && eq:
				return nil, fmt.Errorf("option '--%s' doesn't allow an argument", o.Long)
			}
			if err := set(o.Name, value); err != nil {
				return nil, err
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			k := slices.IndexFunc(opts, func(o Option) bool { return o.Short == a[j] && a[j] != 0 })
			if k < 0 {
				return nil, fmt.Errorf("invalid option -- '%s'", printable(a[j:j+1]))
			}
			value := ""
			if opts[k].Value {
				if value = a[j+1:]; value == "" {
					if i++; i == len(args) {
						return nil, fmt.Errorf("option requires an argument -- '%c'", a[j])
					}
					value = args[i]
				}
				j = len(a)
			}
			if err := set(opts[k].Name, value); err != nil {
				return nil, err
			}
		}
	}
	return rest, nil
}

// findLong returns the option whose long name is name, or the one that name
// abbreviates.
func findLong(opts []Option, name string) (Option, error) {
	var found []Option
	for _, o := range opts {
		switch {
		case o.Long == "" || !strings.HasPrefix(o.Long, name):
		case o.Long == name:
			return o, nil
		default:
			found = append(found, o)
		}
	}
	if len(found) == 0 {
		return Option{}, fmt.Errorf("unrecognized option '--%s'", printable(name))
	}
	for _, o := range found[1:] {
		if o.Name != found[0].Name {
			var b strings.Builder
			for _, o := range found {
				fmt.Fprintf(&b, " '--%s'", o.Long)
			}
			return Option{}, fmt.Errorf("option '--%s' is ambiguous; possibilities:%s", name, b.String())
		}
	}
	return found[0], nil
}

// printable returns s with ? for each byte that is not a printable character
// of ASCII.
func printable(s string) string {
	return Clean(s, false)
}
