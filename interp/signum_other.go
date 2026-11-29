//go:build !unix || wasip2

package interp

// The numbers of the signals that the shell acts on itself, as Linux gives
// them. This system sends none of them to hail.
const (
	sigHUP   = 1
	sigINT   = 2
	sigQUIT  = 3
	sigKILL  = 9
	sigPIPE  = 13
	sigTERM  = 15
	sigCHLD  = 17
	sigCONT  = 18
	sigSTOP  = 19
	sigTSTP  = 20
	sigTTIN  = 21
	sigTTOU  = 22
	sigALRM  = 14
	sigWINCH = 28
)
