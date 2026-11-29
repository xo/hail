package interp

import "golang.org/x/sys/unix"

// resources returns the resources of ulimit on OpenBSD, in the order that
// ulimit -a of bash lists them there. OpenBSD has no limit of the address
// space, so ulimit has no -v.
func resources() []resource {
	return []resource{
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
	}
}

// pipeBlocks is the size of a pipe that ulimit -p gives, in blocks of 512
// bytes: PIPE_BUF of OpenBSD is 512 bytes.
const pipeBlocks = 1
