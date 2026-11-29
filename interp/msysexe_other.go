//go:build !windows

package interp

// isMSYSProgram reports whether the program at path links the runtime of
// MSYS2 or of Cygwin. Only Windows has them (msysexe_windows.go).
func (s *Shell) isMSYSProgram(string) bool {
	return false
}
