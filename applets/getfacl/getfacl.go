// Package getfacl holds the applets getfacl and setfacl, which follow getfacl
// and setfacl of acl 2.4.0 (D47, D51). They show and change the access control
// lists (ACLs) of POSIX of files, through [vfs.ACLs].
package getfacl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// Getfacl is the applet getfacl.
var Getfacl = &applet.Command{Name: "getfacl", Run: runGet}

// The lines of a usage error, as the reference writes them.
const (
	getSynopsis      = "Usage: getfacl [-aceEsRLPtpndvh] file ..."
	getSynopsisPOSIX = "Usage: getfacl [-d] file ..."
	getHint          = "Try `getfacl --help' for more information."
)

// commentColumn is the column of the comment about the effective rights on a
// terminal.
const commentColumn = 40

// maxName is the longest name of a file on the standard input.
const maxName = 1 << 20

// getter holds the options and the state of one run of getfacl.
type getter struct {
	inv   *applet.Invocation
	out   *bufio.Writer
	names *names
	// ttyOut and ttyErr are true when the output and the messages go to a
	// terminal, which gets no control character of a name (D82).
	ttyOut, ttyErr bool

	access, dflt         bool
	noHeader             bool
	allEffective, noEffs bool
	skipBase             bool
	recurse              bool
	follow               walk.Follow
	oneFS                bool
	table                bool
	absolute             bool
	// posix shows no line of flags.
	posix bool

	// stripped is true after the message about the slash of a name.
	stripped bool
	failed   bool
}

