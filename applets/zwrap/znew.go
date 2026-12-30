package zwrap

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// zforce gives each gzip file the suffix .gz.
func zforce(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 0 {
		return failf(inv, 1, "invalid number of operands; try `%s --help' for help", inv.Args[0])
	}
	status := 0
	for _, name := range args {
		switch {
		case ctx.Err() != nil:
			return applet.Canceled(ctx)
		case strings.HasPrefix(name, "--h"):
			return help(inv, "give each gzip file the suffix .gz, so that gzip does not compress it again", "[FILE]...", "")
		case strings.HasPrefix(name, "--v"):
			return version(inv)
		case hasAnySuffix(name, "-z", ".z", "-gz", ".gz", ".taz", ".tgz"):
			continue
		}
		text := ""
		switch {
		case !regular(inv, name):
			text, status = "zforce: operand is not a file\n", 1
		case !isGzip(ctx, inv, name):
			continue
		default:
			if err := rename(inv, name, name+".gz"); err != nil {
				complain(renamed(inv, "mv"), "cannot move %s to %s: %s", inv.QuoteAlways(name), inv.QuoteAlways(name+".gz"), applet.ErrorText(err))
				status = 1
				continue
			}
			text = "file replaced\n"
		}
		if res, ok := printf(inv, "%s", text); !ok {
			return res
		}
	}
	return applet.Exit(status)
}

// isGzip reports whether gzip can list the file name as deflated data.
func isGzip(ctx context.Context, inv *applet.Invocation, name string) bool {
	f, err := inv.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	var out bytes.Buffer
	child := *inv
	child.Stdin, child.Stdout, child.Stderr = f, &out, io.Discard
	gzipFiles.with("-lv").run(ctx, &child)
	return strings.Contains("\n"+out.String(), "\ndefl")
}

// rename moves the file from to the name to, and replaces a file there.
func rename(inv *applet.Invocation, from, to string) error {
	fsys, a, err := inv.Resolve(from)
	if err != nil {
		return err
	}
	_, b, err := inv.Resolve(to)
	if err != nil {
		return err
	}
	return vfs.Rename(fsys, a, b)
}

// znewOptions holds the flags of znew.
type znewOptions struct {
	// test is -t, which tests the new file before it removes the old one,
	// and keep is -K, which keeps the old file when it is smaller.
	test, keep bool
	// gzip holds the other flags in one word, for gzip.
	gzip []string
}

// znew compresses .Z files again in the format of gzip.
func znew(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	flags := ""
	for ; len(args) > 0 && strings.HasPrefix(args[0], "-"); args = args[1:] {
		switch args[0] {
		case "--help":
			return help(inv, "compress .Z files again as .gz files: -t tests each new file first, -K keeps a .Z file that is smaller, and the other options are those of gzip",
				"[FILE]...", "")
		case "--version":
			return version(inv)
		}
		flags += args[0]
	}
	if len(args) == 0 {
		return failf(inv, 1, "invalid number of operands; try `%s --help' for help", inv.Args[0])
	}
	o := znewOptions{keep: strings.Contains(flags, "K")}
	o.test = o.keep || strings.Contains(flags, "t")
	if strings.Contains(flags, "P") {
		complain(inv, "warning: obsolete option -P ignored")
	}
	if rest := strings.NewReplacer("-", "", " ", "", "t", "", "K", "", "P", "").Replace(flags); rest != "" {
		o.gzip = []string{"-" + rest}
	}
	// The variable GZIP must not change the suffix.
	child := *inv
	child.Env = nil
	for _, v := range inv.Env {
		if !strings.HasPrefix(v, "GZIP=") {
			child.Env = append(child.Env, v)
		}
	}
	status := 0
	for _, name := range args {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		// Any character before the Z is part of the suffix, as in the
		// script.
		if n := len(name); n >= 2 && name[n-1] == 'Z' {
			name = name[:n-2]
		}
		text, ok := recompress(ctx, &child, o, name)
		if !ok {
			status = 1
		}
		if text == "" {
			continue
		}
		if res, ok := printf(inv, "%s\n", text); !ok {
			return res
		}
	}
	return applet.Exit(status)
}

// recompress makes NAME.gz from NAME.Z. It returns a message, or "", and
// false after an error.
func recompress(ctx context.Context, inv *applet.Invocation, o znewOptions, name string) (string, bool) {
	old, packed := name+".Z", name+".gz"
	fi, err := inv.Stat(old)
	if err != nil || !fi.Mode().IsRegular() {
		return old + " not found", false
	}
	// backup is a copy of the old file, for -t and -K.
	backup := ""
	if o.test {
		if backup, err = copyOf(inv, old, name+".", fi); err != nil {
			return "cannot backup " + old, false
		}
	}
	restore := func() {
		if backup != "" {
			_ = rename(inv, backup, old)
		}
	}
	if gzipFiles.with("-d", old).run(ctx, inv) != 0 {
		restore()
		return "error while uncompressing " + old, false
	}
	if gzipFiles.with(append(o.gzip, name)...).run(ctx, inv) != 0 {
		text := "error while recompressing " + name
		if !o.test {
			return text + ", left uncompressed", false
		}
		restore()
		_ = remove(inv, name)
		return text, false
	}
	if !o.test {
		return "", true
	}
	// blocks returns the size n in blocks of 1024 bytes.
	blocks := func(n int64) int64 { return (n + 1023) / 1024 }
	if after, err := inv.Stat(packed); o.keep && err == nil && blocks(fi.Size()) < blocks(after.Size()) {
		restore()
		_ = remove(inv, packed)
		return fmt.Sprintf("%s smaller than %s -- unchanged", old, packed), true
	}
	if gzipFiles.with("-t", packed).run(ctx, inv) != 0 {
		restore()
		_ = remove(inv, packed)
		return fmt.Sprintf("error while testing %s, %s unchanged", packed, old), false
	}
	_ = remove(inv, backup)
	return "", true
}

// copyOf copies the file name to a new file, whose name starts with prefix,
// with the mode and the time of fi. It returns the name.
func copyOf(inv *applet.Invocation, name, prefix string, fi fs.FileInfo) (string, error) {
	f, err := inv.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	backup, done, err := copyAll(inv, prefix, f)
	if err != nil {
		return "", err
	}
	// The backup is soon the only copy of the data, so a signal must leave it.
	done()
	if fsys, rel, err := inv.Resolve(backup); err == nil {
		_ = vfs.Chmod(fsys, rel, fi.Mode().Perm())
		_ = vfs.Chtimes(fsys, rel, fi.ModTime(), fi.ModTime(), true)
	}
	return backup, nil
}
