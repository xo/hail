package findmnt

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/smartcols"
)

// The marks of the checks of --verify.
const (
	markGood    = ' '
	markWarning = 'W'
	markError   = 'E'
)

// verifier checks the entries of a table.
type verifier struct {
	*finder
	// kernel holds the types that the kernel knows, or nil when no system
	// gives them.
	kernel   map[string]bool
	errors   int
	warnings int
	// target is the target of the entry, and shown is true when its line is
	// in the output.
	target string
	shown  bool
}

// verifyTable checks the entries that the flags choose, and writes what it
// finds.
func (f *finder) verifyTable(ctx context.Context) error {
	v := &verifier{finder: f}
	if data, err := f.readFile("/proc/filesystems"); err == nil {
		v.kernel = make(map[string]bool)
		for line := range strings.SplitSeq(data, "\n") {
			if s := strings.Fields(line); len(s) > 0 {
				v.kernel[s[len(s)-1]] = true
			}
		}
	}
	list := f.entries
	if len(list) > 0 && (f.named() || f.hasID || f.hasTypes || f.hasFSOptions) {
		rows, err := f.find(ctx)
		if err != nil && !errors.Is(err, errReported) {
			return err
		}
		list = nil
		for _, n := range flatten(rows) {
			list = append(list, n.e)
		}
	}
	for i, e := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		v.target, v.shown = e.Target, false
		if !f.named() {
			v.checkOrder(e, list[i+1:])
		}
		v.checkEntry(e)
	}
	if f.bad+v.errors+v.warnings == 0 {
		f.out.WriteString("Success, no errors or warnings detected\n")
		return nil
	}
	if err := f.out.Flush(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(f.inv.Stderr, "\n%s, %s, %s\n", count(f.bad, "parse error"), count(v.errors, "error"), count(v.warnings, "warning"))
	if f.bad+v.errors > 0 {
		return errReported
	}
	return nil
}

// count returns the number n with the word word.
func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

// say writes the result of a check, below the target of its entry. It writes
// a good result only with --verbose.
func (v *verifier) say(mark byte, format string, args ...any) {
	switch mark {
	case markWarning:
		v.warnings++
	case markError:
		v.errors++
	default:
		if !v.verbose {
			return
		}
	}
	show := func(s string) string {
		s, _ = smartcols.Encode(s, v.inv.LocaleUTF8(applet.LCCtype))
		return s
	}
	if !v.shown {
		v.shown = true
		fmt.Fprintf(v.out, "%s\n", show(v.target))
	}
	fmt.Fprintf(v.out, "   [%c] %s\n", mark, show(fmt.Sprintf(format, args...)))
}

// checkOrder compares the target of e with those of the entries after it.
func (v *verifier) checkOrder(e *entry, rest []*entry) {
	target := trimPath(e.Target)
	for _, k := range rest {
		switch other := trimPath(k.Target); {
		case other == target:
			v.say(markWarning, "target specified more than once")
		case other != "/" && other != "" && strings.HasPrefix(target, other+"/"):
			v.say(markError, "wrong order: %s specified before %s", e.Target, k.Target)
		}
	}
}

// checkEntry checks the target, the source, the type and the number for fsck
// of e.
func (v *verifier) checkEntry(e *entry) {
	opts, own, user := e.Attrs, e.Super, ""
	if e.fstab {
		opts, own, user = splitOptions(e.Attrs)
	}
	noauto := hasOption(user, "noauto")
	if e.Type != "swap" {
		v.checkTarget(e, noauto, hasOption(opts, "bind"))
	}
	for _, o := range [...]struct{ kind, list string }{{"VFS", opts}, {"FS", own}, {"userspace", user}} {
		if o.list != "" {
			v.say(markGood, "%s options: %s", o.kind, o.list)
		}
	}
	disk, ok := v.checkSource(e, noauto, hasOption(opts, "bind"))
	if !ok {
		return
	}
	if disk == "" {
		disk = e.Type
	}
	if e.fstab && trimPath(e.Target) == "/" && e.pass != 1 && disk != "btrfs" && disk != "xfs" {
		v.say(markWarning, "recommended root FS passno is 1 (current is %d)", e.pass)
	}
}

