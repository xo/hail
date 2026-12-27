//go:build !tinygo && !js && !wasip1

package git

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// archiver writes the files of a tree into an archive.
type archiver struct {
	g *git
	r *repo
	// commit is nil for an archive of a tree.
	commit *object.Commit
	when   time.Time
	// top is the folder of the tree that the archive starts at, with a slash
	// at its end, or "".
	top, prefix string
	rules       *attrRules
	paths       specs
	used        []bool
	// waits holds the folders whose entry comes before the first file in
	// them.
	waits []object.TreeEntry
	names []string
	add   func(name string, e object.TreeEntry, data io.Reader, size int64) error
}

// archive is the command archive. go gets a module out of a repository with
// it.
func (g *git) archive(args []string) error {
	var format, prefix, output string
	var list, verbose, worktree bool
	level := -1
	for i, a := range args {
		if a == "--" {
			break
		}
		if len(a) == 2 && a[0] == '-' && a[1] >= '0' && a[1] <= '9' {
			level = int(a[1] - '0')
			args = append(append([]string(nil), args[:i]...), args[i+1:]...)
			break
		}
	}
	ops, after, _, err := g.options("archive", "write the files of a commit as a tar or a zip file", "COMMIT [PATH]...", args, ox.Flags().
		String("format", "write a tar, a tar.gz, a tgz or a zip file", ox.Spec("FORMAT"), ox.Bind(&format)).
		String("prefix", "put PREFIX before each name", ox.Spec("PREFIX"), ox.Bind(&prefix)).
		String("output", "write to FILE, whose end gives the format", ox.Spec("FILE"), ox.Short("o"), ox.Bind(&output)).
		Bool("list", "list the formats", ox.Short("l"), ox.Bind(&list)).
		Bool("worktree-attributes", "not supported", ox.Bind(&worktree)).
		Bool("verbose", "write each name to the standard error", ox.Short("v"), ox.Bind(&verbose)))
	if err != nil {
		return err
	}
	if list {
		g.out.WriteString("tar\ntgz\ntar.gz\nzip\n")
		return nil
	}
	if worktree {
		return fatalf("git of hail has no archive with --worktree-attributes")
	}
	ops = append(ops, after...)
	if len(ops) == 0 {
		return usagef("archive needs a commit or a tree")
	}
	if format == "" {
		format = "tar"
		for _, end := range []string{"tar.gz", "tgz", "zip"} {
			if strings.HasSuffix(output, "."+end) {
				format = end
			}
		}
	}
	switch format {
	case "tar", "tar.gz", "tgz", "zip":
	default:
		return fatalf("Unknown archive format '%s'", format)
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	a := &archiver{g: g, r: r, prefix: prefix, top: r.prefix, when: g.inv.Now(), rules: &attrRules{}}
	h, err := r.objectOf(ops[0])
	if err != nil {
		return fatalf("not a valid object name: %s", ops[0])
	}
	if c, err := r.peel(h); err == nil {
		a.commit, a.when = c, c.Committer.When
	}
	th, err := r.follow(h, "tree", ops[0])
	if err != nil {
		return fatalf("not a tree object: %s", h)
	}
	t, err := r.TreeObject(th)
	if err != nil {
		return err
	}
	if a.paths, err = g.specs(r, ops[1:]); err != nil {
		return err
	}
	a.used = make([]bool, len(a.paths))
	if err := a.readRules(t); err != nil {
		return err
	}
	if a.top != "" {
		switch sub, err := t.Tree(strings.TrimSuffix(a.top, "/")); {
		case errors.Is(err, object.ErrDirectoryNotFound):
			// Git writes an archive without files
			t = &object.Tree{}
		case err != nil:
			return err
		default:
			t = sub
		}
	}
	// a path that names nothing is an error before the output starts
	if len(a.paths) > 0 {
		a.add = func(string, object.TreeEntry, io.Reader, int64) error { return nil }
		if err := a.walk(t, a.top, false); err != nil {
			return err
		}
		if i := a.paths.missed(a.used); i >= 0 {
			return fatalf("pathspec '%s' did not match any files", ops[1+i])
		}
	}
	w := io.Writer(g.out)
	var file vfs.File
	if output != "" {
		if file, err = g.inv.OpenFile(output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666); err != nil {
			return fatalf("could not create archive file '%s': %s", output, applet.ErrorText(err))
		}
		w = file
	} else if g.inv.IsTerminal(1) {
		return fatalf("the archive does not go to a terminal. Use -o FILE")
	}
	if err = a.write(w, t, format, level, verbose); file != nil {
		err = errors.Join(err, file.Close())
	}
	return err
}

// write writes the archive of the tree t.
func (a *archiver) write(w io.Writer, t *object.Tree, format string, level int, verbose bool) error {
	var end func() error
	switch format {
	case "zip":
		z := zip.NewWriter(w)
		if level < 0 {
			level = flate.DefaultCompression
		}
		z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, level) })
		if a.commit != nil {
			if err := z.SetComment(a.commit.Hash.String()); err != nil {
				return err
			}
		}
		a.add, end = a.zipEntry(z, level), z.Close
	case "tar":
		tw := &tarWriter{w: w, when: a.when.Unix()}
		a.add, end = tw.entry, tw.close
	default:
		z, err := gzip.NewWriterLevel(w, level)
		if err != nil {
			return err
		}
		tw := &tarWriter{w: z, when: a.when.Unix()}
		a.add, end = tw.entry, func() error { return errors.Join(tw.close(), z.Close()) }
	}
	if a.commit != nil && format != "zip" {
		if err := a.add("", object.TreeEntry{Hash: a.commit.Hash}, nil, 0); err != nil {
			return err
		}
	}
	if verbose {
		add := a.add
		a.add = func(name string, e object.TreeEntry, data io.Reader, size int64) error {
			if name != "" {
				a.g.notef("%s", name)
			}
			return add(name, e, data, size)
		}
	}
	if strings.HasSuffix(a.prefix, "/") {
		if err := a.add(a.prefix, object.TreeEntry{Mode: filemode.Dir}, nil, 0); err != nil {
			return err
		}
	}
	if err := a.walk(t, a.top, true); err != nil {
		return err
	}
	return end()
}

