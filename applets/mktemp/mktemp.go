// Package mktemp is the applet mktemp, which follows mktemp of GNU coreutils
// (D47, D51).
package mktemp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Mktemp is the applet mktemp.
var Mktemp = &applet.Command{Name: "mktemp", Run: run}

// defaultTemplate is the template without an operand.
const defaultTemplate = "tmp.XXXXXXXXXX"

// letters are the letters that replace each X.
const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// attempts is the number of names that mktemp tries before it fails.
const attempts = 62 * 62 * 62

// run runs mktemp.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var dir, dryRun, quiet, tFlag, tmpdirSet, suffixSet bool
	var tmpdir, suffix string
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "make a file or a directory with a name made from TEMPLATE, and show its name",
		Operands: "[TEMPLATE]",
		Flags: ox.Flags().
			Bool("directory", "make a directory, not a file", ox.Short("d"), ox.Bind(&dir)).
			Bool("dry-run", "make nothing, and show a name that is free now", ox.Short("u"), ox.Bind(&dryRun)).
			Bool("quiet", "write no message about a file that mktemp cannot make", ox.Short("q"), ox.Bind(&quiet)).
			String("suffix", "end the name with SUFF, after the X's", ox.Spec("SUFF"), ox.BindSet(&suffix, &suffixSet)).
			Var("tmpdir", "make the name in DIR, or in $TMPDIR or /tmp without DIR", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) { tmpdir, tmpdirSet = s, true }), ox.OptionalValue("DIR")).
			Var("p", "same as --tmpdir=DIR", ox.HookT, ox.Short("p"), ox.ShortOnly(), ox.Spec("DIR"),
				ox.Default(func(_ *ox.Context, s string) { tmpdir, tmpdirSet = s, true })).
			Bool("t", "make the name in $TMPDIR, in DIR or in /tmp; TEMPLATE has no slash", ox.Short("t"), ox.ShortOnly(), ox.Bind(&tFlag)),
	})
	if !ok {
		return res
	}
	if len(ops) > 1 {
		return inv.Usage(1, "too many templates")
	}
	template := defaultTemplate
	if len(ops) == 1 {
		template = ops[0]
	} else {
		tmpdirSet = true
	}
	original := template
	// fail writes the error of a template. -q does not hide it.
	fail := func(format string, args ...any) applet.Result {
		inv.Errorf(format, args...)
		return applet.Exit(1)
	}
	if suffixSet {
		if !strings.HasSuffix(template, "X") {
			return fail("with --suffix, template %s must end in X", inv.Quote(template))
		}
	} else if i := strings.LastIndexByte(template, 'X'); i >= 0 {
		template, suffix = template[:i+1], template[i+1:]
	} else {
		template, suffix = template+suffix, ""
	}
	if strings.Contains(suffix, "/") {
		return fail("invalid suffix %s, contains directory separator", inv.Quote(suffix))
	}
	xs := len(template) - len(strings.TrimRight(template, "X"))
	if xs < 3 {
		return fail("too few X's in template %s", inv.Quote(original))
	}
	if tFlag && strings.Contains(template, "/") {
		return fail("invalid template, %s, contains directory separator", inv.Quote(template+suffix))
	}
	if tFlag || tmpdirSet {
		base := tmpdir
		if tFlag || base == "" {
			if env := inv.Env.Get("TMPDIR"); env != "" {
				base = env
			} else if base == "" {
				base = "/tmp"
			}
		}
		if tmpdirSet && !tFlag && strings.HasPrefix(template, "/") {
			return fail("invalid template, %s; with --tmpdir, it may not be absolute", inv.Quote(template+suffix))
		}
		template = strings.TrimRight(base, "/") + "/" + template
	}
	prefix := template[:len(template)-xs]
	what := "file"
	if dir {
		what = "directory"
	}
	var err error
	for range attempts {
		if ctx.Err() != nil {
			return applet.Exit(1)
		}
		name := prefix + random(xs) + suffix
		switch {
		case dryRun:
			_, err = inv.Lstat(name)
			if err == nil {
				err = fs.ErrExist
			} else if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		case dir:
			var fsys fs.FS
			var fname string
			if fsys, fname, err = inv.Resolve(name); err == nil {
				err = vfs.Mkdir(fsys, fname, 0o700&^inv.Umask)
			}
		default:
			var f vfs.File
			f, err = inv.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
			if err == nil {
				err = f.Close()
			}
		}
		if err == nil {
			if _, werr := fmt.Fprintln(inv.Stdout, name); werr != nil {
				return inv.WriteError(werr)
			}
			return applet.Exit(0)
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if !quiet {
		inv.Errorf("failed to create %s via template %s: %s", what, inv.Quote(template+suffix), applet.ErrorText(err))
	}
	return applet.Exit(1)
}

// random returns n random letters.
func random(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}
