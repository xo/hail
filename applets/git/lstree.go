//go:build !tinygo && !js && !wasip1

package git

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"

	"github.com/xo/hail/vfs"
)

// treeLister writes the entries of a tree for ls-tree.
type treeLister struct {
	g *git
	r *repo

	deep, trees, onlyTrees, long, names, objects, nul, full bool
	digits                                                  int
	paths                                                   []string
}

// lsTree is the command ls-tree.
func (g *git) lsTree(args []string) error {
	l := &treeLister{g: g}
	var fullTree, status bool
	var abbrev, format string
	ops, after, _, err := g.options("ls-tree", "list the files of a commit or a tree", "COMMIT [PATH]...", args, ox.Flags().
		Bool("recursive", "list the files in the folders too", ox.Short("r"), ox.ShortOnly(), ox.Bind(&l.deep)).
		Bool("trees", "with -r, list the folders too", ox.Short("t"), ox.ShortOnly(), ox.Bind(&l.trees)).
		Bool("directories", "list only the folders", ox.Short("d"), ox.ShortOnly(), ox.Bind(&l.onlyTrees)).
		Bool("long", "show the size of each file", ox.Short("l"), ox.Bind(&l.long)).
		Bool("null", "end each line with a NUL", ox.Short("z"), ox.ShortOnly(), ox.Bind(&l.nul)).
		Bool("name-only", "print only the names", ox.Bind(&l.names)).
		Bool("name-status", "the same as --name-only", ox.Bind(&status)).
		Bool("object-only", "print only the objects", ox.Bind(&l.objects)).
		Bool("full-name", "print the names from the top of the repository", ox.Bind(&l.full)).
		Bool("full-tree", "list the whole tree, and not only the working directory", ox.Bind(&fullTree)).
		String("abbrev", "print N digits of each object", ox.Spec("N"), ox.NoArg(true, "-1"), ox.OptionalValue("N"), ox.Bind(&abbrev)).
		String("format", "not supported", ox.Spec("FORMAT"), ox.Bind(&format)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	switch l.names = l.names || status; {
	case format != "":
		return fatalf("git of hail has no ls-tree --format")
	case len(ops) == 0:
		return usagef("ls-tree needs a commit or a tree")
	case countTrue(l.names, l.objects, l.long) > 1:
		return usagef("only one of --name-only, --object-only and --long can be used")
	}
	if l.r, err = g.open(); err != nil {
		return err
	}
	r := l.r
	defer func() { _ = r.Close() }()
	switch abbrev {
	case "":
	case "-1":
		l.digits = g.abbrev(r)
	default:
		if l.digits, err = count(abbrev, "--abbrev", 0); err != nil {
			return err
		}
	}
	prefix := r.prefix
	if fullTree {
		prefix, l.full = "", true
	}
	for _, p := range ops[1:] {
		dir := strings.HasSuffix(p, "/")
		if p = path.Clean(prefix + slash(p)); p == ".." || strings.HasPrefix(p, "../") {
			return fatalf("%s: '%s' is outside repository", p, p)
		}
		if p == "." {
			p = ""
		} else if dir {
			p += "/"
		}
		l.paths = append(l.paths, p)
	}
	if len(l.paths) == 0 && prefix != "" {
		l.paths = []string{prefix}
	}
	h, err := r.objectOf(ops[0])
	if err != nil {
		return fatalf("Not a valid object name %s", ops[0])
	}
	if h, err = r.follow(h, "tree", ops[0]); err != nil {
		return fatalf("not a tree object")
	}
	t, err := r.TreeObject(h)
	if err != nil {
		return err
	}
	return l.list(t, "")
}

// wants reports whether a path names the entry p, and whether one names
// something in the folder p.
func (l *treeLister) wants(p string) (in, below bool) {
	if len(l.paths) == 0 {
		return true, false
	}
	for _, want := range l.paths {
		name := strings.TrimSuffix(want, "/")
		in = in || want == "" || p == want || strings.HasPrefix(p, name+"/") || p == name && !strings.HasSuffix(want, "/")
		below = below || strings.HasPrefix(want, p+"/")
	}
	return in, below
}

// list writes the entries of the tree t, which is the folder dir.
func (l *treeLister) list(t *object.Tree, dir string) error {
	for i := range t.Entries {
		if err := l.g.ctx.Err(); err != nil {
			return err
		}
		e := &t.Entries[i]
		p := dir + e.Name
		in, below := l.wants(p)
		if !in && !below {
			continue
		}
		isDir := e.Mode == filemode.Dir
		enter := isDir && (l.deep && in || below)
		if in && (!enter || l.trees || l.onlyTrees) && (isDir || !l.onlyTrees) || below && !in && isDir && l.trees {
			if err := l.write(e, p); err != nil {
				return err
			}
		}
		if !enter {
			continue
		}
		sub, err := l.r.TreeObject(e.Hash)
		if err != nil {
			return err
		}
		if err := l.list(sub, p+"/"); err != nil {
			return err
		}
	}
	return nil
}

// write writes one entry.
func (l *treeLister) write(e *object.TreeEntry, p string) error {
	g, end := l.g, "\n"
	if !l.full {
		p = l.r.relative(p)
	}
	if l.nul {
		end = "\x00"
	} else {
		p = g.quotePath(l.r, p)
	}
	hash := e.Hash.String()
	if l.digits > 0 {
		hash = l.r.short(e.Hash, l.digits)
	}
	kind := "blob"
	switch e.Mode {
	case filemode.Dir:
		kind = "tree"
	case filemode.Submodule:
		kind = "commit"
	}
	size := ""
	if l.long {
		size = "      -"
		if kind == "blob" {
			b, err := l.r.BlobObject(e.Hash)
			if err != nil {
				return err
			}
			size = fmt.Sprintf("%7d", b.Size)
		}
		size = " " + size
	}
	switch {
	case l.names:
		_, err := g.out.WriteString(p + end)
		return err
	case l.objects:
		_, err := g.out.WriteString(hash + end)
		return err
	}
	_, err := fmt.Fprintf(g.out, "%06o %s %s%s\t%s%s", uint32(e.Mode), kind, hash, size, p, end)
	return err
}

// hashObject is the command hash-object.
func (g *git) hashObject(args []string) error {
	var stdin, paths, write, plain bool
	var kind, as string
	ops, after, _, err := g.options("hash-object", "print the name that a file has as an object", "FILE...", args, ox.Flags().
		String("type", "the type of the object, which can only be blob", ox.Spec("TYPE"), ox.Short("t"), ox.ShortOnly(), ox.Bind(&kind)).
		Bool("write", "write the object into the repository", ox.Short("w"), ox.ShortOnly(), ox.Bind(&write)).
		Bool("stdin", "read the standard input", ox.Bind(&stdin)).
		Bool("stdin-paths", "read the names of the files from the standard input", ox.Bind(&paths)).
		Bool("no-filters", "accepted, and does nothing", ox.Bind(&plain)).
		String("path", "accepted: the applet runs no filter", ox.Spec("FILE"), ox.Bind(&as)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	switch {
	case kind != "" && kind != "blob":
		return fatalf("git of hail has no hash-object -t %s", kind)
	case paths && (stdin || len(ops) > 0):
		return usagef("Can't use --stdin-paths with --stdin or a file")
	}
	r, err := g.open()
	if err != nil && (write || !isNoRepo(err)) {
		return err
	}
	if err != nil {
		r = nil
	} else {
		defer func() { _ = r.Close() }()
	}
	hash := func(rd io.Reader, size int64, name string) error {
		var o plumbing.EncodedObject = &plumbing.MemoryObject{}
		if r != nil {
			o = r.Storer.NewEncodedObject()
		}
		if size > maxDiff {
			return fatalf("'%s' is too large", name)
		}
		o.SetType(plumbing.BlobObject)
		w, err := o.Writer()
		if err != nil {
			return err
		}
		n, err := io.Copy(w, io.LimitReader(rd, maxDiff+1))
		if err != nil {
			return fatalf("cannot read '%s': %s", name, errText(err))
		}
		if n > maxDiff {
			return fatalf("'%s' is too large", name)
		}
		if err := w.Close(); err != nil {
			return err
		}
		h := o.Hash()
		if write {
			if h, err = r.Storer.SetEncodedObject(o); err != nil {
				return err
			}
		}
		fmt.Fprintln(g.out, h)
		return nil
	}
	file := func(name string) error {
		f, err := g.inv.Open(name)
		if err != nil {
			return fatalf("could not open '%s' for reading: %s", name, errText(err))
		}
		defer f.Close()
		size := int64(0)
		if fi, err := f.Stat(); err == nil {
			if fi.IsDir() {
				return fatalf("Unable to hash %s", name)
			}
			size = fi.Size()
		}
		return hash(f, size, name)
	}
	if stdin {
		if err := hash(g.inv.Stdin, 0, "the standard input"); err != nil {
			return err
		}
	}
	if paths {
		in := bufio.NewScanner(g.inv.Stdin)
		in.Buffer(nil, maxName)
		for in.Scan() {
			if err := file(in.Text()); err != nil {
				return err
			}
		}
		return in.Err()
	}
	for _, name := range ops {
		if err := file(name); err != nil {
			return err
		}
	}
	return nil
}

// checkAttr is the command check-attr. The tool setuptools-scm asks with it
// for the files that an archive leaves out.
func (g *git) checkAttr(args []string) error {
	var all, cached, stdin, nul bool
	var source string
	ops, after, dashes, err := g.options("check-attr", "print the attributes of files", "NAME... -- FILE...", args, ox.Flags().
		Bool("all", "print every attribute of the files", ox.Short("a"), ox.Bind(&all)).
		Bool("cached", "not supported", ox.Bind(&cached)).
		String("source", "not supported", ox.Spec("COMMIT"), ox.Bind(&source)).
		Bool("stdin", "read the names of the files from the standard input", ox.Bind(&stdin)).
		Bool("null", "end each name and each value with a NUL", ox.Short("z"), ox.ShortOnly(), ox.Bind(&nul)))
	if err != nil {
		return err
	}
	if cached || source != "" {
		return fatalf("git of hail has no check-attr with --cached or --source")
	}
	names, files := ops, after
	switch {
	case all:
		names, files = nil, append(ops, after...)
	case !dashes && !stdin && len(ops) > 0:
		names, files = ops[:1], ops[1:]
	}
	switch {
	case !all && len(names) == 0:
		return usagef("No attribute specified")
	case stdin && len(files) > 0:
		return usagef("Can't specify files with --stdin")
	case !stdin && len(files) == 0:
		return usagef("No file specified")
	}
	for _, n := range names {
		if strings.HasPrefix(n, "-") || n == "" {
			return errorf("%s: not a valid attribute name", n)
		}
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	rules, err := g.pathRules(r)
	if err != nil {
		return err
	}
	line := func(file, name, value string) {
		switch value {
		case attrSet:
			value = "set"
		case attrUnset:
			value = "unset"
		case "":
			value = "unspecified"
		}
		if nul {
			fmt.Fprintf(g.out, "%s\x00%s\x00%s\x00", file, name, value)
			return
		}
		fmt.Fprintf(g.out, "%s: %s: %s\n", g.quotePath(r, file), name, value)
	}
	check := func(file string) error {
		p := path.Clean(r.prefix + slash(file))
		if vfs.IsAbs(file) {
			rest, ok := strings.CutPrefix(g.clean(file), strings.TrimRight(r.top, "/")+"/")
			if !ok {
				return fatalf("%s: '%s' is outside repository at '%s'", file, file, r.top)
			}
			p = rest
		}
		if p == ".." || strings.HasPrefix(p, "../") {
			return fatalf("%s: '%s' is outside repository at '%s'", file, file, r.top)
		}
		has := rules.of(p, strings.HasSuffix(file, "/"))
		if !all {
			for _, n := range names {
				line(file, n, has[n])
			}
			return nil
		}
		for _, n := range rules.inOrder(has) {
			if has[n] != "" {
				line(file, n, has[n])
			}
		}
		return nil
	}
	if !stdin {
		for _, f := range files {
			if err := check(f); err != nil {
				return err
			}
		}
		return nil
	}
	in := bufio.NewScanner(g.inv.Stdin)
	in.Buffer(nil, maxName)
	if nul {
		in.Split(splitNUL)
	}
	for in.Scan() {
		if err := check(in.Text()); err != nil {
			return err
		}
		if err := g.out.Flush(); err != nil {
			return err
		}
	}
	return in.Err()
}

// splitNUL splits a text at each NUL.
func splitNUL(b []byte, end bool) (int, []byte, error) {
	for i, c := range b {
		if c == 0 {
			return i + 1, b[:i], nil
		}
	}
	if end && len(b) > 0 {
		return len(b), b, nil
	}
	return 0, nil, nil
}
