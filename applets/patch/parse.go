package patch

import (
	"bytes"
	"strconv"
	"strings"
	"time"
)

// format is the format of a diff.
type format int

// The kinds of format. anyFormat is for a patch whose format no option names.
const (
	anyFormat format = iota
	unified
	contextual
	normal
)

// input holds the lines of a patch, each with its newline, and reads them
// in order.
type input struct {
	lines [][]byte
	// pos is the index of the next line to read.
	pos int
	// stripCR is true while the applet removes the CR before each LF from
	// the hunks of a file.
	stripCR bool
	// uncounted is the number of lines "\ No newline at end of file" that
	// follow a line of a hunk. GNU patch does not count them in the numbers
	// of its messages.
	uncounted int
	// short is true when the patch ends in a line without a newline, which
	// GNU patch does not read, until a hunk says so. bare is true when that
	// line starts with "\", which marks a missing newline in a file.
	short, bare bool
}

// splitLines returns the lines of data, each with its newline. The last line
// has none when data does not end in a newline.
func splitLines(data []byte) [][]byte {
	var out [][]byte
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return append(out, data)
		}
		out = append(out, data[:i+1])
		data = data[i+1:]
	}
	return out
}

// newInput splits the patch data into lines.
func newInput(data []byte) *input {
	in := &input{lines: splitLines(data)}
	if n := len(in.lines); n > 0 && in.lines[n-1][len(in.lines[n-1])-1] != '\n' {
		in.bare = in.lines[n-1][0] == '\\'
		in.lines, in.short = in.lines[:n-1], true
	}
	return in
}

// ends returns the message of a patch that ends in a line without a newline,
// when the applet reached that line and no hunk says so. It returns ""
// otherwise. GNU patch says so each time that it reaches the line.
func (in *input) ends() string {
	if !in.short || in.pos < len(in.lines) {
		return ""
	}
	return "patch unexpectedly ends in middle of line\n"
}

// line returns the line i, without the CR before its LF when in.stripCR is
// true.
func (in *input) line(i int) []byte {
	l := in.lines[i]
	if in.stripCR && bytes.HasSuffix(l, []byte("\r\n")) {
		return append(l[:len(l)-2:len(l)-2], '\n')
	}
	return l
}

// lineNo returns the number of the line that the applet read last, as GNU
// patch counts it.
func (in *input) lineNo() int { return in.pos - in.uncounted }

// next returns the next line of the hunk h, and false at the end of the
// patch. It skips a line that starts with "#", which is a comment.
func (in *input) next(h *hunk) ([]byte, bool) {
	for in.pos < len(in.lines) {
		l := in.line(in.pos)
		in.pos++
		if l[0] != '#' {
			return l, true
		}
	}
	if s := in.ends(); s != "" {
		h.notes = append(h.notes, s)
		in.short = false
	}
	return nil, false
}

// noNewline reports whether the next line is "\ No newline at end of file",
// and reads it.
func (in *input) noNewline() bool {
	if in.pos == len(in.lines) && in.short && in.bare {
		in.short = false
		return true
	}
	if in.pos >= len(in.lines) || in.lines[in.pos][0] != '\\' {
		return false
	}
	in.pos++
	in.uncounted++
	return true
}

// fileName is a name of a file in the lines before the hunks.
type fileName struct {
	// name is the name without the parts that -p removes, or /dev/null. It
	// is "" when the patch gives no name with enough parts. rest is what
	// follows the name on its line, with the newline.
	name, rest string
	// null is true for /dev/null, or a time of the epoch, which diff -N
	// writes for a file that is missing.
	null bool
}

// header is what the lines before the hunks of a file say.
type header struct {
	format   format
	old, new fileName
	// index is the name in a line "Index:" without the parts that -p
	// removes, or "".
	index string
	// lead holds the lines before the hunks, from the end of the last file
	// on, and hunkLine is the number of the line of the first hunk.
	lead     [][]byte
	hunkLine int
	// mode is the mode of "new file mode" of git, or 0.
	mode uint32
}

// unsupported is a fatal error of a patch in a format that the applet does
// not read.
func unsupported(what string) string {
	return "this patch does not read " + what
}

