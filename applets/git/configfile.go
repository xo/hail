//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// The statuses of config, as its manual gives them.
const (
	statusNoSection = 2
	statusNoMatch   = 5
	statusNoLock    = 255
)

// The kinds of a mark.
const (
	markHeader  = '['
	markEntry   = '='
	markComment = '#'
)

// mark is one part of the text of a file of the configuration: the header
// of a section, a setting or a comment.
type mark struct {
	kind byte
	// from and to are the ends of the part, without the blanks around it.
	from, to int
	// name is the name of the section, or of the setting with its section,
	// with the parts that have no case in lower case.
	name string
	// value is where the value of a setting starts, or -1 when the setting
	// has no "=".
	value int
}

// errSyntax is the error of a text that is not a configuration.
var errSyntax = errors.New("bad config line")

// scanConfig returns the parts of the text b. It reads the syntax that the
// manual of git config gives.
func scanConfig(b []byte) ([]mark, error) {
	var marks []mark
	section := ""
	i := 0
	if bytes.HasPrefix(b, []byte("\xef\xbb\xbf")) {
		i = 3
	}
	for i < len(b) {
		m := mark{from: i, value: -1}
		switch c := b[i]; {
		case isBlank(c) || c == '\n':
			i++
			continue
		case c == '#' || c == ';':
			m.kind, i = markComment, endOfLine(b, i)
		case c == '[':
			var err error
			if section, i, err = scanHeader(b, i+1); err != nil {
				return nil, fmt.Errorf("%w %d", err, bytes.Count(b[:m.from], []byte("\n"))+1)
			}
			m.kind, m.name = markHeader, section
		case isLetter(c) && section != "":
			for i < len(b) && isKeyByte(b[i]) {
				i++
			}
			m.kind, m.name = markEntry, section+"."+strings.ToLower(string(b[m.from:i]))
			m.to = i
			for i < len(b) && isBlank(b[i]) {
				i++
			}
			if i == len(b) || b[i] == '\n' {
				marks = append(marks, m)
				continue
			}
			ok := b[i] == '='
			if ok {
				m.value, i, ok = scanValue(b, i+1)
			}
			if !ok {
				return nil, fmt.Errorf("%w %d", errSyntax, bytes.Count(b[:m.from], []byte("\n"))+1)
			}
		default:
			return nil, fmt.Errorf("%w %d", errSyntax, bytes.Count(b[:i], []byte("\n"))+1)
		}
		m.to = i
		marks = append(marks, m)
	}
	return marks, nil
}

func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\v' || c == '\f' }

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isKeyByte(c byte) bool { return isLetter(c) || c >= '0' && c <= '9' || c == '-' }

