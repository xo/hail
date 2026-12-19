// Package look is the applet look, which follows look of util-linux (D47,
// D51). It finds the lines of a sorted file that start with a string, with
// a binary search, as the look of 4.4BSD does. Without a file it reads the
// file that WORDLIST names, or /usr/share/dict/words, and then compares
// only letters, digits and blanks, and ignores case. It reads every file
// through the file system of the invocation.
package look

import (
	"bufio"
	"context"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Look is the applet look.
var Look = &applet.Command{Name: "look", Run: run}

// The dictionaries of look.
const (
	words = "/usr/share/dict/words"
	web2  = "/usr/share/dict/web2"
)

// run runs look.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var alt, dict, fold bool
	var term string
	termSet := false
	args, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:       "show the lines of a sorted file that start with a string",
		Operands:    "STRING [FILE]",
		LongOptions: []string{"alternative", "alphanum", "ignore-case", "terminate", "version", "help"},
		Flags: ox.Flags().
			Hook("alternative", "use the dictionary "+web2, func(*ox.Context) { alt = true }, ox.Short("a")).
			Hook("alphanum", "compare only blanks, letters and digits", func(*ox.Context) { dict = true }, ox.Short("d")).
			Hook("ignore-case", "ignore the case of letters", func(*ox.Context) { fold = true }, ox.Short("f")).
			Var("terminate", "end the string after the first CHAR in it", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				term, termSet = s, true
				return nil
			}), ox.Short("t"), ox.Spec("CHAR")),
	})
	if !ok {
		return res
	}
	if len(args) < 1 || len(args) > 2 {
		return ulopt.Usage(inv, "bad usage")
	}
	key := args[0]
	var file string
	switch {
	case len(args) == 2:
		file = args[1]
	case alt:
		file = web2
	default:
		file = words
		// look takes WORDLIST when it can read the file.
		if w, ok := inv.Env.Lookup("WORDLIST"); ok && readable(inv, w) {
			file = w
		}
	}
	if len(args) == 1 {
		dict, fold = true, true
	}
	if termSet && term != "" {
		if i := strings.IndexByte(key, term[0]); i >= 0 {
			key = key[:i+1]
		}
	}
	if dict {
		key = keep(key)
	}
	data, err := readFile(inv, file)
	if err != nil {
		inv.Errorf("%s: %s", file, applet.ErrorText(err))
		return applet.Exit(1)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	l := &looker{key: key, dict: dict, fold: fold, buf: data}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	found := l.look(out)
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if !found {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// readable reports whether the user can read the file p, as access(2)
// with R_OK says.
func readable(inv *applet.Invocation, p string) bool {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return false
	}
	return vfs.Access(fsys, name, vfs.AccessRead) == nil
}

// readFile reads the file p whole. It fails as mmap(2) fails in look of
// util-linux: with ENODEV for a directory, and with EINVAL for a file of
// no bytes.
func readFile(inv *applet.Invocation, p string) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	switch {
	case err != nil:
		return nil, err
	case fi.IsDir():
		return nil, syscall.ENODEV
	case fi.Size() == 0:
		return nil, syscall.EINVAL
	}
	data, err := io.ReadAll(io.LimitReader(f, fi.Size()))
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: p, Err: err}
	}
	return data, nil
}

// alnum reports whether the byte c is a letter or a digit of ASCII, as
// isalnum says in the C locale and in a locale of UTF-8.
func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// kept reports whether -d keeps the byte c in a comparison.
func kept(c byte) bool {
	return alnum(c) || c == ' ' || c == '\t'
}

// keep returns s with only the bytes that -d compares.
func keep(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if kept(s[i]) {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// lower returns the byte c in lower case, for ASCII only, as tolower says
// in the C locale and in a locale of UTF-8.
func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// The results of a comparison of the key with a line.
const (
	equal  = iota // the line starts with the key
	before        // the line sorts before the key
	after         // the line sorts after the key
)

// looker searches buf for the lines that start with key.
type looker struct {
	key        string
	dict, fold bool
	buf        []byte
	cmp        []byte
}

// compare compares the key with the line at p. It takes as many bytes of
// the line as the key has, after -d drops the bytes that it does not
// compare, and compares them as strncmp, or strncasecmp for -f, does: a
// NUL byte ends either string.
func (l *looker) compare(p int) int {
	l.cmp = l.cmp[:0]
	for n := len(l.key); p < len(l.buf) && l.buf[p] != '\n' && n > 0; p++ {
		if c := l.buf[p]; !l.dict || kept(c) {
			l.cmp = append(l.cmp, c)
			n--
		}
	}
	for i := range len(l.key) {
		a := l.key[i]
		var b byte
		if i < len(l.cmp) {
			b = l.cmp[i]
		}
		if l.fold {
			a, b = lower(a), lower(b)
		}
		switch {
		case a > b:
			return before
		case a < b:
			return after
		case b == 0:
			return equal
		}
	}
	return equal
}

// skip returns the position after the newline at or after p, or end.
func (l *looker) skip(p, end int) int {
	for p < end {
		p++
		if l.buf[p-1] == '\n' {
			break
		}
	}
	return p
}

// look writes the lines that start with the key to out, and reports
// whether it found one.
func (l *looker) look(out *bufio.Writer) bool {
	front, back := 0, len(l.buf)
	// The binary search finds a line before the first match, or the first
	// line.
	p := l.skip(front+(back-front)/2, back)
	for p < back && back > front {
		if l.compare(p) == before {
			front = p
		} else {
			back = p
		}
		p = l.skip(front+(back-front)/2, back)
	}
	back = len(l.buf)
	for ; front < back; front = l.skip(front, back) {
		switch l.compare(front) {
		case equal:
			l.print(out, front)
			return true
		case after:
			return false
		}
	}
	return false
}

// print writes the lines from p that start with the key.
func (l *looker) print(out *bufio.Writer, p int) {
	for p < len(l.buf) && l.compare(p) == equal {
		end := l.skip(p, len(l.buf))
		_, _ = out.Write(l.buf[p:end])
		p = end
	}
}