// readRules reads the attributes of the tree t and of the repository. The
// file info/attributes wins, and go turns export-ignore and export-subst off
// there.
func (a *archiver) readRules(t *object.Tree) error {
	if err := a.g.userRules(a.r, a.rules); err != nil {
		return err
	}
	found, _, err := a.g.attributeFiles(a.r, t)
	if err != nil {
		return err
	}
	a.rules.join(found)
	return a.g.readRules(a.rules, a.r.common+"/info/attributes")
}

// walk adds the entries of the tree t, which is the folder dir. data is
// false for a walk that only looks which paths there are.
func (a *archiver) walk(t *object.Tree, dir string, data bool) error {
	for _, e := range t.Entries {
		if err := a.g.ctx.Err(); err != nil {
			return err
		}
		full := dir + e.Name
		isDir := e.Mode == filemode.Dir || e.Mode == filemode.Submodule
		in, above := a.wants(full, isDir)
		if !in && !above {
			continue
		}
		attrs := a.rules.of(full, isDir)
		if attrs["export-ignore"] == attrSet {
			continue
		}
		name := a.prefix + strings.TrimPrefix(full, a.top)
		if isDir {
			depth := len(a.waits)
			a.waits, a.names = append(a.waits, e), append(a.names, name+"/")
			if in {
				if err := a.flush(); err != nil {
					return err
				}
			}
			if e.Mode == filemode.Dir {
				sub, err := a.r.TreeObject(e.Hash)
				if err != nil {
					return err
				}
				if err := a.walk(sub, full+"/", data); err != nil {
					return err
				}
			}
			a.waits, a.names = a.waits[:min(depth, len(a.waits))], a.names[:min(depth, len(a.names))]
			continue
		}
		if err := a.flush(); err != nil {
			return err
		}
		if !data {
			continue
		}
		if err := a.file(full, name, e, attrs); err != nil {
			return err
		}
	}
	return nil
}

// flush adds the folders that wait.
func (a *archiver) flush() error {
	for i, e := range a.waits {
		e.Mode = filemode.Dir
		if err := a.add(a.names[i], e, nil, 0); err != nil {
			return err
		}
	}
	a.waits, a.names = nil, nil
	return nil
}

// wants reports whether the paths of the command line name the entry p, and
// for a folder whether they can name something in it.
func (a *archiver) wants(p string, isDir bool) (in, above bool) {
	if len(a.paths) == 0 {
		return true, false
	}
	for i := range a.paths {
		if a.paths.one(i, p) {
			a.used[i] = true
		}
	}
	return a.paths.match(p), isDir && a.paths.inside(p)
}

// file adds the file or the link e.
func (a *archiver) file(full, name string, e object.TreeEntry, attrs map[string]string) error {
	b, err := a.r.BlobObject(e.Hash)
	if err != nil {
		return err
	}
	if e.Mode != filemode.Symlink {
		change, err := a.changes(full, e, attrs)
		if err != nil {
			return err
		}
		if change != nil {
			if b.Size > largeObject {
				return fatalf("'%s' is too large for its attributes", full)
			}
			var buf bytes.Buffer
			if err := a.r.copyBlob(&buf, e.Hash); err != nil {
				return err
			}
			data, err := change(buf.Bytes(), e.Hash)
			if err != nil {
				return err
			}
			return a.add(name, e, bytes.NewReader(data), int64(len(data)))
		}
	}
	rd, err := b.Reader()
	if err != nil {
		return err
	}
	return errors.Join(a.add(name, e, rd, b.Size), rd.Close())
}

