package sshconf

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/xo/hail/applet"
)

// The bounds of the configuration. They come before any allocation, so that
// a file such as /dev/zero cannot fill the memory of the shell.
const (
	// MaxFile is the largest file of a configuration, in bytes.
	MaxFile = 4 << 20
	// MaxDepth is the deepest Include, as in OpenSSH.
	MaxDepth = 16
	// MaxIncludes is the largest number of files that the lines Include of
	// one configuration read. Without it, a file that includes itself
	// twice makes the read almost endless within MaxDepth.
	MaxIncludes = 1024
)

// ErrQuotes is the error of a line whose quotes do not match.
var ErrQuotes = errors.New("invalid quotes")

// ErrTooLarge is the error of a file that is larger than its bound.
var ErrTooLarge = errors.New("the file is too large")

// Line is one line of a configuration file that holds a keyword.
type Line struct {
	// File and Num say where the line is, for a message.
	File string
	Num  int
	// Keyword is the keyword as the line gives it.
	Keyword string
	// Raw is the rest of the line, for a keyword whose value is a command.
	Raw string
	// Args holds the words of the rest of the line. A comment ends them.
	Args []string
	// Err is ErrQuotes when the quotes of the words do not match.
	Err error
}

// Key returns the keyword in lower case.
func (l *Line) Key() string {
	return strings.ToLower(l.Keyword)
}

// isSpace reports whether c separates the words of a line.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t'
}

// ParseLine reads the line text. ok is false for a line with no keyword: an
// empty line or a comment.
func ParseLine(text string) (l Line, ok bool) {
	text = strings.TrimRight(text, " \t\r\n\f")
	text = strings.TrimLeft(text, " \t\r")
	if text == "" || text[0] == '#' {
		return Line{}, false
	}
	var rest string
	if text[0] == '"' {
		// A keyword can stand in quotes.
		i := strings.IndexByte(text[1:], '"')
		if i < 0 {
			return Line{Keyword: text[1:], Err: ErrQuotes}, true
		}
		l.Keyword, rest = text[1:1+i], text[i+2:]
	} else {
		i := strings.IndexAny(text, " \t=")
		if i < 0 {
			i = len(text)
		}
		l.Keyword, rest = text[:i], text[i:]
	}
	rest = strings.TrimLeft(rest, " \t")
	if after, found := strings.CutPrefix(rest, "="); found {
		rest = strings.TrimLeft(after, " \t")
	}
	if l.Keyword == "" {
		return Line{}, false
	}
	l.Raw = rest
	l.Args, l.Err = Words(rest, true)
	return l, true
}

// Words splits text in words, as OpenSSH does. Single and double quotes
// hold blanks, and a backslash keeps a quote, a backslash or a blank. With
// comments, a word that starts with '#' ends the words.
func Words(text string, comments bool) ([]string, error) {
	var words []string
	for i := 0; i < len(text); i++ {
		if isSpace(text[i]) {
			continue
		}
		if comments && text[i] == '#' {
			break
		}
		var b strings.Builder
		var quote byte
	word:
		for ; i < len(text); i++ {
			c := text[i]
			switch {
			case c == '\\' && i+1 < len(text) && (text[i+1] == '\'' || text[i+1] == '"' || text[i+1] == '\\' || quote == 0 && text[i+1] == ' '):
				i++
				b.WriteByte(text[i])
			case quote == 0 && isSpace(c):
				break word
			case quote == 0 && (c == '"' || c == '\''):
				quote = c
			case quote != 0 && c == quote:
				quote = 0
			default:
				b.WriteByte(c)
			}
		}
		if quote != 0 {
			return nil, ErrQuotes
		}
		words = append(words, b.String())
	}
	return words, nil
}

// Lines returns the lines of data that hold a keyword. file names the file
// in them.
func Lines(file string, data []byte) []Line {
	var lines []Line
	num := 0
	for text := range strings.SplitSeq(string(data), "\n") {
		num++
		l, ok := ParseLine(text)
		if !ok {
			continue
		}
		l.File, l.Num = file, num
		lines = append(lines, l)
	}
	return lines
}

// ReadFile returns the content of the file at the path p, which must not be
// larger than limit.
func ReadFile(inv *applet.Invocation, p string, limit int64) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadAll(f, p, limit)
}

// ReadAll reads the open file f of the path p, up to limit bytes.
func ReadAll(f io.Reader, p string, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &fs.PathError{Op: "read", Path: p, Err: ErrTooLarge}
	}
	return data, nil
}

// Glob returns the files that the pattern pattern of an Include names, in
// the order of their names. A relative pattern is relative to dir.
func Glob(inv *applet.Invocation, dir, pattern string) ([]string, error) {
	if !strings.HasPrefix(pattern, "/") {
		pattern = dir + "/" + pattern
	}
	pattern = path.Clean(pattern)
	if !strings.ContainsAny(pattern, `*?[\`) {
		return []string{pattern}, nil
	}
	fsys, name, err := inv.Resolve(pattern)
	if err != nil {
		return nil, err
	}
	names, err := fs.Glob(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("reading the pattern %q: %w", pattern, err)
	}
	if len(names) > MaxIncludes {
		return nil, fmt.Errorf("the pattern %q names more than %d files", pattern, MaxIncludes)
	}
	prefix := strings.TrimSuffix(pattern, name)
	for i := range names {
		names[i] = prefix + names[i]
	}
	sort.Strings(names)
	return names, nil
}
