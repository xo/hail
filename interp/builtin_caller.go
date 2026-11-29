package interp

// This file follows caller.rs of brush-builtins: caller, which prints where
// the function that runs was called from.

import "strconv"

// builtinCaller is caller. With no operand, it prints the line and the
// file of the call of the function that runs. With a frame number N, it
// prints the line, the function and the file of the call N frames up. As
// in bash, it reads the call stack before its options, and fails without
// a word when the stack is empty, as in the text of -c.
func builtinCaller(s *Shell, args []string) (int, error) {
	n := len(s.frames)
	if n == 0 {
		return 1, nil
	}
	_, args, oerr := parseOpts(args[1:], "")
	if oerr != nil {
		return s.optFailed("caller", oerr, callerUsage), nil
	}
	// The arrays of the call stack, innermost first, as FUNCNAME,
	// BASH_SOURCE and BASH_LINENO hold them.
	frame := func(i int64) (frame, bool) {
		if i < 0 || i >= int64(n) {
			return frame{}, false
		}
		return s.frames[n-1-int(i)], true
	}
	if len(args) == 0 {
		f, _ := frame(0)
		source := "NULL"
		if up, ok := frame(1); ok {
			source = up.source
		}
		return s.writeOut("caller", strconv.Itoa(f.line)+" "+source+"\n")
	}
	i, ok := parseNumber(args[0])
	if !ok {
		s.errorf("caller: %s: invalid number", args[0])
		_, _ = s.files.writer(2).Write([]byte("caller: usage: " + callerUsage + "\n"))
		return 2, nil
	}
	f, ok := frame(i)
	up, upOK := frame(i + 1)
	if !ok || !upOK {
		return 1, nil
	}
	return s.writeOut("caller", strconv.Itoa(f.line)+" "+up.name+" "+up.source+"\n")
}

// callerUsage is the usage of caller.
const callerUsage = "caller [expr]"
