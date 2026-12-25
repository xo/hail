// Package mknod holds the applets mknod and mkfifo, which follow mknod and
// mkfifo of GNU coreutils (D47, D51). hail has no SELinux, so -Z and
// --context are taken and do nothing.
package mknod

import (
	"context"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Mknod is the applet mknod.
var Mknod = &applet.Command{Name: "mknod", Run: runMknod}

// Mkfifo is the applet mkfifo.
var Mkfifo = &applet.Command{Name: "mkfifo", Run: runMkfifo}

// spec returns the command line of mknod and mkfifo.
func spec(usage, operands string, modeText *string, modeSet *bool) applet.Spec {
	return applet.Spec{
		Usage:    usage,
		Operands: operands,
		Flags: ox.Flags().
			String("mode", "set the permission bits to MODE, as chmod reads it", ox.Short("m"), ox.Spec("MODE"), ox.BindSet(modeText, modeSet)).
			Hook("Z", "set the SELinux context to the default, which does nothing in hail", func(*ox.Context) {}, ox.Short("Z"), ox.ShortOnly()).
			String("context", "set the SELinux context to CTX, which does nothing in hail", ox.Spec("CTX"), ox.OptionalValue("CTX")),
	}
}

// permOf returns the mode of a new file: rw for all less the umask, or
// the mode that -m gives. ok is false after a message for a bad mode.
func permOf(inv *applet.Invocation, modeText string, modeSet bool) (perm fs.FileMode, ok bool) {
	umask := uint32(inv.Umask.Perm())
	if !modeSet {
		return fs.FileMode(0o666 &^ umask), true
	}
	md, err := mode.Parse(modeText)
	if err != nil {
		inv.Errorf("invalid mode")
		return 0, false
	}
	bits := md.Apply(0o666, false, umask)
	if bits&^0o777 != 0 {
		inv.Errorf("mode must specify only file permission bits")
		return 0, false
	}
	return fs.FileMode(bits), true
}

// runMkfifo runs mkfifo.
func runMkfifo(ctx context.Context, inv *applet.Invocation) applet.Result {
	var modeText string
	var modeSet bool
	names, res, ok := inv.Parse(spec("make a named pipe for each NAME", "NAME...", &modeText, &modeSet))
	if !ok {
		return res
	}
	if len(names) == 0 {
		return inv.Usage(1, "missing operand")
	}
	perm, ok := permOf(inv, modeText, modeSet)
	if !ok {
		return applet.Exit(1)
	}
	status := 0
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		if err := create(inv, name, fs.ModeNamedPipe|perm, 0, modeSet); err != nil {
			inv.Errorf("cannot create fifo %s: %s", inv.QuoteAlways(name), applet.ErrorText(err))
			status = 1
		}
	}
	return applet.Exit(status)
}

// create makes the special file p of the mode m. With exact, it sets the
// permission bits again, so that the umask of the process does not change
// them.
func create(inv *applet.Invocation, p string, m fs.FileMode, dev uint64, exact bool) error {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return err
	}
	if strings.HasSuffix(p, "/") {
		// Linux makes no file with a name that ends in a slash.
		if _, err := fs.Lstat(fsys, name); err == nil {
			return syscall.EEXIST
		}
		return syscall.ENOENT
	}
	if m&fs.ModeNamedPipe != 0 {
		err = vfs.Mkfifo(fsys, name, m.Perm())
	} else {
		err = vfs.Mknod(fsys, name, m, dev)
	}
	if err != nil {
		return err
	}
	if exact {
		if err := vfs.Chmod(fsys, name, m.Perm()); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
	}
	return nil
}

// runMknod runs mknod.
func runMknod(_ context.Context, inv *applet.Invocation) applet.Result {
	var modeText string
	var modeSet bool
	ops, res, ok := inv.Parse(spec("make the special file NAME of the kind TYPE", "NAME TYPE [MAJOR MINOR]", &modeText, &modeSet))
	if !ok {
		return res
	}
	perm, ok := permOf(inv, modeText, modeSet)
	if !ok {
		return applet.Exit(1)
	}
	want := 4
	if len(ops) >= 2 && strings.HasPrefix(ops[1], "p") {
		want = 2
	}
	switch {
	case len(ops) == 0:
		return inv.Usage(1, "missing operand")
	case len(ops) < want:
		inv.Errorf("missing operand after %s", inv.Quote(ops[len(ops)-1]))
		if want == 4 && len(ops) == 2 {
			_, _ = inv.Stderr.Write([]byte("Special files require major and minor device numbers.\n"))
		}
		return inv.Usage(1, "")
	case len(ops) > want:
		inv.Errorf("extra operand %s", inv.Quote(ops[want]))
		if want == 2 {
			_, _ = inv.Stderr.Write([]byte("Fifos do not have major and minor device numbers.\n"))
		}
		return inv.Usage(1, "")
	}
	var typ fs.FileMode
	switch ops[1] {
	case "b":
		typ = fs.ModeDevice
	case "c", "u":
		typ = fs.ModeDevice | fs.ModeCharDevice
	case "p":
		typ = fs.ModeNamedPipe
	default:
		return inv.Usage(1, "invalid device type %s", inv.Quote(ops[1]))
	}
	var dev uint64
	if want == 4 {
		major, err := number(ops[2])
		if err != nil {
			inv.Errorf("invalid major device number %s", inv.Quote(ops[2]))
			return applet.Exit(1)
		}
		minor, err := number(ops[3])
		if err != nil {
			inv.Errorf("invalid minor device number %s", inv.Quote(ops[3]))
			return applet.Exit(1)
		}
		if major > 0xfff || minor > 0xfffff {
			// Linux refuses a number that its dev_t cannot hold.
			inv.Error(&fs.PathError{Op: "mknod", Path: ops[0], Err: syscall.EINVAL})
			return applet.Exit(1)
		}
		dev = Makedev(major, minor)
	}
	if err := create(inv, ops[0], typ|perm, dev, modeSet); err != nil {
		inv.Error(&fs.PathError{Op: "mknod", Path: ops[0], Err: unwrap(err)})
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// unwrap returns the error inside a *fs.PathError.
func unwrap(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// number reads a device number as strtoumax with base 0 does: in
// hexadecimal after 0x, in octal after 0, and in decimal otherwise. It must
// fit in 32 bits.
func number(s string) (uint64, error) {
	if s == "" || s[0] == '-' || s[0] == ' ' {
		return 0, strconv.ErrSyntax
	}
	n, err := strconv.ParseUint(s, 0, 64)
	if err != nil || strings.ContainsRune(s, '_') || strings.HasPrefix(strings.ToLower(s), "0b") || strings.HasPrefix(strings.ToLower(s), "0o") {
		return 0, strconv.ErrSyntax
	}
	if n > 0xffffffff {
		return 0, strconv.ErrRange
	}
	return n, nil
}

// Makedev returns the device number of major and minor, as makedev(3) of
// glibc makes it.
func Makedev(major, minor uint64) uint64 {
	return major&0xfffff000<<32 | major&0xfff<<8 | minor&0xffffff00<<12 | minor&0xff
}
