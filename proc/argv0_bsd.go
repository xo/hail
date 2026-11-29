//go:build !tinygo && (freebsd || dragonfly)

package proc

// argv0Lost reports whether os/exec would give the child its path as
// argv[0], in place of argv[0]. On FreeBSD and DragonFly, the package
// syscall does this when argv[0] is longer than the path, so that
// exec -a custom-name /bin/sh would give sh the name /bin/sh. The starter
// calls execve itself, and keeps argv[0].
func argv0Lost(path string, argv []string) bool {
	return len(argv) > 0 && len(argv[0]) > len(path)
}
