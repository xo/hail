package interp

// This file follows caller.rs of brush-builtins: caller, which prints where
// the function that runs was called from.

import (
	"strconv"
	"strings"
)

// builtinCaller is caller. With no operand, it prints the line and the
// file of the call of the function that runs. With a frame number N, it
// prints the line, the function and the file of the call N frames up.
func builtinCaller(s *Shell, args []string) (int, error) {
	args = skipDashes(args[1:])
	n := len(s.frames)
	if s.funcDepth == 0 && s.sourceDepth == 0 {
		return 1, nil
	}
	// The arrays of the call stack, innermost first, as FUNCNAME,
	// BASH_SOURCE and BASH_LINENO hold them.
	frame := func(i int) (frame, bool) {
		if i < 0 || i >= n {
			return frame{}, false
		}
		return s.frames[n-1-i], true
	}
	if len(args) == 0 {
		f, ok := frame(0)
		if !ok {
			return 1, nil
		}
		source := "NULL"
		if up, ok := frame(1); ok {
			source = up.source
		}
		return s.writeOut("caller", strconv.Itoa(f.line)+" "+source+"\n")
	}
	i, err := strconv.ParseInt(strings.TrimSpace(args[0]), 10, 64)
	if err != nil {
		s.errorf("caller: %s: invalid number", args[0])
		_, _ = s.files.writer(2).Write([]byte("caller: usage: caller [expr]\n"))
		return 2, nil
	}
	if i < 0 || i >= int64(n) {
		return 1, nil
	}
	f, _ := frame(int(i))
	up, ok := frame(int(i) + 1)
	if !ok {
		return 1, nil
	}
	return s.writeOut("caller", strconv.Itoa(f.line)+" "+up.name+" "+up.source+"\n")
}
