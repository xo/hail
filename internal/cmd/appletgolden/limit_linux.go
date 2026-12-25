package main

import "golang.org/x/sys/unix"

// limitMemory bounds the address space of the process pid to n bytes, so
// that one run cannot take the memory of its container.
func limitMemory(pid int, n uint64) error {
	return unix.Prlimit(pid, unix.RLIMIT_AS, &unix.Rlimit{Cur: n, Max: n}, nil)
}
