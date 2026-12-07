//go:build unix && !wasip2

package proc

import (
	"runtime"
	"syscall"
	"time"
)

// usageOf returns the Usage of the rusage ru.
func usageOf(ru *syscall.Rusage) Usage {
	maxRSS := int64(ru.Maxrss)
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		// macOS gives the resident set in bytes.
		maxRSS /= 1024
	}
	return Usage{
		User:     time.Duration(ru.Utime.Nano()),
		System:   time.Duration(ru.Stime.Nano()),
		MaxRSS:   maxRSS,
		IXRSS:    int64(ru.Ixrss),
		IDRSS:    int64(ru.Idrss),
		ISRSS:    int64(ru.Isrss),
		MinFlt:   int64(ru.Minflt),
		MajFlt:   int64(ru.Majflt),
		NSwap:    int64(ru.Nswap),
		InBlock:  int64(ru.Inblock),
		OutBlock: int64(ru.Oublock),
		MsgSnd:   int64(ru.Msgsnd),
		MsgRcv:   int64(ru.Msgrcv),
		NSignals: int64(ru.Nsignals),
		NVCSw:    int64(ru.Nvcsw),
		NIVCSw:   int64(ru.Nivcsw),
	}
}
