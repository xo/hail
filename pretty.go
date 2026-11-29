package main

// This file follows pretty_print_loop of eval.c of bash 5.3: --pretty-print
// prints the commands of the program, and runs none of them.

import (
	"errors"
	"fmt"
	"io"

	"github.com/xo/hail/syntax"
)

// prettyPrint prints each command of program as bash prints it with
// --pretty-print, and returns the exit status. A line with no command
// prints an empty line, but never two in a row, and so does the end of the
// input. name is the name of the shell, for an error.
func prettyPrint(h *host, name string, program io.Reader) int {
	rd := syntax.NewReader(program)
	opts := syntax.DefaultParserOptions()
	lastWasNewline := false
	for {
		unit, err := rd.ReadCommand(opts)
		if err != nil && !errors.Is(err, io.EOF) {
			fmt.Fprintf(h.stderr, "%s: %v\n", name, err)
			return 1
		}
		printed := false
		if unit != nil && unit.Program != nil {
			for i := range unit.Program.CompleteCommands {
				fmt.Fprintln(h.stdout, syntax.ListText(&unit.Program.CompleteCommands[i], opts))
				printed = true
			}
		}
		switch {
		case printed:
			lastWasNewline = false
		case !lastWasNewline:
			fmt.Fprintln(h.stdout)
			lastWasNewline = true
		}
		if err != nil {
			return 0
		}
	}
}
