package applet

import (
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// TTYName returns the name of the terminal on the descriptor fd of inv, as
// ttyname of C gives it. It fails with ENOTTY when the descriptor is not a
// terminal. A part Terms of a test gives the name with its method Name. The
// part of the system reads the link in /proc/self/fd through the file
// system of inv on Linux. Elsewhere it fails with an error that wraps
// errors.ErrUnsupported.
func (inv *Invocation) TTYName(fd int) (string, error) {
	if !inv.IsTerminal(fd) {
		return "", syscall.ENOTTY
	}
	f, _ := inv.Descriptor(fd)
	if _, ok := inv.Host.Terms.(systemTerminals); !ok {
		return inv.Host.Terms.Name(f)
	}
	osf, ok := f.(*os.File)
	if !ok || runtime.GOOS != "linux" {
		return "", fmt.Errorf("ttyname: %w", unsupported)
	}
	p := fmt.Sprintf("/proc/self/fd/%d", osf.Fd())
	fsys, name, err := inv.FS.Resolve(p)
	if err != nil {
		return "", err
	}
	target, err := fs.ReadLink(fsys, name)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(target, "/") {
		return "", syscall.ENOTTY
	}
	return target, nil
}
