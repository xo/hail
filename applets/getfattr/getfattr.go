// Package getfattr holds the applets getfattr and setfattr, which follow
// getfattr and setfattr of attr 2.6.0 (D47, D51). They read and set the
// extended attributes of files, through [vfs.Xattrs].
package getfattr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// Getfattr is the applet getfattr.
var Getfattr = &applet.Command{Name: "getfattr", Run: runGet}

// The lines of a usage error, as the reference writes them.
const (
	getSynopsis = "Usage: getfattr [-hRLP] [-n name|-d] [-e en] [-m pattern] path..."
	getHint     = "Try `getfattr --help' for more information."
)

// maxDepth is the number of directories that a walk of -R goes down. Each
// one stays open, so the system stops most walks before.
const maxDepth = 4096

// errNoXattrs is the error of a file system without extended attributes, as
// those of OpenBSD and Windows are for hail.
var errNoXattrs = errors.New("extended attributes are not supported on this system")

// getter holds the options and the state of one run of getfattr.
type getter struct {
	inv *applet.Invocation
	out *bufio.Writer
	// ttyOut and ttyErr are true when the output and the messages go to a
	// terminal, which gets no control character of a name or a value (D82).
	ttyOut, ttyErr bool

	name     string
	hasName  bool
	dump     bool
	encoding string
	match    *regex.Regexp
	raw      bool
	nofollow bool
	oneFS    bool
	absolute bool
	recurse  bool
	follow   walk.Follow

	// stripped is true after the message about the slash of a name.
	stripped bool
	failed   bool
}

