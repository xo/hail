//go:build !tinygo && !js && !wasip1

package git

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/xo/ox"
)

// maxName is the most bytes of a line that cat-file --batch reads.
const maxName = 1 << 20

// batchFormat is the format of cat-file --batch without one.
const batchFormat = "%(objectname) %(objecttype) %(objectsize)"

// catFile is the command cat-file. go-git has none, and the maintainer
// accepted this one (D124). go build reads a file of a commit with it.
func (g *git) catFile(args []string) error {
	var kind, size, exists, pretty, batch, batchCheck, buffer bool
	var format, checkFormat string
	ops, after, _, err := g.options("cat-file", "print an object, or a fact of it", "[TYPE] OBJECT", args, ox.Flags().
		Bool("type", "print the type of the object", ox.Short("t"), ox.ShortOnly(), ox.Bind(&kind)).
		Bool("size", "print the size of the object", ox.Short("s"), ox.ShortOnly(), ox.Bind(&size)).
		Bool("exists", "end with the status 0 when the object exists", ox.Short("e"), ox.ShortOnly(), ox.Bind(&exists)).
		Bool("pretty", "print the object as text", ox.Short("p"), ox.ShortOnly(), ox.Bind(&pretty)).
		String("batch", "print each object that the standard input names", ox.Spec("FORMAT"), ox.NoArg(true, batchFormat), ox.OptionalValue("FORMAT"), ox.BindSet(&format, &batch)).
		String("batch-check", "print the name, the type and the size of each object that the standard input names", ox.Spec("FORMAT"), ox.NoArg(true, batchFormat), ox.OptionalValue("FORMAT"), ox.BindSet(&checkFormat, &batchCheck)).
		Bool("buffer", "with --batch, do not write after each object", ox.Bind(&buffer)))
	if err != nil {
		return err
	}
	ops = append(ops, after...)
	want := 1
	switch n := countTrue(kind, size, exists, pretty, batch, batchCheck); {
	case n > 1:
		return usagef("use only one of -t, -s, -e, -p, --batch and --batch-check")
	case batch || batchCheck:
		want = 0
	case n == 0:
		want = 2
	}
	if len(ops) != want {
		return usagef("wrong number of arguments. cat-file takes TYPE OBJECT, an option and OBJECT, or --batch")
	}
	r, err := g.open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	if want == 0 {
		return g.catBatch(r, format+checkFormat, batch, buffer)
	}
	rev := ops[want-1]
	h, err := r.objectOf(rev)
	if err != nil {
		return err
	}
	typ, err := r.typeOf(h)
	switch {
	case errors.Is(err, plumbing.ErrObjectNotFound) && exists:
		return &stop{status: 1}
	case errors.Is(err, plumbing.ErrObjectNotFound):
		return fatalf("the repository does not have the object %s", h)
	case err != nil:
		return err
	}
	switch {
	case exists:
		return nil
	case kind:
		fmt.Fprintln(g.out, typ)
		return nil
	case size:
		n, err := r.Storer.EncodedObjectSize(h)
		if err != nil {
			return err
		}
		fmt.Fprintln(g.out, n)
		return nil
	case pretty && typ == plumbing.TreeObject:
		return g.catTree(r, h)
	case !pretty:
		switch ops[0] {
		case "blob", "tree", "commit", "tag":
		default:
			return fatalf(`invalid object type "%s"`, ops[0])
		}
		if h, err = r.follow(h, ops[0], rev); err != nil {
			return err
		}
	}
	return r.copyObject(g.out, h)
}

// catTree writes the entries of the tree h, as cat-file -p does.
func (g *git) catTree(r *repo, h plumbing.Hash) error {
	t, err := r.TreeObject(h)
	if err != nil {
		return err
	}
	for _, e := range t.Entries {
		kind := "blob"
		switch e.Mode {
		case filemode.Dir:
			kind = "tree"
		case filemode.Submodule:
			kind = "commit"
		}
		fmt.Fprintf(g.out, "%06o %s %s\t%s\n", uint32(e.Mode), kind, e.Hash, g.quotePath(r, e.Name))
	}
	return nil
}

// catBatch answers each line of the standard input. An answer leaves before
// the next line is read, because a script can wait for it, unless buffer is
// true.
func (g *git) catBatch(r *repo, format string, content, buffer bool) error {
	parts, err := splitFormat(format, func(s string) (string, int) {
		if s[0] == '%' {
			return "%", 1
		}
		return "%", 0
	})
	if err != nil {
		return err
	}
	rest := false
	for _, p := range parts {
		switch p.field {
		case "", "objectname", "objecttype", "objectsize":
		case "rest":
			rest = true
		default:
			return fatalf("git of hail has no '%%(%s)' in the format of cat-file", p.field)
		}
	}
	heads := &headers{}
	if st, ok := r.Storer.(*packStore); ok {
		heads = st.newHeaders()
		defer heads.close()
	}
	in := bufio.NewScanner(g.inv.Stdin)
	in.Buffer(nil, maxName)
	for in.Scan() {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		name, more := in.Text(), ""
		if i := strings.IndexAny(name, " \t"); rest && i >= 0 {
			name, more = name[:i], strings.TrimLeft(name[i:], " \t")
		}
		if err := g.catOne(r, heads, name, more, parts, content); err != nil {
			return err
		}
		if buffer {
			continue
		}
		if err := g.out.Flush(); err != nil {
			return err
		}
	}
	if err := in.Err(); err != nil {
		return fatalf("cannot read the standard input: %s", errText(err))
	}
	return nil
}