// checkTarget checks that the target of e is a folder, or a file for a mount
// of a file.
func (v *verifier) checkTarget(e *entry, noauto, bind bool) {
	target := trimPath(e.Target)
	if real := v.canonical(target); real != target && strings.HasPrefix(target, "/") {
		v.say(markWarning, "non-canonical target path (real: %s)", real)
	}
	info, err := v.inv.Stat(e.Target)
	switch {
	case err != nil && noauto:
		v.say(markWarning, "unreachable target: %s", applet.ErrorText(applet.Unwrap(err)))
	case err != nil:
		v.say(markError, "unreachable on boot required target: %s", applet.ErrorText(applet.Unwrap(err)))
	case !info.IsDir() && !bind:
		v.say(markError, "target is not a directory")
	default:
		v.say(markGood, "target exists")
	}
}

// errUnknownType is the error of a file whose content has no known type.
var errUnknownType = errors.New("reason unknown")

// checkSource checks the source and the type of e. It returns the type that
// the device has, or "", and false when the device does not exist.
func (v *verifier) checkSource(e *entry, noauto, bind bool) (string, bool) {
	if !hasDevice(e) {
		v.say(markGood, "do not check %s source (pseudo/net)", e.Source)
		v.say(markGood, "do not check %s FS type (pseudo/net)", e.Source)
		return "", true
	}
	dev, reason := e.Source, error(nil)
	name, value, isTag := strings.Cut(e.Source, "=")
	switch _, _, known := mounts.SplitTag(e.Source); {
	case known:
		d, ok := v.device(e.Source)
		if !ok && noauto {
			v.say(markWarning, "unreachable: %s", e.Source)
			return "", false
		}
		if !ok {
			v.say(markError, "unreachable on boot required source: %s", e.Source)
			return "", false
		}
		v.say(markGood, "%s translated to %s", e.Source, d)
		dev = d
	case isTag && value != "" && !strings.Contains(name, "/"):
		v.say(markError, "unsupported source tag: %s", e.Source)
		reason = syscall.ENOENT
	}
	if reason == nil {
		reason = v.checkDevice(dev, bind)
	}
	return v.checkType(e.Type, dev, reason), true
}

// checkDevice checks that dev is a block device. It returns the reason why
// the device has no type, or nil for a block device.
func (v *verifier) checkDevice(dev string, bind bool) error {
	info, err := v.inv.Stat(dev)
	switch {
	case err != nil:
		err = applet.Unwrap(err)
		v.say(markWarning, "unreachable source: %s: %s", dev, applet.ErrorText(err))
		return err
	case info.Mode().IsRegular(), info.IsDir():
		if bind {
			v.say(markGood, "source %s exists", dev)
		} else {
			v.say(markWarning, "non-bind mount source %s is a directory or regular file", dev)
		}
		if info.IsDir() {
			return syscall.EINVAL
		}
		return errUnknownType
	case info.Mode()&(fs.ModeDevice|fs.ModeCharDevice) != fs.ModeDevice:
		v.say(markWarning, "source %s is not a block device", dev)
		return syscall.EINVAL
	}
	v.say(markGood, "source %s exists", dev)
	return nil
}

// checkType compares the type typ of an entry with that of the device dev,
// which it returns. The device has none when reason is not nil.
func (v *verifier) checkType(typ, dev string, reason error) string {
	auto := typ == "auto" || typ == ""
	if v.kernel != nil && !auto && typ != "swap" && !strings.Contains(typ, ",") && !v.kernel[typ] {
		v.say(markWarning, "%s seems unsupported by the current kernel", typ)
	}
	disk := ""
	if reason == nil {
		reason = errUnknownType
		disk = mounts.DeviceProperties(v.inv, dev).Type
	}
	switch {
	case disk == "" && auto:
		v.say(markError, "cannot detect on-disk filesystem type (%s)", applet.ErrorText(reason))
	case disk == "":
		v.say(markWarning, "cannot detect on-disk filesystem type (%s)", applet.ErrorText(reason))
	case auto || disk == typ:
		v.say(markGood, "FS type is %s", disk)
	default:
		v.say(markWarning, "%s does not match with on-disk %s", typ, disk)
	}
	return disk
}
