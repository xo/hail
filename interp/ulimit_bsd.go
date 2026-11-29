//go:build unix && !linux

package interp

import "golang.org/x/sys/unix"

// resources returns the resources of ulimit that every Unix system has, in
// the order that ulimit -a lists them.
func resources() []resource {
	return []resource{
		{'c', "core file size", "blocks", 512, unix.RLIMIT_CORE},
		{'d', "data seg size", "kbytes", 1024, unix.RLIMIT_DATA},
		{'f', "file size", "blocks", 512, unix.RLIMIT_FSIZE},
		{'n', "open files", "", 1, unix.RLIMIT_NOFILE},
		{'p', "pipe size", "512 bytes", 1, -1},
		{'s', "stack size", "kbytes", 1024, unix.RLIMIT_STACK},
		{'t', "cpu time", "seconds", 1, unix.RLIMIT_CPU},
		{'v', "virtual memory", "kbytes", 1024, unix.RLIMIT_AS},
	}
}
