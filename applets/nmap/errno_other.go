//go:build (!unix && !windows) || wasip2

package nmap

import "syscall"

// systemRetry is false on a system whose sockets hail does not have.
const systemRetry = false

// outcomes is empty on a system whose sockets hail does not have.
var outcomes map[syscall.Errno]outcome

func noAddress(error) bool { return false }
