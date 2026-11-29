//go:build linux && !wasip2

package interp

import "golang.org/x/sys/unix"

// resources returns the resources of ulimit on Linux, in the order that
// ulimit -a lists them.
func resources() []resource {
	return []resource{
		{'R', "real-time non-blocking time", "microseconds", 1, unix.RLIMIT_RTTIME},
		{'c', "core file size", "blocks", 512, unix.RLIMIT_CORE},
		{'d', "data seg size", "kbytes", 1024, unix.RLIMIT_DATA},
		{'e', "scheduling priority", "", 1, unix.RLIMIT_NICE},
		{'f', "file size", "blocks", 512, unix.RLIMIT_FSIZE},
		{'i', "pending signals", "", 1, unix.RLIMIT_SIGPENDING},
		{'l', "max locked memory", "kbytes", 1024, unix.RLIMIT_MEMLOCK},
		{'m', "max memory size", "kbytes", 1024, unix.RLIMIT_RSS},
		{'n', "open files", "", 1, unix.RLIMIT_NOFILE},
		{'p', "pipe size", "512 bytes", 1, -1},
		{'q', "POSIX message queues", "bytes", 1, unix.RLIMIT_MSGQUEUE},
		{'r', "real-time priority", "", 1, unix.RLIMIT_RTPRIO},
		{'s', "stack size", "kbytes", 1024, unix.RLIMIT_STACK},
		{'t', "cpu time", "seconds", 1, unix.RLIMIT_CPU},
		{'u', "max user processes", "", 1, unix.RLIMIT_NPROC},
		{'v', "virtual memory", "kbytes", 1024, unix.RLIMIT_AS},
		{'x', "file locks", "", 1, unix.RLIMIT_LOCKS},
	}
}

// pipeBlocks is the size of a pipe that ulimit -p gives, in blocks of 512
// bytes: PIPE_BUF of Linux is 4,096 bytes.
const pipeBlocks = 8
