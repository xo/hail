package interp

import "golang.org/x/sys/unix"

// The resources of NetBSD that golang.org/x/sys/unix does not name, with
// the values of sys/resource.h.
const (
	rlimitSbsize = 9
	rlimitNthr   = 11
)

// resources returns the resources of ulimit on NetBSD, in the order that
// ulimit -a of bash lists them there.
func resources() []resource {
	return []resource{
		{'T', "number of threads", "", 1, rlimitNthr},
		{'b', "socket buffer size", "bytes", 1, rlimitSbsize},
		{'c', "core file size", "blocks", 512, unix.RLIMIT_CORE},
		{'d', "data seg size", "kbytes", 1024, unix.RLIMIT_DATA},
		{'f', "file size", "blocks", 512, unix.RLIMIT_FSIZE},
		{'l', "max locked memory", "kbytes", 1024, unix.RLIMIT_MEMLOCK},
		{'m', "max memory size", "kbytes", 1024, unix.RLIMIT_RSS},
		{'n', "open files", "", 1, unix.RLIMIT_NOFILE},
		{'p', "pipe size", "512 bytes", 1, -1},
		{'s', "stack size", "kbytes", 1024, unix.RLIMIT_STACK},
		{'t', "cpu time", "seconds", 1, unix.RLIMIT_CPU},
		{'u', "max user processes", "", 1, unix.RLIMIT_NPROC},
		{'v', "virtual memory", "kbytes", 1024, unix.RLIMIT_AS},
	}
}

// pipeBlocks is the size of a pipe that ulimit -p gives, in blocks of 512
// bytes: PIPE_BUF of NetBSD is 512 bytes.
const pipeBlocks = 1
