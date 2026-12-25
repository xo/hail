// Package mkdir is the applet mkdir, which follows mkdir of GNU coreutils
// (D47, D51). hail has no SELinux, so -Z and --context are taken and do
// nothing, as GNU mkdir does on a system without SELinux.
package mkdir

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Mkdir is the applet mkdir.
var Mkdir = &applet.Command{Name: "mkdir", Run: run}

// maker makes directories for one run of mkdir.
type maker struct {
	inv     *applet.Invocation
	out     *bufio.Writer
	parents bool
	verbose bool
	// perm is the mode of each directory that an operand names, and
	// parentPerm the mode of each parent that -p makes.
	perm, parentPerm fs.FileMode
	// chmod is true when -m gave the mode, which the umask of the process
	// must not change.
	chmod bool
}

// run runs mkdir.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var modeText string
	var modeSet bool
	m := &maker{inv: inv}
	dirs, res, ok := inv.Parse(applet.Spec{
		Usage:    "make each DIRECTORY",
		Operands: "DIRECTORY...",
		Flags: ox.Flags().
			String("mode", "set the mode of each new directory to MODE, as chmod reads it", ox.Short("m"), ox.Spec("MODE"), ox.BindSet(&modeText, &modeSet)).
			Bool("parents", "make each missing parent, and take a directory that exists", ox.Short("p"), ox.Bind(&m.parents)).
			Bool("verbose", "print a line for each directory that is made", ox.Short("v"), ox.Bind(&m.verbose)).
			Hook("Z", "set the SELinux context of each new directory to the default, which does nothing in hail", func(*ox.Context) {}, ox.Short("Z"), ox.ShortOnly()).
			String("context", "set the SELinux context of each new directory to CTX, which does nothing in hail", ox.Spec("CTX"), ox.OptionalValue("CTX")),
	})
	if !ok {
		return res
	}
	if len(dirs) == 0 {
		return inv.Usage(1, "missing operand")
	}
	umask := uint32(inv.Umask.Perm())
	m.perm = fs.FileMode(0o777 &^ umask)
	m.parentPerm = m.perm | 0o300
	if modeSet {
		md, err := mode.Parse(modeText)
		if err != nil {
			inv.Errorf("invalid mode %s", inv.Quote(modeText))
			return applet.Exit(1)
		}
		m.perm = mode.ToFileMode(md.Apply(0o777, true, umask))
		m.chmod = true
	}
	m.out = bufio.NewWriter(inv.Stdout)
	status := 0
	for _, d := range dirs {
		if ctx.Err() != nil {
			break
		}
		if !m.make(d) {
			status = 1
		}
	}
	if err := m.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// make makes the directory d, and its parents with -p. It reports whether
// it passed.
func (m *maker) make(d string) bool {
	if m.parents {
		for i := range len(strings.TrimRight(d, "/")) {
			if d[i] != '/' || i == 0 || d[i-1] == '/' {
				continue
			}
			if err := m.mkdir(d[:i], m.parentPerm, false); err != nil {
				m.fail(d[:i], err)
				return false
			}
		}
	}
	if err := m.mkdir(d, m.perm, true); err != nil {
		m.fail(d, err)
		return false
	}
	return true
}

// fail reports that the directory d could not be made.
func (m *maker) fail(d string, err error) {
	m.inv.Errorf("cannot create directory %s: %s", m.inv.Quote(d), applet.ErrorText(err))
}

// mkdir makes the directory d with the mode perm. The directory that an
// operand names is last. With -p, a directory that exists passes, and a
// parent that is not a directory fails with ENOTDIR.
func (m *maker) mkdir(d string, perm fs.FileMode, last bool) error {
	fsys, name, err := m.inv.Resolve(d)
	if err != nil {
		return err
	}
	err = vfs.Mkdir(fsys, name, perm)
	if err != nil {
		if !m.parents || !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, serr := fs.Stat(fsys, name)
		switch {
		case serr != nil:
			return err
		case !info.IsDir() && last:
			return err
		case !info.IsDir():
			return syscall.ENOTDIR
		}
		return nil
	}
	if last && m.chmod {
		// The umask of the process can take bits from the mode, and
		// mkdir(2) can drop the special bits.
		if err := vfs.Chmod(fsys, name, perm); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
	}
	if m.verbose {
		_, _ = m.out.WriteString(m.inv.ShortName() + ": created directory " + m.inv.QuoteAlways(d) + "\n")
	}
	return nil
}
