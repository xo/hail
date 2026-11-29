//go:build !unix || wasip2

package interp

import "github.com/xo/hail/syntax"

// procSubstFifo is not used here, as /dev/fd names each descriptor of a
// process where it exists (devFdNamesAll). It fails as procSubstWord fails
// for a descriptor that it cannot pick.
func (s *Shell) procSubstFifo(*syntax.CommandPrefixOrSuffixItemProcessSubstitution, *[]procFd) (string, error) {
	s.errorf("process substitution: %s", errText(errBadFd))
	s.status = 1
	return "", &discardError{status: 1}
}
