package interp

import "golang.org/x/sys/unix"

// The resources of FreeBSD that golang.org/x/sys/unix does not name, with
// the values of sys/resource.h.
const (
	rlimitSbsize  = 9
	rlimitNpts    = 11
	rlimitSwap    = 12
	rlimitKqueues = 13
)

// resources returns the resources of ulimit on FreeBSD, in the order that
// ulimit -a of bash lists them there.
func resources() []resource {
	return []resource{
		{'P', "number of pseudoterminals", "", 1, rlimitNpts},
		{'b', "socket buffer size", "bytes", 1, rlimitSbsize},
		{'c', "core file size", "blocks", 512, unix.RLIMIT_CORE},
		{'d', "data seg size", "kbytes", 1024, unix.RLIMIT_DATA},
		{'f', "file size", "blocks", 512, unix.RLIMIT_FSIZE},
		{'k', "max kqueues", "", 1, rlimitKqueues},
		{'l', "max locked memory", "kbytes", 1024, unix.RLIMIT_MEMLOCK},
		{'m', "max memory size", "kbytes", 1024, unix.RLIMIT_RSS},
		{'n', "open files", "", 1, unix.RLIMIT_NOFILE},
		{'p', "pipe size", "512 bytes", 1, -1},
		{'s', "stack size", "kbytes", 1024, unix.RLIMIT_STACK},
		{'t', "cpu time", "seconds", 1, unix.RLIMIT_CPU},
		{'u', "max user processes", "", 1, unix.RLIMIT_NPROC},
		{'v', "virtual memory", "kbytes", 1024, unix.RLIMIT_AS},
		{'w', "swap size", "kbytes", 1024, rlimitSwap},
	}
}

// pipeBlocks is the size of a pipe that ulimit -p gives, in blocks of 512
// bytes: PIPE_BUF of FreeBSD is 512 bytes.
const pipeBlocks = 1
