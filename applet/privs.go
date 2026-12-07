package applet

// Privileges reads the privileges of the process of hail, for setpriv -d.
// They are features of Linux. Elsewhere Privs fails with an error that
// wraps errors.ErrUnsupported.
type Privileges interface {
	// Privs returns the privileges of the process.
	Privs() (Privs, error)
}

// Privs holds the privileges of a process. A set of capabilities is a
// mask, where bit n is the capability n.
type Privs struct {
	// The real, effective and saved IDs.
	UID, EUID, SUID int
	GID, EGID, SGID int
	// Groups holds the supplementary groups.
	Groups []int
	// NoNewPrivs is the flag no_new_privs.
	NoNewPrivs bool
	// The capability sets.
	Effective, Permitted, Inheritable, Bounding uint64
	// Ambient is the ambient set. NoAmbient is true when the kernel has
	// no ambient set.
	Ambient   uint64
	NoAmbient bool
	// Securebits holds the secure bits, as PR_GET_SECUREBITS gives them.
	Securebits int
	// Pdeathsig is the signal for when the parent ends, or 0.
	Pdeathsig int
	// LastCap is the highest capability that the kernel knows.
	LastCap int
}

// systemPrivs is the part Privs of the system.
type systemPrivs struct{}
