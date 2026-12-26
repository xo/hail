// Package flags holds the flags of a client that the client and the server
// exchange (D103).
package flags

// The flags that a client sends, or that the server sends back to it. The
// numbers are those of tmux.h. Any other flag of tmux.h stays in the server.
const (
	Terminal         uint64 = 0x1
	Login            uint64 = 0x2
	NoStartServer    uint64 = 0x1000
	Control          uint64 = 0x2000
	ControlControl   uint64 = 0x4000
	UTF8             uint64 = 0x10000
	DefaultSocket    uint64 = 0x8000000
	StartServer      uint64 = 0x10000000
	NoFork           uint64 = 0x40000000
	ControlWaitExit  uint64 = 0x200000000
	WriteAcknowledge uint64 = 0x4000000000
)
