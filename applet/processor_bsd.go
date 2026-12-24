//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package applet

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// processor returns the field Processor of [Uname]. uname -p of FreeBSD,
// NetBSD and DragonFly BSD prints hw.machine_arch. macOS and OpenBSD print a
// name that is built into uname.
func processor() string {
	if name := builtProcessor(runtime.GOOS, runtime.GOARCH); name != "" {
		return name
	}
	s, err := unix.Sysctl("hw.machine_arch")
	if err != nil {
		return ""
	}
	return s
}
