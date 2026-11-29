package proc

// A program on Windows gets its arguments as one string, the command line,
// and splits it itself. Most programs split it with the rules of the C
// runtime of Microsoft, which CommandLineToArgvW also follows. cmd.exe reads
// the command line of a batch file by rules of its own. This file joins the
// arguments for each kind of program. It has no build constraint, so that
// its tests run on every system.

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
)

// errBatchArg is the error of an argument that cmd.exe cannot pass to a
// batch file whole.
var errBatchArg = errors.New("cmd.exe cannot pass a line break or a null byte to a batch file")

// commandLine joins argv into one command line that the C runtime of
// Microsoft and CommandLineToArgvW split back into argv. argv[0] follows
// the rule for the name of the program: it ends at the next quote, and a
// backslash means nothing there. So it cannot hold a quote.
func commandLine(argv []string) (string, error) {
	var b strings.Builder
	for i, a := range argv {
		if strings.IndexByte(a, 0) >= 0 {
			return "", fmt.Errorf("passing argument %d: a null byte ends it: %w", i, syscall.EINVAL)
		}
		if i == 0 {
			if strings.Contains(a, `"`) {
				return "", fmt.Errorf("passing the name %q: the name of a program cannot hold a quote: %w", a, syscall.EINVAL)
			}
			if a == "" || strings.ContainsAny(a, " \t") {
				b.WriteString(`"` + a + `"`)
			} else {
				b.WriteString(a)
			}
			continue
		}
		b.WriteByte(' ')
		appendArg(&b, a)
	}
	return b.String(), nil
}

// appendArg writes the argument a to b, quoted as the C runtime of
// Microsoft reads it. A quote gets a backslash. A run of backslashes
// doubles where a quote follows it, and the closing quote counts. An
// argument with a blank, a tab, a new line or a vertical tab, and an empty
// one, goes in quotes.
func appendArg(b *strings.Builder, a string) {
	quote := a == "" || strings.ContainsAny(a, " \t\n\v")
	if !quote && !strings.Contains(a, `"`) {
		b.WriteString(a)
		return
	}
	if quote {
		b.WriteByte('"')
	}
	slashes := 0
	for i := 0; i < len(a); i++ {
		switch c := a[i]; c {
		case '\\':
			slashes++
			b.WriteByte(c)
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			b.WriteByte(c)
			slashes = 0
		default:
			b.WriteByte(c)
			slashes = 0
		}
	}
	if quote {
		b.WriteString(strings.Repeat(`\`, slashes))
		b.WriteByte('"')
	}
}

// isBatch reports whether the file at path is a batch file, which only
// cmd.exe runs: its name ends with .bat or .cmd, in any case.
func isBatch(path string) bool {
	n := len(path)
	return n > 4 && (strings.EqualFold(path[n-4:], ".bat") || strings.EqualFold(path[n-4:], ".cmd"))
}

// batchSpecial holds the bytes that make cmd.exe read an argument of a
// batch file in another way, unless the argument is in quotes: the blanks
// that split arguments, the operators of cmd.exe, its escape "^", "%" and
// "!" of its variables, and the bytes that cmd.exe also takes as blanks.
const batchSpecial = " \t&|<>^()%!\"'+,;=[]{}`~"

// batchCommandLine returns the command line that runs the batch file
// script through cmd.exe at comspec, with the arguments args. It follows
// make_bat_command_line of the standard library of Rust, which fixed the
// fault known as BatBadBut in 2024:
//
//   - cmd.exe runs with /d, so that no AutoRun command of the registry
//     runs, with /e:ON for the "%" below, and with /v:OFF, so that "!" is a
//     plain byte.
//   - The command after /c goes in one more pair of quotes, which cmd.exe
//     takes off.
//   - An argument that holds a byte of batchSpecial, and an empty one, goes
//     in quotes, where the operators of cmd.exe are plain bytes. A quote
//     inside it is doubled, and the backslashes before a quote double, as
//     the C runtime of Microsoft reads them.
//   - "%" becomes "%%cd:~,%", so that %NAME% is not a variable. In quotes,
//     cmd.exe still reads a variable. %cd:~,% is an empty part of the
//     variable CD, which cmd.exe always has.
//
// cmd.exe cannot pass a line break or a null byte, so such an argument is
// an error. The name of the script cannot hold a quote or end with a
// backslash, as no name of a file on Windows does.
func batchCommandLine(comspec, script string, args []string) (string, error) {
	if strings.Contains(script, `"`) || strings.HasSuffix(script, `\`) || strings.IndexByte(script, 0) >= 0 {
		return "", fmt.Errorf("passing the name %q to cmd.exe: %w", script, syscall.EINVAL)
	}
	var b strings.Builder
	b.WriteString(`"` + comspec + `" /d /e:ON /v:OFF /c ""` + script + `"`)
	for i, a := range args {
		if strings.ContainsAny(a, "\r\n\x00") {
			return "", fmt.Errorf("passing argument %d: %w", i+1, errBatchArg)
		}
		b.WriteByte(' ')
		quote := a == "" || strings.ContainsAny(a, batchSpecial)
		if quote {
			b.WriteByte('"')
		}
		slashes := 0
		for j := 0; j < len(a); j++ {
			c := a[j]
			switch c {
			case '\\':
				slashes++
				b.WriteByte(c)
				continue
			case '"':
				b.WriteString(strings.Repeat(`\`, slashes))
				b.WriteByte('"')
			case '%':
				b.WriteString("%%cd:~,")
			}
			slashes = 0
			b.WriteByte(c)
		}
		if quote {
			b.WriteString(strings.Repeat(`\`, slashes))
			b.WriteByte('"')
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}