// changes returns what the attributes of the file p do with its content on
// the way into the archive, or nil for nothing.
func (a *archiver) changes(p string, e object.TreeEntry, attrs map[string]string) (func(b []byte, h plumbing.Hash) ([]byte, error), error) {
	if v := attrs["working-tree-encoding"]; v != "" && v != attrUnset && v != attrSet && !strings.EqualFold(v, "utf-8") {
		return nil, fatalf(".gitattributes gives '%s' the encoding %s, which git of hail does not change", p, v)
	}
	if v := attrs["filter"]; v == "lfs" {
		if skip, _ := parseBool(a.g.inv.Env.Get("GIT_LFS_SKIP_SMUDGE")); !skip {
			ok, err := a.r.isPointer(e)
			if err != nil {
				return nil, err
			}
			if ok {
				return nil, fatalf("'%s' is in LFS, which git of hail cannot get. With GIT_LFS_SKIP_SMUDGE=1 in the environment, it writes the pointer of LFS in its place", p)
			}
		}
	}
	crlf, auto := a.lineEnds(attrs)
	ident := attrs["ident"] == attrSet
	subst := attrs["export-subst"] == attrSet && a.commit != nil
	if !crlf && !ident && !subst {
		return nil, nil
	}
	return func(b []byte, h plumbing.Hash) ([]byte, error) {
		if ident {
			b = idMark.ReplaceAll(b, []byte("$$Id: "+h.String()+" $$"))
		}
		if crlf && !(auto && (isBinary(b) || bytes.IndexByte(b, '\r') >= 0)) {
			b = loneLF.ReplaceAll(b, []byte("$1\r\n"))
		}
		if subst {
			return a.substitute(b)
		}
		return b, nil
	}, nil
}

var (
	idMark = regexp.MustCompile(`\$Id(:[^$\n]*)?\$`)
	loneLF = regexp.MustCompile(`(^|[^\r])\n`)
)

// lineEnds reports whether a file with the attributes gets CR LF at the ends
// of its lines, and whether that depends on its content.
func (a *archiver) lineEnds(attrs map[string]string) (crlf, auto bool) {
	text, eol := attrs["text"], attrs["eol"]
	if text == "" {
		// the old name of the attribute
		switch v := attrs["crlf"]; v {
		case attrSet, attrUnset, "auto":
			text = v
		case "input":
			text, eol = attrSet, "lf"
		}
	}
	conv, _ := a.g.lookup(a.r, "core.autocrlf")
	on, _ := parseBool(conv)
	switch {
	case text == attrUnset:
		return false, false
	case text == "" && (eol == "lf" || eol == "crlf"):
		text = attrSet
	case text == "" && on:
		text = "auto"
	case text == "":
		return false, false
	}
	auto = text == "auto"
	switch {
	case eol == "lf", eol == "crlf":
		return eol == "crlf", auto
	case on, strings.EqualFold(conv, "input"):
		return on, auto
	}
	v, _ := a.g.lookup(a.r, "core.eol")
	return strings.EqualFold(v, "crlf"), auto
}

// substitute changes each $Format:FORMAT$ as export-subst asks for.
func (a *archiver) substitute(b []byte) ([]byte, error) {
	var out bytes.Buffer
	for {
		start := bytes.Index(b, []byte("$Format:"))
		if start < 0 {
			break
		}
		format := b[start+len("$Format:"):]
		end := bytes.IndexByte(format, '$')
		if end < 0 {
			break
		}
		out.Write(b[:start])
		names, err := a.r.names()
		if err != nil {
			return nil, err
		}
		text, err := a.g.expand(a.r, a.commit, &style{format: string(format[:end]), digits: a.g.abbrev(a.r), names: names})
		if err != nil {
			return nil, err
		}
		out.WriteString(text)
		b = format[end+1:]
	}
	out.Write(b)
	return out.Bytes(), nil
}

// zipEntry returns the function that adds an entry to z.
func (a *archiver) zipEntry(z *zip.Writer, level int) func(string, object.TreeEntry, io.Reader, int64) error {
	return func(name string, e object.TreeEntry, data io.Reader, size int64) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: a.when.In(a.g.inv.Zone())}
		// only a program and a link have the mode of a Unix system
		switch e.Mode {
		case filemode.Dir:
			h.ExternalAttrs = 0x10
		case filemode.Symlink:
			h.SetMode(fs.ModeSymlink | 0o777)
		case filemode.Executable:
			h.SetMode(0o755)
		}
		if e.Mode == filemode.Dir || e.Mode == filemode.Symlink || size == 0 || level == 0 {
			h.Method = zip.Store
		}
		w, err := z.CreateHeader(h)
		if err != nil || data == nil {
			return err
		}
		return copyAll(w, data, size)
	}
}