// catOne writes the answer for the object name of catBatch.
func (g *git) catOne(r *repo, heads *headers, name, rest string, parts []formatPart, content bool) error {
	h, mode, err := r.entryOf(name)
	var s *stop
	var twice ambiguousError
	switch {
	case errors.As(err, &twice):
		fmt.Fprintf(g.out, "%s ambiguous\n", name)
		return nil
	case errors.As(err, &s), errors.Is(err, plumbing.ErrObjectNotFound):
		fmt.Fprintf(g.out, "%s missing\n", name)
		return nil
	case err != nil:
		return err
	}
	kind, size, in, ok := heads.find(h)
	var data []byte
	if ok && content && size <= maxWhole {
		// the reader of headers checks no content. When the name does not
		// fit, go-git reads the object again and says what is wrong
		if data, err = heads.content(in); err != nil || int64(len(data)) != size || !isObject(h, kind, data) {
			ok, data = false, nil
		}
	}
	if !ok {
		kind, err = r.typeOf(h)
		if err == nil {
			size, err = r.Storer.EncodedObjectSize(h)
		}
		switch {
		case errors.Is(err, plumbing.ErrObjectNotFound) && mode == filemode.Submodule:
			fmt.Fprintf(g.out, "%s submodule\n", h)
			return nil
		case errors.Is(err, plumbing.ErrObjectNotFound):
			fmt.Fprintf(g.out, "%s missing\n", name)
			return nil
		case err != nil:
			return err
		}
	}
	for _, p := range parts {
		switch p.field {
		case "objectname":
			g.out.WriteString(h.String())
		case "objecttype":
			g.out.WriteString(kind.String())
		case "objectsize":
			g.out.WriteString(strconv.FormatInt(size, 10))
		case "rest":
			g.out.WriteString(rest)
		default:
			g.out.WriteString(p.text)
		}
	}
	g.out.WriteString("\n")
	if !content {
		return nil
	}
	if ok && data != nil {
		g.out.Write(data)
		g.out.WriteString("\n")
		return nil
	}
	if err := r.copyObject(g.out, h); err != nil {
		return err
	}
	g.out.WriteString("\n")
	return nil
}

// formatPart is a part of a format: a text, or the name of a field.
type formatPart struct{ text, field string }

// splitFormat returns the parts of the format f. escape gives the text of
// what comes after a "%", and how many bytes of it the text stands for.
func splitFormat(f string, escape func(string) (string, int)) ([]formatPart, error) {
	var parts []formatPart
	for {
		i := strings.IndexByte(f, '%')
		if i < 0 || i == len(f)-1 {
			return append(parts, formatPart{text: f}), nil
		}
		parts = append(parts, formatPart{text: f[:i]})
		f = f[i+1:]
		if rest, ok := strings.CutPrefix(f, "("); ok {
			name, after, ok := strings.Cut(rest, ")")
			if !ok {
				return nil, fatalf("bad format: '%%%s' has no ')' at its end", f)
			}
			if name == "" {
				return nil, fatalf("bad format: '%%()' names no field")
			}
			parts = append(parts, formatPart{field: name})
			f = after
			continue
		}
		text, n := escape(f)
		parts = append(parts, formatPart{text: text})
		f = f[n:]
	}
}

// typeOf returns the type of the object h, without its content.
func (r *repo) typeOf(h plumbing.Hash) (plumbing.ObjectType, error) {
	if st, ok := r.Storer.(*packStore); ok {
		return st.EncodedObjectType(h)
	}
	o, err := r.Storer.EncodedObject(plumbing.AnyObject, h)
	if err != nil {
		return plumbing.InvalidObject, err
	}
	return o.Type(), nil
}

// copyObject writes the content of the object h to w.
func (r *repo) copyObject(w io.Writer, h plumbing.Hash) error {
	o, err := r.Storer.EncodedObject(plumbing.AnyObject, h)
	if err != nil {
		return err
	}
	rd, err := o.Reader()
	if err != nil {
		return err
	}
	sum, err := newSum(h, o.Type(), o.Size())
	if err != nil {
		return errors.Join(err, rd.Close())
	}
	_, err = io.Copy(io.MultiWriter(w, sum), rd)
	if err := errors.Join(err, rd.Close()); err != nil {
		return err
	}
	if !bytes.Equal(sum.Sum(nil), h.Bytes()) {
		return fatalf("the object %s is damaged", h)
	}
	return nil
}

// newSum returns a hash that gives the name of an object of this type and
// size, with as many bytes as the name h.
func newSum(h plumbing.Hash, kind plumbing.ObjectType, size int64) (hash.Hash, error) {
	sum := sha1.New()
	if h.Size() == sha256.Size {
		sum = sha256.New()
	}
	_, err := fmt.Fprintf(sum, "%s %d\x00", kind, size)
	return sum, err
}

// isObject reports whether data is the content of the object h.
func isObject(h plumbing.Hash, kind plumbing.ObjectType, data []byte) bool {
	sum, err := newSum(h, kind, int64(len(data)))
	if err != nil {
		return false
	}
	_, _ = sum.Write(data)
	return bytes.Equal(sum.Sum(nil), h.Bytes())
}
