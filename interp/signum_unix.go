//go:build unix && !wasip2

package interp

import "syscall"

// The numbers of the signals that the shell acts on itself.
const (
	sigHUP   = int(syscall.SIGHUP)
	sigINT   = int(syscall.SIGINT)
	sigQUIT  = int(syscall.SIGQUIT)
	sigKILL  = int(syscall.SIGKILL)
	sigPIPE  = int(syscall.SIGPIPE)
	sigTERM  = int(syscall.SIGTERM)
	sigCHLD  = int(syscall.SIGCHLD)
	sigCONT  = int(syscall.SIGCONT)
	sigSTOP  = int(syscall.SIGSTOP)
	sigTSTP  = int(syscall.SIGTSTP)
	sigTTIN  = int(syscall.SIGTTIN)
	sigTTOU  = int(syscall.SIGTTOU)
	sigALRM  = int(syscall.SIGALRM)
	sigWINCH = int(syscall.SIGWINCH)
)