// copyAll copies size bytes. Another length is an error.
func copyAll(w io.Writer, r io.Reader, size int64) error {
	n, err := io.Copy(w, r)
	if err == nil && n != size {
		err = fatalf("an object of the archive has %d bytes and not %d", n, size)
	}
	return err
}

// tarWriter writes a tar file as Git does, byte for byte, so that its
// checksum is the same. The writer of the library archive/tar fills some
// fields of a header in another way.
type tarWriter struct {
	w    io.Writer
	when int64
	n    int64
}

const (
	tarBlock  = 512
	tarRecord = 20 * tarBlock
)

// entry adds an entry. One without a name is the comment with the commit.
func (t *tarWriter) entry(name string, e object.TreeEntry, data io.Reader, size int64) error {
	if name == "" {
		return t.extended("pax_global_header", 'g', paxRecord("comment", e.Hash.String()))
	}
	mode, kind, link := int64(0o664), byte('0'), ""
	switch e.Mode {
	case filemode.Dir:
		mode, kind = 0o775, '5'
	case filemode.Executable:
		mode = 0o775
	case filemode.Symlink:
		mode, kind = 0o777, '2'
		b, err := io.ReadAll(io.LimitReader(data, maxName))
		if err != nil {
			return err
		}
		link, data, size = string(b), nil, 0
	}
	var more string
	before, short := "", name
	if len(name) > 100 {
		if before, short = splitTarName(name); before == "" {
			more += paxRecord("path", name)
			short = e.Hash.String() + ".data"
		}
	}
	if len(link) > 100 {
		more += paxRecord("linkpath", link)
		link = "see " + e.Hash.String() + ".paxheader"
	}
	field := size
	if size > 1<<33-1 {
		more += paxRecord("size", strconv.FormatInt(size, 10))
		field = 0
	}
	if more != "" {
		if err := t.extended(e.Hash.String()+".paxheader", 'x', more); err != nil {
			return err
		}
	}
	if err := t.header(before, short, mode, field, kind, link); err != nil || data == nil {
		return err
	}
	if err := copyAll(t, data, size); err != nil {
		return err
	}
	return t.pad(tarBlock)
}

// extended adds an entry with facts about the next one or about all.
func (t *tarWriter) extended(name string, kind byte, text string) error {
	if err := t.header("", name, 0o666, int64(len(text)), kind, ""); err != nil {
		return err
	}
	if _, err := io.WriteString(t, text); err != nil {
		return err
	}
	return t.pad(tarBlock)
}

// header writes the block before an entry.
func (t *tarWriter) header(before, name string, mode, size int64, kind byte, link string) error {
	var b [tarBlock]byte
	octal := func(at, n int, v int64) { copy(b[at:at+n], fmt.Sprintf("%0*o\x00", n-1, v)) }
	copy(b[0:100], name)
	octal(100, 8, mode)
	octal(108, 8, 0)
	octal(116, 8, 0)
	octal(124, 12, size)
	octal(136, 12, max(0, t.when))
	b[156] = kind
	copy(b[157:257], link)
	copy(b[257:], "ustar\x0000root")
	copy(b[297:], "root")
	octal(329, 8, 0)
	octal(337, 8, 0)
	copy(b[345:500], before)
	copy(b[148:156], "        ")
	sum := int64(0)
	for _, c := range b {
		sum += int64(c)
	}
	octal(148, 8, sum)
	_, err := t.Write(b[:])
	return err
}

func (t *tarWriter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	t.n += int64(n)
	return n, err
}

// pad fills the archive up to a multiple of n.
func (t *tarWriter) pad(n int64) error {
	if rest := t.n % n; rest > 0 {
		_, err := t.Write(make([]byte, n-rest))
		return err
	}
	return nil
}

// close writes two empty blocks, and fills the last record.
func (t *tarWriter) close() error {
	if _, err := t.Write(make([]byte, 2*tarBlock)); err != nil {
		return err
	}
	return t.pad(tarRecord)
}

// splitTarName splits a name for the two fields of a header, or returns ""
// when it does not fit.
func splitTarName(name string) (before, rest string) {
	end := min(len(name)-1, 155)
	if strings.HasSuffix(name, "/") {
		end = min(end, len(name)-2)
	}
	if i := strings.LastIndexByte(name[:end+1], '/'); i > 0 && len(name)-i-1 <= 100 {
		return name[:i], name[i+1:]
	}
	return "", name
}

// paxRecord returns a line of an extended header, which starts with its own
// length.
func paxRecord(key, value string) string {
	rest := " " + key + "=" + value + "\n"
	n := len(rest)
	for len(strconv.Itoa(n))+len(rest) != n {
		n = len(strconv.Itoa(n)) + len(rest)
	}
	return strconv.Itoa(n) + rest
}