// runGet runs getfattr.
func runGet(ctx context.Context, inv *applet.Invocation) applet.Result {
	g := &getter{
		inv: inv, out: bufio.NewWriter(inv.Stdout), follow: walk.CommandLine,
		ttyOut: inv.IsTerminal(1), ttyErr: inv.IsTerminal(2),
	}
	// The attributes of a user are in the namespace user, except on macOS,
	// which has no namespaces. There a run without -m shows every one, so
	// that it does not hide what the file has.
	pattern := `^user\.`
	if runtime.GOOS == "darwin" {
		pattern = "-"
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "show the extended attributes of files",
		Operands: "FILE...",
		Status:   2,
		Synopsis: getSynopsis,
		Hint:     getHint,
		Flags: ox.Flags().
			Var("name", "show the attribute NAME and its value", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				g.name, g.hasName = s, true
				return nil
			}), ox.Short("n"), ox.Spec("NAME")).
			Bool("dump", "show the values too", ox.Bind(&g.dump), ox.Short("d")).
			Var("encoding", "show the values as text, hex or base64", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				if s != "text" && s != "hex" && s != "base64" {
					return &applet.Stop{Status: 2, Usage: true}
				}
				g.encoding = s
				return nil
			}), ox.Short("e"), ox.Spec("EN")).
			String("match", "show the attributes whose name matches the regular expression PATTERN, or every one for -", ox.Bind(&pattern), ox.Short("m"), ox.Spec("PATTERN")).
			Bool("only-values", "write the values alone, as they are", ox.Bind(&g.raw)).
			Bool("no-dereference", "read a symbolic link itself, and not the file that it names", ox.Bind(&g.nofollow), ox.Short("h")).
			Bool("one-file-system", "stay on the file system of each FILE", ox.Bind(&g.oneFS)).
			Bool("absolute-names", "keep the slash at the start of a name", ox.Bind(&g.absolute)).
			Bool("recursive", "show the files in each directory too", ox.Bind(&g.recurse), ox.Short("R")).
			Hook("logical", "with -R, follow each symbolic link to a directory", func(*ox.Context) { g.follow = walk.Logical }, ox.Short("L")).
			Hook("physical", "with -R, follow no symbolic link to a directory", func(*ox.Context) { g.follow = walk.Physical }, ox.Short("P")),
	})
	if !ok {
		return res
	}
	if len(ops) == 0 {
		return inv.Usage(2, "")
	}
	if !g.hasName && pattern != "-" {
		re, err := regex.Compile(pattern, regex.Extended)
		if err != nil {
			inv.Errorf(`invalid regular expression "%s"`, printable(pattern, "\n\r", g.ttyErr))
			return applet.Exit(1)
		}
		g.match = re
	}
	for _, p := range ops {
		if err := g.operand(ctx, p); err != nil {
			if ctx.Err() != nil {
				break
			}
			return inv.WriteError(err)
		}
	}
	if err := g.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if g.failed || ctx.Err() != nil {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// fail writes the error err of the file p, and sets the status to 1.
func (g *getter) fail(p string, err error) {
	g.failed = true
	_ = g.out.Flush()
	g.inv.Errorf("%s: %s", printable(p, "\n\r\\", g.ttyErr), errText(err))
}

// failName writes the error err of the attribute a of the file p. As in the
// reference, it sets the status to 1 with -n only.
func (g *getter) failName(p, a string, err error) {
	g.failed = g.failed || g.hasName
	_ = g.out.Flush()
	fmt.Fprintf(g.inv.Stderr, "%s: %s: %s\n", printable(p, "\n\r\\", g.ttyErr), printable(a, "\n\r\\", g.ttyErr), errText(err))
}

// attrsOf returns the part that reads and changes the extended attributes
// of the file p, and its name there. follow says whether the last element
// of p is followed when it is a link. A slash at the end of p always
// follows it, as the system does.
func attrsOf(inv *applet.Invocation, p string, nofollow bool) (x vfs.Xattrs, name string, follow bool, err error) {
	if applet.NamesDir(p) {
		if _, err := inv.Stat(p); err != nil {
			return nil, "", false, err
		}
		nofollow = false
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, "", false, err
	}
	x, ok := vfs.XattrsOf(fsys)
	if !ok {
		if _, err := inv.Lstat(p); err != nil {
			return nil, "", false, err
		}
		return nil, "", false, errNoXattrs
	}
	return x, name, !nofollow, nil
}

// operand shows the file p, and with -R the files under it. The error is
// that of a write or of the context.
func (g *getter) operand(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	x, name, follow, err := attrsOf(g.inv, p, g.nofollow)
	switch {
	case err != nil && g.hasName && err != errNoXattrs:
		g.failName(p, g.name, err)
		return nil
	case err != nil:
		g.fail(p, err)
		return nil
	}
	if !g.recurse {
		return g.show(p, x, name, follow)
	}
	d, info, err := g.openRoot(p)
	if err != nil {
		g.fail(p, err)
		return nil
	}
	if d == nil {
		return g.show(p, x, name, follow)
	}
	defer d.Close()
	if err := g.show(p, x, name, follow); err != nil {
		return err
	}
	w := &walker{getter: g}
	if st, ok := vfs.StatOf(info); ok {
		w.dev = st.Dev
	}
	w.path = append(w.path, p...)
	if !strings.HasSuffix(p, "/") {
		w.path = append(w.path, '/')
	}
	w.path = bytes.TrimPrefix(w.path, []byte("./"))
	return w.dir(ctx, d, info)
}

// openRoot opens the directory p of the command line for a walk. It returns
// no directory for another file, and for a link that -P does not follow.
func (g *getter) openRoot(p string) (vfs.Dir, fs.FileInfo, error) {
	info, err := g.inv.Lstat(p)
	if err != nil {
		// The read of the attributes gives the error.
		return nil, nil, nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		if g.follow == walk.Physical {
			return nil, nil, nil
		}
		if info, err = g.inv.Stat(p); err != nil {
			// The attributes of a link that names nothing can still show.
			return nil, nil, nil
		}
	}
	if !info.IsDir() {
		return nil, nil, nil
	}
	fsys, name, err := walk.Target(g.inv, p)
	if err != nil {
		return nil, nil, err
	}
	d, err := vfs.OpenDir(fsys, name)
	return d, info, err
}

// walker holds the state of one walk of -R. It walks with directories that
// are open, so that a link that replaces a directory during the walk does
// not take the walk out of the tree. Only -L follows a link.
type walker struct {
	*getter
	// path is the path of the directory that the walk is in, with a slash
	// at its end, or empty for the working directory.
	path []byte
	// dev is the device of the root, for --one-file-system.
	dev uint64
	// stack holds the directories that the walk is in, to find a loop of
	// links with -L.
	stack []fs.FileInfo
}

// dir shows the entries of the open directory d, which info describes.
func (w *walker) dir(ctx context.Context, d vfs.Dir, info fs.FileInfo) error {
	entries, err := d.ReadDir()
	if err != nil {
		p := strings.TrimSuffix(string(w.path), "/")
		if p == "" {
			p = "."
		}
		w.fail(p, err)
		return nil
	}
	w.stack = append(w.stack, info)
	n := len(w.path)
	defer func() { w.stack, w.path = w.stack[:len(w.stack)-1], w.path[:n] }()
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		w.path = append(w.path[:n], e.Name()...)
		if err := w.entry(ctx, d, e.Name()); err != nil {
			return err
		}
	}
	return nil
}

