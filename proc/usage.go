package proc

import "time"

// Usage holds the resources that a child used, as wait4(2) gives them in
// struct rusage, for the applet time. A field that the platform does not
// give is 0.
type Usage struct {
	// User and System are the time that the child ran in user mode and
	// in the kernel.
	User, System time.Duration
	// MaxRSS is the largest resident set of the child, in kilobytes.
	MaxRSS int64
	// IXRSS, IDRSS and ISRSS are the integrals of the shared text, the
	// unshared data and the unshared stack, in kilobytes times ticks.
	IXRSS, IDRSS, ISRSS int64
	// MinFlt and MajFlt count the page faults without and with I/O.
	MinFlt, MajFlt int64
	// NSwap counts the swaps.
	NSwap int64
	// InBlock and OutBlock count the reads and the writes of the file
	// system.
	InBlock, OutBlock int64
	// MsgSnd and MsgRcv count the messages of sockets.
	MsgSnd, MsgRcv int64
	// NSignals counts the signals.
	NSignals int64
	// NVCSw and NIVCSw count the voluntary and the involuntary switches
	// of context.
	NVCSw, NIVCSw int64
}