// runGet runs getfacl.
func runGet(ctx context.Context, inv *applet.Invocation) applet.Result {
	g := &getter{
		inv: inv, out: bufio.NewWriter(inv.Stdout), follow: walk.CommandLine,
		ttyOut: inv.IsTerminal(1), ttyErr: inv.IsTerminal(2),
	}
	_, g.posix = inv.Env.Lookup("POSIXLY_CORRECT")
	var numeric bool
	spec := applet.Spec{
		Usage:    "show the access control lists of files",
		Operands: "FILE...",
		Status:   2,
		Synopsis: getSynopsis,
		Hint:     getHint,
		Flags: ox.Flags().
			Bool("default", "show the default ACL only", ox.Bind(&g.dflt), ox.Short("d")),
	}
	if g.posix {
		spec.Synopsis = getSynopsisPOSIX
	} else {
		spec.HelpShort, spec.VersionShort = "h", "v"
		spec.Flags = ox.Flags().
			Bool("access", "show the access ACL only", ox.Bind(&g.access), ox.Short("a")).
			Bool("default", "show the default ACL only", ox.Bind(&g.dflt), ox.Short("d")).
			Bool("omit-header", "leave out the lines with the name and the owner", ox.Bind(&g.noHeader), ox.Short("c")).
			Hook("all-effective", "show the effective rights of each entry that has a mask", func(*ox.Context) { g.allEffective, g.noEffs = true, false }, ox.Short("e")).
			Hook("no-effective", "show no effective rights", func(*ox.Context) { g.allEffective, g.noEffs = false, true }, ox.Short("E")).
			Bool("skip-base", "leave out the files whose mode says all", ox.Bind(&g.skipBase), ox.Short("s")).
			Bool("recursive", "show the files in each directory too", ox.Bind(&g.recurse), ox.Short("R")).
			Hook("logical", "follow each symbolic link", func(*ox.Context) { g.follow = walk.Logical }, ox.Short("L")).
			Hook("physical", "refuse a symbolic link on the command line", func(*ox.Context) { g.follow = walk.Physical }, ox.Short("P")).
			Bool("tabular", "show the two ACLs in a table", ox.Bind(&g.table), ox.Short("t")).
			Bool("numeric", "show the numbers of users and groups", ox.Bind(&numeric), ox.Short("n")).
			Bool("one-file-system", "stay on the file system of each FILE", ox.Bind(&g.oneFS)).
			Bool("absolute-names", "keep the slash at the start of a name", ox.Bind(&g.absolute), ox.Short("p"))
	}
	ops, res, ok := inv.Parse(spec)
	if !ok {
		return res
	}
	g.names = newNames(inv, numeric)
	if !g.access && !g.dflt {
		g.access, g.dflt = true, !g.posix
	}
	if len(ops) == 0 {
		if !g.posix {
			return inv.Usage(2, "")
		}
		ops = []string{"-"}
	}
	for _, p := range ops {
		var err error
		if p == "-" {
			err = g.list(ctx)
		} else {
			err = g.operand(ctx, p)
		}
		if ctx.Err() != nil {
			break
		}
		if err != nil {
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
	fileError(g.inv, g.ttyErr, p, err)
}

// fileError writes the error err of the file p. A terminal gets no control
// character of p.
func fileError(inv *applet.Invocation, tty bool, p string, err error) {
	if tty {
		p = printable(p, pathEscapes, true)
	}
	inv.Errorf("%s: %s", p, errText(err))
}

// list shows the files that the standard input names, one on each line.
func (g *getter) list(ctx context.Context) error {
	err := readNames(g.inv.Stdin, func(p string) error { return g.operand(ctx, p) })
	var re *readError
	if errors.As(err, &re) {
		g.fail("standard input", re.err)
		return nil
	}
	return err
}

// readError is the error of a read of the names of files.
type readError struct{ err error }

// Error returns the text of the error.
func (e *readError) Error() string { return e.err.Error() }

// Unwrap returns the error of the read.
func (e *readError) Unwrap() error { return e.err }

// readNames calls do for each line of r. It leaves out an empty line. The
// error is a *[readError] or that of do.
func readNames(r io.Reader, do func(p string) error) error {
	if r == nil {
		return nil
	}
	s := bufio.NewScanner(r)
	s.Buffer(nil, maxName)
	s.Split(scanLines)
	for s.Scan() {
		if s.Text() == "" {
			continue
		}
		if err := do(s.Text()); err != nil {
			return err
		}
	}
	if err := s.Err(); err != nil {
		return &readError{err}
	}
	return nil
}

// scanLines splits the text at each line feed. Unlike [bufio.ScanLines], it
// keeps a carriage return.
func scanLines(data []byte, atEOF bool) (int, []byte, error) {
	for i, c := range data {
		if c == '\n' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// operand shows the file p, and with -R the files under it. The error is that
// of a write or of the context.
func (g *getter) operand(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w := &walk.AttrWalk{Inv: g.inv, Follow: g.follow, OneFS: g.oneFS, SkipLinks: true, Fail: g.fail, Visit: func(e walk.AttrFile) error {
		f, err := inTree(g.inv, e)
		if err != nil {
			g.fail(e.Path, err)
			return nil
		}
		return g.show(f)
	}}
	var d vfs.Dir
	var info fs.FileInfo
	if g.recurse {
		var err error
		if d, info, err = w.Open(p); err != nil {
			g.fail(p, err)
			return nil
		}
	}
	if d != nil {
		defer d.Close()
	}
	f, err := openFile(g.inv, p, g.follow == walk.Physical)
	if err != nil {
		g.fail(p, err)
		return nil
	}
	if err := g.show(f); err != nil || d == nil {
		return err
	}
	return w.Walk(ctx, p, d, info)
}

// show shows the ACLs of f. The error is that of a write.
func (g *getter) show(f *file) error {
	var acls [2]vfs.ACL
	for kind, want := range [2]bool{vfs.AccessACL: g.access, vfs.DefaultACL: g.dflt} {
		if !want {
			continue
		}
		var err error
		if acls[kind], err = f.get(vfs.ACLKind(kind)); err != nil {
			g.fail(f.path, err)
			return nil
		}
	}
	access, dflt := acls[vfs.AccessACL], acls[vfs.DefaultACL]
	if g.skipBase && (len(access) == 0 || access.Minimal()) && len(dflt) == 0 {
		return nil
	}
	if g.table {
		g.showTable(f, access, dflt)
		if g.noHeader && len(access)+len(dflt) == 0 {
			return nil
		}
		return g.out.WriteByte('\n')
	}
	if g.noHeader && len(access)+len(dflt) == 0 {
		return nil
	}
	if !g.noHeader {
		g.header(f)
	}
	g.entries(access, "")
	prefix := ""
	if g.access {
		prefix = "default:"
	}
	g.entries(dflt, prefix)
	return g.out.WriteByte('\n')
}

// header writes the lines with the name, the owner and the flags of f.
func (g *getter) header(f *file) {
	fmt.Fprintf(g.out, "# file: %s\n", printable(g.shown(f.path), pathEscapes, g.ttyOut))
	if st, ok := vfs.StatOf(f.info); ok {
		fmt.Fprintf(g.out, "# owner: %s\n", printable(g.names.user(uint32(st.UID)), nameEscapes, g.ttyOut))
		fmt.Fprintf(g.out, "# group: %s\n", printable(g.names.group(uint32(st.GID)), nameEscapes, g.ttyOut))
	}
	if mode := f.info.Mode(); !g.posix && mode&specialBits != 0 {
		fmt.Fprintf(g.out, "# flags: %s\n", flagsText(mode))
	}
}

// specialBits are the bits of a mode that the line of flags shows.
const specialBits = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// flagBits holds the letters of the line of flags, in order.
var flagBits = [...]struct {
	letter byte
	bit    fs.FileMode
}{{'s', fs.ModeSetuid}, {'s', fs.ModeSetgid}, {'t', fs.ModeSticky}}

// flagsText returns the special bits of mode, such as s-t.
func flagsText(mode fs.FileMode) string {
	b := []byte("---")
	for i, f := range flagBits {
		if mode&f.bit != 0 {
			b[i] = f.letter
		}
	}
	return string(b)
}

// entries writes the entries of a, each on a line after prefix.
func (g *getter) entries(a vfs.ACL, prefix string) {
	mask := uint8(7)
	i := a.Find(vfs.ACLMask, 0)
	if i >= 0 {
		mask = a[i].Perm
	}
	for _, e := range a {
		text := prefix + g.names.entryText(e, false, g.ttyOut)
		g.out.WriteString(text)
		masked := e.Tag.Named() || e.Tag == vfs.ACLGroupObj
		if i >= 0 && masked && !g.noEffs && (g.allEffective || e.Perm&^mask != 0) {
			tabs := 1
			if g.ttyOut {
				tabs = max(1, (commentColumn-len(text)+7)/8)
			}
			fmt.Fprintf(g.out, "%s#effective:%s", strings.Repeat("\t", tabs), permText(e.Perm&mask))
		}
		g.out.WriteByte('\n')
	}
}

// showTable writes the two ACLs of f side by side. A capital letter is a right
// that the mask takes away.
func (g *getter) showTable(f *file, access, dflt vfs.ACL) {
	fmt.Fprintf(g.out, "# file: %s\n", printable(g.shown(f.path), pathEscapes, g.ttyOut))
	all := append(vfs.ACL(nil), access...)
	for _, e := range dflt {
		if all.Find(e.Tag, e.ID) < 0 {
			all = append(all, e)
		}
	}
	all.Sort()
	var owner, group uint32
	if st, ok := vfs.StatOf(f.info); ok {
		owner, group = uint32(st.UID), uint32(st.GID)
	}
	texts := make([]string, len(all))
	width := 8
	for i, e := range all {
		switch e.Tag {
		case vfs.ACLUserObj:
			texts[i] = g.names.user(owner)
		case vfs.ACLUser:
			texts[i] = g.names.user(e.ID)
		case vfs.ACLGroupObj:
			texts[i] = g.names.group(group)
		case vfs.ACLGroup:
			texts[i] = g.names.group(e.ID)
		}
		texts[i] = printable(texts[i], tableEscapes, g.ttyOut)
		width = max(width, len(texts[i]))
	}
	for i, e := range all {
		tag := tagText(e.Tag, false)
		if e.Tag == vfs.ACLUserObj || e.Tag == vfs.ACLGroupObj {
			tag = strings.ToUpper(tag)
		}
		fmt.Fprintf(g.out, "%-5s  %-*s  %s  %s\n", tag, width, texts[i], g.cell(access, e), g.cell(dflt, e))
	}
}

// cell returns the rights of the entry of a that has the tag and the number
// of e, for a table.
func (g *getter) cell(a vfs.ACL, e vfs.ACLEntry) string {
	i := a.Find(e.Tag, e.ID)
	if i < 0 {
		return "   "
	}
	b := []byte(permText(a[i].Perm))
	if m := a.Find(vfs.ACLMask, 0); m >= 0 && (e.Tag.Named() || e.Tag == vfs.ACLGroupObj) {
		for j := range b {
			if b[j] != '-' && a[m].Perm&(4>>j) == 0 {
				b[j] -= 'a' - 'A'
			}
		}
	}
	return string(b)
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