// endOfLine returns the end of the line of b that i is in, before its
// newline.
func endOfLine(b []byte, i int) int {
	if n := bytes.IndexByte(b[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(b)
}

// lineStart returns the start of the line of b that i is in.
func lineStart(b []byte, i int) int { return bytes.LastIndexByte(b[:i], '\n') + 1 }

// nextLine returns the start of the line after the one that i is in.
func nextLine(b []byte, i int) int { return min(endOfLine(b, i)+1, len(b)) }

// scanHeader reads the header of a section after its "[". It returns the
// name of the section and the end of the header.
func scanHeader(b []byte, i int) (string, int, error) {
	from := i
	for i < len(b) && (isKeyByte(b[i]) || b[i] == '.') {
		i++
	}
	name := strings.ToLower(string(b[from:i]))
	if name == "" || i == len(b) {
		return "", 0, errSyntax
	}
	if b[i] == ']' {
		return name, i + 1, nil
	}
	for i < len(b) && isBlank(b[i]) {
		i++
	}
	if i == len(b) || b[i] != '"' {
		return "", 0, errSyntax
	}
	var sub []byte
	for i++; i < len(b) && b[i] != '\n'; i++ {
		switch b[i] {
		case '"':
			if i+1 == len(b) || b[i+1] != ']' {
				return "", 0, errSyntax
			}
			if len(sub) > 0 {
				name += "." + string(sub)
			}
			return name, i + 2, nil
		case '\\':
			if i++; i == len(b) || b[i] == '\n' {
				return "", 0, errSyntax
			}
		}
		sub = append(sub, b[i])
	}
	return "", 0, errSyntax
}

// scanValue finds the value after the "=" of a setting. It returns its ends,
// without the blanks around it. ok is false when a quote has no end, or for
// an escape that does not exist.
func scanValue(b []byte, i int) (from, to int, ok bool) {
	after := i
	for i < len(b) && isBlank(b[i]) {
		i++
	}
	from, to = i, i
	quoted := false
	for ; i < len(b); i++ {
		switch c := b[i]; {
		case c == '\n' && quoted:
			return 0, 0, false
		case c == '\n' || (c == '#' || c == ';') && !quoted:
			if from == to {
				// there is no value, and a new one goes after the "="
				return after, after, true
			}
			return from, to, true
		case c == '\\':
			i++
			if i+1 < len(b) && b[i] == '\r' && b[i+1] == '\n' {
				i++
			}
			if i < len(b) && !strings.ContainsRune("\nntb\"\\", rune(b[i])) {
				return 0, 0, false
			}
			to = min(i+1, len(b))
		case c == '"':
			quoted, to = !quoted, i+1
		case !isBlank(c) || quoted:
			to = i + 1
		}
	}
	if from == to {
		from, to = after, after
	}
	return from, to, !quoted
}

// quoteValue returns the text that stands for the value v in a file.
func quoteValue(v string) string {
	text := strings.NewReplacer("\\", `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(v)
	if strings.HasPrefix(v, " ") || strings.HasSuffix(v, " ") || strings.ContainsAny(v, "#;\r\v\f") {
		return `"` + text + `"`
	}
	return text
}

// settingName is the name of a setting that a command line gives.
type settingName struct {
	section, sub, key string
	// full is the name with the parts that have no case in lower case.
	full string
}

// parseName reads the name of a setting to write.
func parseName(name string) (settingName, error) {
	i, j := strings.IndexByte(name, '.'), strings.LastIndexByte(name, '.')
	switch {
	case i <= 0:
		return settingName{}, &stop{statusNoSection, "error: key does not contain a section: " + name}
	case j == len(name)-1:
		return settingName{}, &stop{statusNoSection, "error: key does not contain variable name: " + name}
	}
	n := settingName{section: name[:i], key: name[j+1:]}
	if i < j {
		n.sub = name[i+1 : j]
	}
	other := func(r rune) bool { return r >= 0x80 || !isKeyByte(byte(r)) }
	if strings.ContainsFunc(n.section, other) || strings.ContainsFunc(n.key, other) || !isLetter(n.key[0]) ||
		strings.Contains(n.sub, "\n") || i+1 == j {
		return settingName{}, errorf("invalid key: %s", name)
	}
	var err error
	n.full, err = fold(name)
	return n, err
}

// header returns the line that starts the section of n.
func (n *settingName) header() string {
	if n.sub == "" {
		return "[" + n.section + "]"
	}
	return "[" + n.section + ` "` + strings.NewReplacer("\\", `\\`, `"`, `\"`).Replace(n.sub) + `"]`
}

// configChange is one change of a file of the configuration.
type configChange struct {
	settingName
	value string
	// add makes a new setting beside the others of the name, and unset
	// removes the setting.
	add, unset bool
	// all changes each setting of the name, where a change of more than one
	// is an error without it.
	all bool
	// match chooses the settings by their values. nil chooses each one.
	match func(value string) bool
}

// valuePattern reads the pattern of the values that a command line gives. A
// "!" before it chooses the values that do not match.
func valuePattern(p string) (func(string) bool, error) {
	expr, not := strings.CutPrefix(p, "!")
	re, err := regexp.CompilePOSIX(expr)
	if err != nil {
		return nil, &stop{6, "error: invalid pattern: " + p}
	}
	return func(v string) bool { return re.MatchString(v) != not }, nil
}

// edit replaces the bytes from from to to by text.
type edit struct {
	from, to int
	text     string
}

// apply makes the change in the text b, whose settings are list. It returns
// the new text and the settings that the new text must have. Everything that
// is not part of the change stays as it is.
func (c *configChange) apply(b []byte, list []setting) ([]byte, []setting, error) {
	marks, err := scanConfig(b)
	if err != nil {
		return nil, nil, err
	}
	// entry holds the place in marks of each setting of list
	var entry, found []int
	for i, m := range marks {
		if m.kind != markEntry {
			continue
		}
		n := len(entry)
		if n >= len(list) || list[n].name() != m.name {
			return nil, nil, errSyntax
		}
		if m.name == c.full && !c.add && (c.match == nil || c.match(list[n].value)) {
			found = append(found, n)
		}
		entry = append(entry, i)
	}
	if len(entry) != len(list) {
		return nil, nil, errSyntax
	}
	want := slices.Clone(list)
	switch {
	case len(found) > 1 && !c.all:
		return nil, nil, &stop{statusNoMatch, fmt.Sprintf("error: %s has multiple values", c.full)}
	case len(found) == 0 && c.unset:
		return nil, nil, &stop{status: statusNoMatch}
	case len(found) == 0:
		e, before := c.insert(b, marks)
		s := setting{section: c.section, sub: c.sub, key: c.key, value: c.value}
		return replace(b, []edit{e}), slices.Insert(want, before, s), nil
	}
	var edits []edit
	if !c.unset {
		// the last one gets the value, and the others go
		last := found[len(found)-1]
		found = found[:len(found)-1]
		want[last].value, want[last].blank = c.value, false
		m := marks[entry[last]]
		e := edit{m.value, m.to, quoteValue(c.value)}
		switch {
		case m.value < 0:
			e.from, e.text = m.to, " = "+e.text
		case m.value == m.to:
			e.text = " " + e.text
		}
		edits = append(edits, e)
	}
	gone := map[int]bool{}
	for _, n := range slices.Backward(found) {
		gone[entry[n]] = true
		want = slices.Delete(want, n, n+1)
	}
	return replace(b, append(edits, removals(b, marks, gone, c.unset)...)), want, nil
}

// insert returns the edit that adds the setting of c, and how many settings
// are before the new one. It goes after the last setting of the last section
// of the name, or into a new section at the end.
func (c *configChange) insert(b []byte, marks []mark) (e edit, before int) {
	section := strings.TrimSuffix(c.full, "."+strings.ToLower(c.key))
	at, inside, n := -1, false, 0
	for i, m := range marks {
		switch m.kind {
		case markHeader:
			inside = m.name == section
		case markEntry:
			n++
		default:
			continue
		}
		if inside {
			at, before = i, n
		}
	}
	line := "\t" + c.key + " = " + quoteValue(c.value)
	pos, first := len(b), 0
	if at >= 0 {
		pos, first = endOfLine(b, marks[at].to), marks[at].to
	} else {
		line, before = c.header()+"\n"+line, n
	}
	// a new line ends as the one before it, or as the first one
	eol := "\n"
	if end := endOfLine(b, first); end > 0 && end < len(b) && b[end-1] == '\r' {
		eol, line = "\r\n", strings.ReplaceAll(line, "\n", "\r\n")
	}
	switch {
	case pos < len(b):
		pos++
	case len(b) > 0 && b[len(b)-1] != '\n':
		line = eol + line
	}
	return edit{pos, pos, line + eol}, before
}

// removals returns the edits that remove the settings gone. A setting takes
// the comment on its line with it. With headers, a section that has nothing
// more in it goes too, unless a comment is in it or before it.
func removals(b []byte, marks []mark, gone map[int]bool, headers bool) []edit {
	// taken holds the comments that go with their setting
	taken := map[int]bool{}
	var edits []edit
	for i := range marks {
		if !gone[i] {
			continue
		}
		// a header is never on the same line, because gcfg refuses that
		m := marks[i]
		edits = append(edits, edit{from: lineStart(b, m.from), to: nextLine(b, m.to)})
		taken[i+1] = i+1 < len(marks) && marks[i+1].from < endOfLine(b, m.to)
	}
	if !headers {
		return edits
	}
	for i := 0; i < len(marks); {
		// marks[i:end] is one section, with its header first
		end := i + 1
		for end < len(marks) && marks[end].kind != markHeader {
			end++
		}
		if marks[i].kind != markHeader {
			i = end
			continue
		}
		empty, changed := true, false
		for j := i + 1; j < end; j++ {
			changed = changed || gone[j]
			empty = empty && (gone[j] || taken[j])
		}
		if empty && changed && !commentBefore(b, marks, i) {
			e := edit{from: 0, to: len(b)}
			if i > 0 {
				e.from = nextLine(b, marks[i-1].to)
			}
			if end < len(marks) {
				e.to = lineStart(b, marks[end].from)
			}
			if e.from <= marks[i].from && e.to >= marks[end-1].to {
				edits = append(edits, e)
			}
		}
		i = end
	}
	return edits
}

// commentBefore reports whether a comment on a line of its own, or beside
// the header before, is the last thing before the header marks[i].
func commentBefore(b []byte, marks []mark, i int) bool {
	if i == 0 || marks[i-1].kind != markComment {
		return false
	}
	return i == 1 || marks[i-2].kind != markEntry || bytes.IndexByte(b[marks[i-2].to:marks[i-1].from], '\n') >= 0
}

// replace returns b with the edits made. Edits that remove text can overlap.
func replace(b []byte, edits []edit) []byte {
	slices.SortStableFunc(edits, func(x, y edit) int { return x.from - y.from })
	var out []byte
	at := 0
	for _, e := range edits {
		if e.from > at {
			out = append(out, b[at:e.from]...)
		}
		out = append(out, e.text...)
		at = max(at, e.to)
	}
	return append(out, b[at:]...)
}

// changeFile makes the change in the file p. It writes a new file beside
// it and then renames it, so a reader never sees a part of the text. The new
// text is read again first: when it does not have the settings that it must
// have, the file stays as it is.
func (g *git) changeFile(p string, change configEdit) (err error) {
	noLock := func(err error) error {
		return &stop{statusNoLock, fmt.Sprintf("error: could not lock config file %s: %s", p, applet.ErrorText(err))}
	}
	if runtime.GOOS == "windows" {
		p = vfs.HostMSYS().Shell(p)
	}
	// a link stays a link, and its target changes
	end, err := g.inv.PhysicalPath(p, false)
	if err != nil {
		return noLock(err)
	}
	mode := fs.FileMode(0o666)
	fi, err := g.inv.Stat(end)
	switch {
	case err == nil && !fi.Mode().IsRegular():
		return noLock(errors.New("it is not a file"))
	case err == nil:
		mode = fi.Mode().Perm()
	case !errors.Is(err, fs.ErrNotExist):
		return noLock(err)
	}
	exists := err == nil
	lock := end + ".lock"
	w, err := g.inv.OpenFile(lock, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, mode)
	if err != nil {
		return noLock(err)
	}
	fsys, name, err := g.inv.Resolve(lock)
	if err != nil {
		return errors.Join(err, w.Close())
	}
	open, done := true, false
	defer func() {
		if !done {
			if open {
				_ = w.Close()
			}
			_ = vfs.Remove(fsys, name)
		}
	}()
	var old []byte
	if exists {
		f, err := g.inv.Open(end)
		if err != nil {
			return fatalf("cannot read '%s': %s", p, applet.ErrorText(err))
		}
		old, err = io.ReadAll(io.LimitReader(f, maxConfig+1))
		_ = f.Close()
		switch {
		case err != nil:
			return fatalf("cannot read '%s': %s", p, applet.ErrorText(err))
		case len(old) > maxConfig:
			return fatalf("the file '%s' is too large", p)
		}
		// the umask took bits of the mode away
		if err := vfs.Chmod(fsys, name, mode); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return fatalf("cannot set the mode of '%s': %s", lock, applet.ErrorText(err))
		}
	}
	list, err := parseSettings(p, old)
	if err != nil {
		return err
	}
	text, want, err := change(old, list)
	if errors.Is(err, errSyntax) {
		return fatalf("%s in file %s", err, p)
	}
	if err != nil {
		return err
	}
	if got, err := parseSettings(p, text); err != nil || !slices.EqualFunc(got, want, func(a, b setting) bool {
		return a.name() == b.name() && a.value == b.value && a.blank == b.blank
	}) {
		return fatalf("git of hail cannot write this value into '%s'. The file did not change", p)
	}
	if exists && bytes.Equal(text, old) {
		return nil
	}
	if _, err = w.Write(text); err != nil {
		return fatalf("cannot write '%s': %s", lock, applet.ErrorText(err))
	}
	open = false
	if err = w.Close(); err != nil {
		return fatalf("cannot write '%s': %s", lock, applet.ErrorText(err))
	}
	_, target, err := g.inv.Resolve(end)
	if err != nil {
		return err
	}
	if err = vfs.Rename(fsys, name, target); err != nil {
		return fatalf("cannot write '%s': %s", p, applet.ErrorText(err))
	}
	done = true
	return nil
}
