// Package echo is the applet echo, which follows echo of GNU coreutils
// (D47, D51). The shell keeps its builtin echo, which follows bash. This
// applet runs for a link to hail or as a standalone binary.
//
// GNU echo reads its flags by hand. A word is a flag when it starts with
// "-" and holds only the letters n, e and E. --help and --version count
// only as the sole argument. With POSIXLY_CORRECT in the environment, echo
// takes flags only when the first argument is -n, and always reads escapes.
package echo

import (
	"bufio"
	"context"
	"strings"

	"github.com/xo/hail/applet"
)

// Echo is the applet echo.
var Echo = &applet.Command{Name: "echo", Run: run}

// run runs echo.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	if !posix && len(args) == 1 && (args[0] == "--help" || args[0] == "--version") {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "write the arguments to the standard output, with a newline",
			Operands: "[STRING]...",
		})
		return res
	}
	newline, escapes := true, posix
	if !posix || len(args) > 0 && args[0] == "-n" {
		for len(args) > 0 && isFlag(args[0]) {
			for _, c := range args[0][1:] {
				switch c {
				case 'n':
					newline = false
				case 'e':
					escapes = true
				case 'E':
					escapes = posix
				}
			}
			args = args[1:]
		}
	}
	out := bufio.NewWriter(inv.Stdout)
	for i, a := range args {
		if err := ctx.Err(); err != nil {
			break
		}
		if i > 0 {
			out.WriteByte(' ')
		}
		if !escapes {
			out.WriteString(a)
			continue
		}
		if stop := writeEscaped(out, a); stop {
			newline = false
			break
		}
	}
	if newline {
		out.WriteByte('\n')
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// isFlag reports whether the word a is a flag of echo: "-" and one or more
// of the letters n, e and E.
func isFlag(a string) bool {
	return len(a) > 1 && a[0] == '-' && strings.Trim(a[1:], "neE") == ""
}

// writeEscaped writes the word a with its escapes read. It returns true
// after \c, which ends the output.
func writeEscaped(out *bufio.Writer, a string) bool {
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c != '\\' || i+1 == len(a) {
			out.WriteByte(c)
			continue
		}
		i++
		switch c = a[i]; c {
		case 'a':
			out.WriteByte('\a')
		case 'b':
			out.WriteByte('\b')
		case 'c':
			return true
		case 'e':
			out.WriteByte(0x1b)
		case 'f':
			out.WriteByte('\f')
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case 'v':
			out.WriteByte('\v')
		case '\\':
			out.WriteByte('\\')
		case 'x':
			v, n := 0, 0
			for n < 2 && i+1 < len(a) && hex(a[i+1]) >= 0 {
				v = v*16 + hex(a[i+1])
				i++
				n++
			}
			if n == 0 {
				out.WriteString(`\x`)
				continue
			}
			out.WriteByte(byte(v))
		case '0', '1', '2', '3', '4', '5', '6', '7':
			// \0 takes up to three more digits, and \1 to \7 up to
			// two more.
			v, n := int(c-'0'), 1
			if c == '0' {
				n = 0
			}
			for n < 3 && i+1 < len(a) && a[i+1] >= '0' && a[i+1] <= '7' {
				v = v*8 + int(a[i+1]-'0')
				i++
				n++
			}
			out.WriteByte(byte(v))
		default:
			out.WriteByte('\\')
			out.WriteByte(c)
		}
	}
	return false
}

// hex returns the value of the hex digit c, or -1.
func hex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
