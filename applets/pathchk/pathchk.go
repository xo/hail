// Package pathchk is the applet pathchk, which follows pathchk of GNU
// coreutils (D47, D51).
package pathchk

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Pathchk is the applet pathchk.
var Pathchk = &applet.Command{Name: "pathchk", Run: run}

// The limits of POSIX that -p checks, _POSIX_PATH_MAX less the NUL at the
// end and _POSIX_NAME_MAX, and the limits of Linux that the check of the
// file system takes.
const (
	posixPathMax = 255
	posixNameMax = 14
	linuxPathMax = 4095
	linuxNameMax = 255
)

// options holds what the flags of pathchk ask for.
type options struct {
	basic, extra bool
}

// run runs pathchk.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	names, res, ok := inv.Parse(applet.Spec{
		Usage:         "report names of files that are not valid or not portable",
		Operands:      "NAME...",
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("p", "check for most POSIX systems", ox.Short("p"), ox.ShortOnly(), ox.Bind(&o.basic)).
			Bool("P", "check for empty names and a leading -", ox.Short("P"), ox.ShortOnly(), ox.Bind(&o.extra)).
			Hook("portability", "check for every POSIX system, the same as -p -P", func(*ox.Context) {
				o.basic, o.extra = true, true
			}),
	})
	if !ok {
		return res
	}
	if len(names) == 0 {
		return inv.Usage(1, "missing operand")
	}
	status := 0
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		if !check(inv, o, name) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// check checks the name name, reports the first problem, and reports
// whether name passed.
func check(inv *applet.Invocation, o options, name string) bool {
	if name == "" && (o.basic || o.extra) {
		inv.Errorf("empty file name")
		return false
	}
	if o.extra {
		for _, c := range strings.Split(name, "/") {
			if strings.HasPrefix(c, "-") {
				inv.Errorf("leading '-' in a component of file name %s", inv.QuoteAlways(name))
				return false
			}
		}
	}
	if o.basic {
		if bad, ok := nonPortable(name, inv.UTF8()); ok {
			inv.Errorf("non-portable character %s in file name %s", inv.Quote(bad), inv.QuoteAlways(name))
			return false
		}
		return checkLength(inv, name, posixPathMax, posixNameMax)
	}
	// The kernel refuses a name that is too long before it looks for the
	// file, so the check comes first, as the error of lstat.
	if tooLong(name) {
		inv.Error(&fs.PathError{Op: "lstat", Path: name, Err: syscall.ENAMETOOLONG})
		return false
	}
	_, err := inv.Lstat(name)
	switch {
	case name == "":
		// An empty name names no file, and is not one that can be made.
	case err == nil:
		return true
	case errors.Is(err, fs.ErrNotExist):
		return checkLength(inv, name, linuxPathMax, linuxNameMax)
	}
	inv.Error(err)
	return false
}

// tooLong reports whether Linux refuses the name name as too long.
func tooLong(name string) bool {
	if len(name) > linuxPathMax {
		return true
	}
	for _, c := range strings.Split(name, "/") {
		if len(c) > linuxNameMax {
			return true
		}
	}
	return false
}

// checkLength checks the length of name, and of each of its elements,
// against the limits pathMax and nameMax.
func checkLength(inv *applet.Invocation, name string, pathMax, nameMax int) bool {
	if len(name) > pathMax {
		inv.Errorf("limit %d exceeded by length %d of file name %s", pathMax, len(name), inv.QuoteAlways(name))
		return false
	}
	for _, c := range strings.Split(name, "/") {
		if len(c) > nameMax {
			inv.Errorf("limit %d exceeded by length %d of file name component %s", nameMax, len(c), inv.QuoteAlways(c))
			return false
		}
	}
	return true
}

// nonPortable returns the first character of name that is not in the
// portable set of POSIX: letters, digits, ".", "_", "-" and "/". In a
// locale of UTF-8 a valid character of more than one byte is returned
// whole.
func nonPortable(name string, isUTF8 bool) (string, bool) {
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
			continue
		case c == '.', c == '_', c == '-', c == '/':
			continue
		}
		if isUTF8 && c >= 0x80 {
			if r, n := utf8.DecodeRuneInString(name[i:]); r != utf8.RuneError || n > 1 {
				return name[i : i+n], true
			}
		}
		return string([]byte{c}), true
	}
	return "", false
}
