package applet

// SocketLimiter is an optional part of [Sockets]. It says how many files the
// process can hold open, for an applet that opens many sockets at once, such
// as nmap.
type SocketLimiter interface {
	// OpenFiles returns the most files and sockets that the process can
	// hold open. ok is false when the system has no such limit, or does not
	// say.
	OpenFiles() (limit int, ok bool)
}

// The most sockets that [Invocation.MaxSockets] allows, and the number
// that it gives when the host does not say its limit.
const (
	mostSockets    = 4096
	defaultSockets = 64
)

// MaxSockets returns how many sockets the applet can hold open at once: a
// quarter of the limit of the process, and at least one. The shell and its
// other jobs can run in the same process, and need the rest.
func (inv *Invocation) MaxSockets() int {
	l, ok := inv.SocketsOf().(SocketLimiter)
	if !ok {
		return defaultSockets
	}
	n, ok := l.OpenFiles()
	if !ok {
		n = 4 * socketsWithoutLimit
	}
	return min(max(n/4, 1), socketsAtOnce, mostSockets)
}