// entry shows the entry name of the open directory d, and walks into it
// when it is a directory. The path of the walk is that of the entry. As in
// the reference, a directory that does not open shows no attributes, and a
// loop of links ends at the first directory that the walk is in already. That
// directory shows its attributes under the name of a link alone.
func (w *walker) entry(ctx context.Context, d vfs.Dir, name string) error {
	info, err := d.Lstat(name)
	if err != nil {
		w.fail(string(w.path), err)
		return nil
	}
	x, ok := vfs.XattrsOf(d)
	if !ok {
		w.fail(string(w.path), errNoXattrs)
		return nil
	}
	link := info.Mode()&fs.ModeSymlink != 0
	var sub vfs.Dir
	switch {
	case info.IsDir():
		sub, err = d.OpenDir(name)
	case link && w.follow == walk.Logical:
		// -L asks to leave the tree here.
		p := string(w.path)
		if t, serr := w.inv.Stat(p); serr == nil && t.IsDir() {
			info = t
			var fsys fs.FS
			var target string
			if fsys, target, err = walk.Target(w.inv, p); err == nil {
				sub, err = vfs.OpenDir(fsys, target)
			}
		}
	}
	if err == nil && sub != nil && len(w.stack) >= maxDepth {
		sub.Close()
		err = syscall.ENAMETOOLONG
	}
	if err != nil {
		w.fail(string(w.path), err)
		return nil
	}
	if sub == nil {
		return w.show(string(w.path), x, name, !w.nofollow)
	}
	defer sub.Close()
	if now, err := sub.Stat(); err == nil {
		info = now
	}
	if st, ok := vfs.StatOf(info); w.oneFS && ok && st.Dev != w.dev {
		return nil
	}
	loop := slices.ContainsFunc(w.stack, func(up fs.FileInfo) bool { return vfs.SameFile(up, info) })
	if loop && !link {
		return nil
	}
	if err := w.show(string(w.path), x, name, !w.nofollow); err != nil || loop {
		return err
	}
	w.path = append(w.path, '/')
	return w.dir(ctx, sub, info)
}

// show shows the attributes of the file p, whose name in x is name. The
// error is that of a write.
func (g *getter) show(p string, x vfs.Xattrs, name string, follow bool) error {
	names := []string{g.name}
	if !g.hasName {
		all, err := x.Listxattr(name, follow)
		switch {
		case errors.Is(err, syscall.ENOTSUP):
			// A file system without attributes has none to show.
			return nil
		case err != nil:
			g.fail(p, err)
			return nil
		}
		slices.Sort(all)
		names = all
		if g.match != nil {
			names = nil
			for _, a := range all {
				match, err := g.match.Match(a)
				if err != nil {
					g.failed = true
					_ = g.out.Flush()
					fmt.Fprintf(g.inv.Stderr, "%s: %s: %s\n", printable(p, "\n\r\\", g.ttyErr), printable(a, "\n\r\\", g.ttyErr), err)
				} else if match {
					names = append(names, a)
				}
			}
		}
	}
	first := true
	for _, a := range names {
		var value []byte
		values := g.hasName || g.dump || g.raw
		if values {
			var err error
			if value, err = x.Getxattr(name, a, follow); err != nil {
				g.failName(p, a, err)
				continue
			}
		}
		if g.raw {
			if g.ttyOut {
				value = []byte(safeText(string(value), "\n\t"))
			}
			if _, err := g.out.Write(value); err != nil {
				return err
			}
			continue
		}
		if first {
			first = false
			fmt.Fprintf(g.out, "# file: %s\n", printable(g.shown(p), "\n\r\\", g.ttyOut))
		}
		g.out.WriteString(printable(a, "\n\r\\=", g.ttyOut))
		if values {
			g.out.WriteByte('=')
			g.out.WriteString(encode(value, g.encoding, g.ttyOut))
		}
		if err := g.out.WriteByte('\n'); err != nil {
			return err
		}
	}
	if first {
		return nil
	}
	return g.out.WriteByte('\n')
}

// shown returns the path p as the output names it: without the slashes at
// its start, unless --absolute-names is set.
func (g *getter) shown(p string) string {
	if g.absolute || !strings.HasPrefix(p, "/") {
		return p
	}
	if !g.stripped {
		g.stripped = true
		_ = g.out.Flush()
		g.inv.Errorf("Removing leading '/' from absolute path names")
	}
	return strings.TrimLeft(p, "/")
}

// errText returns the text of err, without its path.
func errText(err error) string {
	switch err = applet.Unwrap(err); {
	case errors.Is(err, vfs.ErrNoXattr):
		return "No such attribute"
	case err == errors.ErrUnsupported:
		return "The extended attributes of this kind of file are not supported on this system"
	}
	return applet.ErrorText(err)
}