// nextHeader finds the next file of the patch, in the format want or in any
// format. named is true when the command line names the file to patch, so
// that the patch needs no name. nextHeader returns nil at the end of the
// patch, and the text of a fatal error for a format that the applet does not
// read. It decides for each file whether the CR before each LF goes.
func (in *input) nextHeader(want format, named bool, strip func(string) string) (*header, string) {
	in.stripCR = false
	start := in.pos
	// stars holds the old name of a context diff in "*** " and the new name
	// of a unified diff in "+++ ". dashes holds the other name in "--- ".
	var stars, dashes fileName
	index := ""
	var mode uint32
	cr, ed := false, false
	found := func(f format, first int) *header {
		in.stripCR = cr
		h := &header{format: f, mode: mode, old: stars, new: dashes, index: index}
		h.lead, h.hunkLine = in.lines[start:first], first+1-in.uncounted
		if f == unified {
			h.old, h.new = h.new, h.old
		}
		if cr {
			h.old.rest = strings.TrimSuffix(h.old.rest, "\r\n") + "\n"
			h.new.rest = strings.TrimSuffix(h.new.rest, "\r\n") + "\n"
		}
		in.pos = first
		return h
	}
	// A patch needs a name, or the command line gives the name or the format.
	hasName := named || want != anyFormat
	for i := in.pos; i < len(in.lines); i++ {
		l := in.lines[i]
		switch {
		case hasName && want.allows(contextual) && i > start && isStars(in.lines[i-1]) && bytes.HasPrefix(l, []byte("*** ")):
			cr = bytes.HasSuffix(l, []byte("\r\n"))
			return found(contextual, i-1), ""
		case bytes.HasPrefix(l, []byte("*** ")):
			hasName = true
			stars.read(l[4:], strip)
		case bytes.HasPrefix(l, []byte("+++ ")):
			hasName = true
			stars.read(l[4:], strip)
			cr = bytes.HasSuffix(l, []byte("\r\n"))
		case bytes.HasPrefix(l, []byte("--- ")):
			hasName = true
			dashes.read(l[4:], strip)
			cr = bytes.HasSuffix(l, []byte("\r\n"))
		case bytes.HasPrefix(l, []byte("Index:")):
			hasName = true
			if n := strip(indexName(l)); n != "" {
				index = n
			}
			cr = bytes.HasSuffix(l, []byte("\r\n"))
		case hasName && want.allows(unified) && bytes.HasPrefix(l, []byte("@@ -")):
			return found(unified, i), ""
		case hasName && want.allows(normal) && isCommand(l, "acd", true) && i+1 < len(in.lines) &&
			(bytes.HasPrefix(in.lines[i+1], []byte("< ")) || bytes.HasPrefix(in.lines[i+1], []byte("> "))):
			cr = bytes.HasSuffix(l, []byte("\r\n"))
			return found(normal, i), ""
		case want == anyFormat && isCommand(l, "acdi", false):
			ed = true
		case hasName && ed && string(l) == ".\n":
			return nil, edScript
		case bytes.HasPrefix(l, []byte("diff --git ")):
			mode = 0
		case bytes.HasPrefix(l, []byte("new file mode ")):
			if n, err := strconv.ParseUint(strings.TrimSpace(string(l[14:])), 8, 32); err == nil {
				if n&0o170000 != 0o100000 {
					return nil, unsupported("an extended header of git: " + strings.TrimRight(string(l), "\r\n"))
				}
				mode = uint32(n)
			}
		case gitHeader(l):
			return nil, unsupported("an extended header of git: " + strings.TrimRight(string(l), "\r\n"))
		}
	}
	in.pos = len(in.lines)
	if ed && hasName {
		return nil, edScript
	}
	return nil, ""
}

// edScript is the fatal error of an ed script. GNU patch gives the script to
// ed, which can run any command. The applet never does this.
const edScript = "this patch does not run ed scripts"

// allows reports whether a patch in the format got can apply when the
// command line asks for the format f.
func (f format) allows(got format) bool {
	return f == anyFormat || f == got
}

// isStars reports whether l is the line of stars before a hunk of a context
// diff.
func isStars(l []byte) bool {
	return bytes.HasPrefix(l, []byte("********"))
}

// read reads the name in s, which follows "*** ", "+++ " or "--- ". A name with
// too few parts for strip, and /dev/null, do not replace a name that an earlier
// line gave.
func (n *fileName) read(s []byte, strip func(string) string) {
	name, rest := parseName(s)
	null := isNull(name, rest)
	if name != devNull {
		if name = strip(name); name == "" {
			return
		}
	} else if n.name != "" {
		return
	}
	*n = fileName{name: name, rest: rest, null: null}
}

