//go:build linux && !wasip2

package interp

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/vfs"
)

// stNoexec is ST_NOEXEC of statfs(2): the file system runs no program.
const stNoexec = 0x8

// runsAsIs reports whether the kernel runs the file name of fsys, which is
// the binary of hail, with no change of rights or rules: its file system is
// not mounted noexec, and the binary has no file capabilities (D56). It
// reports false when it cannot tell.
func (b *hailBinary) runsAsIs(fsys fs.FS, name string) bool {
	st, err := vfs.StatFilesystem(fsys, name)
	if err != nil || st.Flags&stNoexec != 0 {
		return false
	}
	return !b.hasCapabilities()
}

// hasCapabilities reports whether the binary has file capabilities, as the
// extended attribute security.capability gives them. It reads the open
// binary, which is the file that the search found. It reports true when it
// cannot tell.
func (b *hailBinary) hasCapabilities() bool {
	f, ok := b.f.(*os.File)
	if !ok {
		return true
	}
	fd, ok := descriptorOf(f)
	if !ok {
		return true
	}
	_, err := unix.Fgetxattr(fd, "security.capability", nil)
	return !errors.Is(err, unix.ENODATA) && !errors.Is(err, unix.ENOTSUP)
}

// securityLabels are the files that give the label of hail under a
// security module. The first is the label of the first module that has
// one. The others are the labels of AppArmor and Smack when several
// modules stack.
var securityLabels = []string{
	"/proc/self/attr/current",
	"/proc/self/attr/apparmor/current",
	"/proc/self/attr/smack/current",
}

// confined reports whether a security module such as SELinux or AppArmor
// confines hail, from the files of securityLabels in the namespace ns. A
// file that fails with EINVAL or does not exist names no module. A label
// confines unless it is "unconfined" of AppArmor or has the type
// unconfined_t of SELinux. It reports true when it cannot tell, as when
// /proc is not mounted.
func confined(ns vfs.Namespace) bool {
	fsys, name, err := ns.Resolve("/proc/self/attr")
	if err != nil {
		return true
	}
	if info, err := fs.Stat(fsys, name); err != nil || !info.IsDir() {
		return true
	}
	for _, p := range securityLabels {
		fsys, name, err := ns.Resolve(p)
		if err != nil {
			return true
		}
		data, err := fs.ReadFile(fsys, name)
		switch {
		case errors.Is(err, unix.EINVAL) || errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return true
		}
		label := strings.TrimRight(string(data), "\x00\n")
		if label != "" && !unconfinedLabel(label) {
			return true
		}
	}
	return false
}

// unconfinedLabel reports whether the label of a security module confines
// nothing: "unconfined" of AppArmor, or a context of SELinux whose type is
// unconfined_t.
func unconfinedLabel(label string) bool {
	if label == "unconfined" {
		return true
	}
	parts := strings.Split(label, ":")
	return len(parts) >= 3 && parts[2] == "unconfined_t"
}
