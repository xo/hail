package applet

// Limits reads the limits of the process, for getconf.
type Limits interface {
	// Limit returns the soft limit of the resource r. It is NoLimit when
	// there is none. It fails with an error that wraps errors.ErrUnsupported
	// for a resource that the system does not limit in this way.
	Limit(r Resource) (uint64, error)
}

// Resource is a resource that the system limits for a process.
type Resource byte

// The resources, by the letter of their option of ulimit.
const (
	// OpenFiles is the number of open files. The runtime of Go raises this
	// limit when hail starts (D35).
	OpenFiles Resource = 'n'
	// Processes is the number of processes of the user.
	Processes Resource = 'u'
	// PendingSignals is the number of signals that wait. Only Linux has it.
	PendingSignals Resource = 'i'
	// StackSize is the size of the stack, in bytes.
	StackSize Resource = 's'
)

// NoLimit is a limit that is no limit.
const NoLimit = 1<<64 - 1

// systemLimits is the part Limits of the system.
type systemLimits struct{}