// indexName returns the name in the line l, which starts with "Index:". As in
// GNU patch, a name with a CR after it is no name.
func indexName(l []byte) string {
	l = bytes.TrimLeft(l[len("Index:"):], " \t")
	if len(l) > 0 && l[0] == '"' {
		if name, _, ok := unquote(l); ok {
			return name
		}
	}
	if bytes.HasSuffix(l, []byte("\r\n")) {
		return ""
	}
	return string(bytes.TrimSuffix(l, []byte("\n")))
}

// isCommand reports whether l is a command of a normal diff or of an ed
// script: a line or a range of lines, one of the letters letters and, with
// after, a line or a range again, such as "3,4c5".
func isCommand(l []byte, letters string, after bool) bool {
	s := strings.TrimRight(string(l), "\r\n")
	i := 0
	digits := func() bool {
		j := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > j
	}
	lines := func() bool {
		if !digits() {
			return false
		}
		if i < len(s) && s[i] == ',' {
			i++
			return digits()
		}
		return true
	}
	if !lines() || i >= len(s) || !strings.ContainsRune(letters, rune(s[i])) {
		return false
	}
	i++
	return (!after || lines()) && i == len(s)
}

// gitHeader reports whether l is a line of an extended header of git that
// the applet does not read, such as a rename or a binary file.
func gitHeader(l []byte) bool {
	for _, p := range []string{
		"rename from ", "rename to ", "copy from ", "copy to ", "old mode ", "new mode ",
		"GIT binary patch", "Binary files ",
	} {
		if bytes.HasPrefix(l, []byte(p)) {
			return true
		}
	}
	return false
}

// parseName returns the name at the start of s, the rest of a line after
// "--- " or "+++ ", and what follows it. A name in double quotes holds the
// escapes of C. Otherwise the name ends at a tab when the line holds one,
// and at a space when it does not.
func parseName(s []byte) (string, string) {
	s = bytes.TrimLeft(s, " \t")
	if len(s) > 0 && s[0] == '"' {
		if name, n, ok := unquote(s); ok {
			return name, string(s[n:])
		}
	}
	end := bytes.IndexByte(s, '\t')
	if end < 0 {
		end = bytes.IndexAny(s, " \r\n")
	}
	if end < 0 {
		end = len(s)
	}
	return string(s[:end]), string(s[end:])
}

// unquote reads the name in double quotes at the start of s. It returns
// the name, the length of the quoted text, and false when the quote does
// not end.
func unquote(s []byte) (string, int, bool) {
	var b []byte
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return string(b), i + 1, true
		case c == '\n':
			return "", 0, false
		case c != '\\' || i+1 == len(s):
			b = append(b, c)
			continue
		}
		i++
		c = s[i]
		switch c {
		case 'a':
			b = append(b, '\a')
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'n':
			b = append(b, '\n')
		case 'r':
			b = append(b, '\r')
		case 't':
			b = append(b, '\t')
		case 'v':
			b = append(b, '\v')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			n := 0
			for k := 0; k < 3 && i < len(s) && s[i] >= '0' && s[i] <= '7'; k++ {
				n = n*8 + int(s[i]-'0')
				i++
			}
			i--
			b = append(b, byte(n))
		default:
			b = append(b, c)
		}
	}
	return "", 0, false
}

// epochLayouts are the forms of a time in a header, as diff writes them in
// a unified diff and in a context diff, and as other programs write them.
var epochLayouts = []string{
	"2006-01-02 15:04:05.999999999 -0700", "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05Z07:00", "2006-01-02",
	"Mon Jan _2 15:04:05 2006", "Mon Jan _2 15:04:05 MST 2006", "Mon Jan _2 15:04:05 2006 -0700",
	time.RFC1123, time.RFC1123Z,
}

// isNull reports whether the name name with the rest rest of its line stands
// for a missing file: /dev/null, or any name with a time of the epoch, as
// diff -N writes it. The time can be a local time without its zone. So each
// time between 25 hours before the epoch and 26 hours after it counts.
func isNull(name, rest string) bool {
	if name == devNull {
		return true
	}
	s := strings.Trim(rest, " \t\r\n")
	if s == "" {
		return false
	}
	for _, layout := range epochLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix() > -25*3600 && t.Unix() < 26*3600
		}
	}
	return false
}
