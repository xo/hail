//go:build !linux || wasip2

package proc

import "syscall"

// SettleSignals does nothing. Only Linux shows a signal that a thread did not
// handle yet in a way that costs little (W323).
func SettleSignals(...syscall.Signal) {}
