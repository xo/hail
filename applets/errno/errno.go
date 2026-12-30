// Package errno is the applet errno, which follows errno of moreutils (D47,
// D51). It prints the names, the numbers and the texts of the errors of the
// system.
package errno

import (
	"bufio"
	"context"
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/ox"
)

// Errno is the applet errno.
var Errno = &applet.Command{Name: "errno", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	return run(inv, hostTable())
}}

// mode says what errno does with its operands.
type mode int

// The modes. The last flag on the command line gives the mode.
const (
	modeLookUp mode = iota
	modeList
	modeSearch
)

// run runs errno with the errors table.
func run(inv *applet.Invocation, table []entry) applet.Result {
	m := modeLookUp
	set := func(to mode) func(*ox.Context) error {
		return func(*ox.Context) error {
			m = to
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "show the name, the number and the text of an error of the system",
		Operands: "[NAME|NUMBER|WORD]...",
		Flags: ox.Flags().
			Hook("list", "list every error", set(modeList), ox.Short("l")).
			Hook("search", "list the errors whose text holds every WORD", set(modeSearch), ox.Short("s")).
			Hook("search-all-locales", "do the same as --search, because hail has the texts of one language", set(modeSearch), ox.Short("S")),
		HelpShort: "h",
	})
	if !ok {
		return res
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	switch m {
	case modeList:
		for _, e := range table {
			e.write(out)
		}
	case modeSearch:
		search(out, table, operands)
	default:
		for _, arg := range operands {
			e, known, understood := lookUp(table, arg)
			switch {
			case known:
				e.write(out)
				continue
			case !understood:
				// The message follows the lines before it.
				if err := out.Flush(); err != nil {
					return inv.WriteError(err)
				}
				fmt.Fprintf(inv.Stderr, "ERROR: Not understood: %s\n", moreutils.Shown(inv, 2, arg))
			}
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// write writes the line of e.
func (e *entry) write(out *bufio.Writer) {
	// Flush gives the error of a write.
	_, _ = fmt.Fprintf(out, "%s %d %s\n", e.name, e.num, e.text)
}

// lookUp returns the first error of table with the name or the number arg.
// known is false when the table has no such error. understood is false when
// arg has the form of neither.
func lookUp(table []entry, arg string) (e *entry, known, understood bool) {
	if arg == "" {
		return nil, false, false
	}
	for i := range table {
		if strings.EqualFold(table[i].name, arg) {
			return &table[i], true, true
		}
	}
	switch c := arg[0]; {
	case c == 'E' || c == 'e':
		return nil, false, true
	case c >= '0' && c <= '9':
		n := leadingNumber(arg)
		for i := range table {
			if table[i].num == n {
				return &table[i], true, true
			}
		}
		return nil, false, true
	}
	return nil, false, false
}

// tooLarge is a number that no error has.
const tooLarge = 1 << 20

// leadingNumber returns the number of the digits at the start of s, as
// atoi(3) reads it, and tooLarge for a larger one.
func leadingNumber(s string) int {
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		if n = n*10 + int(s[i]-'0'); n > tooLarge {
			return tooLarge
		}
	}
	return n
}

// search writes the errors of table whose text holds each of words, in any
// case.
func search(out *bufio.Writer, table []entry, words []string) {
	for i, w := range words {
		words[i] = strings.ToLower(w)
	}
next:
	for _, e := range table {
		text := strings.ToLower(e.text)
		for _, w := range words {
			if !strings.Contains(text, w) {
				continue next
			}
		}
		e.write(out)
	}
}
