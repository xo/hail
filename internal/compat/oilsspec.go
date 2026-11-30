package compat

// This file reads the spec tests of Oils, the files spec/*.test.sh of the
// repository oils-for-unix/oils, as test/sh_spec.py of Oils reads them. The
// files of Oils are not part of hail. contrib/fetch-oils.sh fetches them into
// a folder outside the repository, and the harness reads them there.
//
// A file holds cases. A line "#### name" starts a case. The lines of code
// follow, and lines "## key: value" give what Oils expects, such as
// "## stdout: hi" or "## status: 1". "## STDOUT:" starts a block of lines
// that a line "## END" ends. A qualifier and a list of shells before the key,
// as in "## N-I dash status: 2", give what one shell prints instead. OK marks
// an answer that Oils accepts, BUG an answer that it counts as a bug of that
// shell, and N-I a feature that the shell does not implement.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The release of Oils whose spec tests the harness runs, and the commit at
// the head of its branch. Oils marks a release with a branch, not a tag.
// contrib/fetch-oils.sh fetches this commit, and
// TestOilsFetchNamesThePin fails when the two disagree.
const (
	OilsRelease = "0.38.0"
	OilsCommit  = "a681da6c12a1f6280539e2e2a068720ace54db07"
)

// OilsStamp is the file in the folder of a copy of Oils that holds the
// commit of the copy. contrib/fetch-oils.sh writes it.
const OilsStamp = "HAIL-COMMIT"

// OilsFile is one file spec/NAME.test.sh.
type OilsFile struct {
	// Name is the name of the file without ".test.sh", such as "alias".
	Name string
	// Meta holds the lines "## key: value" before the first case, such as
	// compare_shells and suite.
	Meta map[string]string
	// Cases are the cases of the file, in order.
	Cases []OilsCase
	// Excluded says why the harness does not run the file. It is "" for a
	// file that it runs (excludeOils).
	Excluded string
	// ProcessOnly are the cases that pass only when a subshell is a process
	// (D44). LoadOilsFiles takes them out of Cases, and they do not run.
	ProcessOnly []ProcessSkip
}

// OilsCase is one case of a spec file.
type OilsCase struct {
	// Name is the text after "####".
	Name string
	// Line is the line of "####", from 1.
	Line int
	// Code is the script, which the shell reads from its input. As in
	// sh_spec.py, it holds no line that starts with "#" after blanks.
	Code string
	// Want is what Oils expects of every shell that Shells does not name.
	Want OilsWant
	// Shells holds what Oils expects of each shell that a qualifier names,
	// such as "bash" or "dash".
	Shells map[string]OilsWant
}

// OilsWant is what Oils expects of a shell in one case. A nil field means
// that the case gives no value for it.
type OilsWant struct {
	// Qualifier is "OK", "BUG" or "N-I", maybe with a number such as
	// "OK-2", or "" for what Oils expects of every shell.
	Qualifier string
	// Stdout and Stderr are the output that Oils expects.
	Stdout, Stderr *string
	// Status is the exit status that Oils expects.
	Status *int
}

// BashQualifier returns the qualifier that the case gives bash, such as
// "N-I", or "" when it gives none. sh_spec.py reads the expectations of
// "bash" for every shell whose label starts with bash.
func (c OilsCase) BashQualifier() string {
	return c.Shells["bash"].Qualifier
}

// The kinds of a line of a spec file, as in the Tokenizer of sh_spec.py.
const (
	oilsCaseBegin = iota
	oilsKeyValue
	oilsKeyValueBlock
	oilsEnd
	oilsPlain
	oilsEOF
)

var (
	// oilsKeyValueLine matches a line "## key: value", with an optional
	// qualifier and list of shells, as KEY_VALUE_RE of sh_spec.py does.
	oilsKeyValueLine = regexp.MustCompile(`^##\s+(?:(OK(?:-\d)?|BUG(?:-\d)?|N-I)\s+([\w+/]+)\s+)?([\w-]+):\s*(.*)`)
	// oilsEndLine matches a line "## END".
	oilsEndLine = regexp.MustCompile(`^##\s+END`)
)

// oilsToken is one line of a spec file.
type oilsToken struct {
	line int
	kind int
	// text is the description of a case, or a line of code with its line
	// feed.
	text string
	// qualifier, shells, key and value are the parts of a line "## key:
	// value".
	qualifier, shells, key, value string
}

// oilsLexer reads the lines of a spec file. Outside a block of lines it
// skips blank lines. Inside, a blank line counts. It always skips a line
// that starts with "#" after blanks, and is not a line of metadata.
type oilsLexer struct {
	r    *bufio.Reader
	line int
	cur  oilsToken
}

// next reads the next line that counts, in the outer mode when raw is
// false, and makes it the current token.
func (l *oilsLexer) next(raw bool) error {
	for {
		s, err := l.r.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		l.line++
		if s == "" {
			l.cur = oilsToken{line: l.line, kind: oilsEOF}
			return nil
		}
		if t, ok := l.classify(s, raw); ok {
			l.cur = t
			return nil
		}
	}
}

// classify returns the token of the line s, or false for a line to skip.
func (l *oilsLexer) classify(s string, raw bool) (oilsToken, bool) {
	t := oilsToken{line: l.line}
	switch {
	case !raw && strings.TrimSpace(s) == "":
		return t, false
	case strings.HasPrefix(s, "####"):
		t.kind, t.text = oilsCaseBegin, strings.TrimSpace(s[4:])
		return t, true
	}
	if m := oilsKeyValueLine.FindStringSubmatch(strings.TrimSuffix(s, "\n")); m != nil {
		t.kind = oilsKeyValue
		t.qualifier, t.shells, t.key, t.value = m[1], m[2], m[3], m[4]
		switch t.key {
		case "stdout", "stderr":
			// The value of a line holds its line feed, as in sh_spec.py.
			t.value += "\n"
		case "STDOUT", "STDERR":
			t.kind = oilsKeyValueBlock
		}
		return t, true
	}
	switch {
	case oilsEndLine.MatchString(s):
		t.kind = oilsEnd
		return t, true
	case strings.HasPrefix(s, "##"):
		// sh_spec.py stops at such a line, to find typos.
		t.kind, t.text = -1, s
		return t, true
	case strings.HasPrefix(strings.TrimLeft(s, " \t\r\n\v\f"), "#"):
		return t, false
	}
	t.kind, t.text = oilsPlain, s
	return t, true
}

// ReadOilsFile reads the spec file at path.
func ReadOilsFile(path string) (*OilsFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading the spec file: %w", err)
	}
	defer f.Close()
	name := strings.TrimSuffix(filepath.Base(path), ".test.sh")
	file, err := ParseOilsFile(name, f)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return file, nil
}

// ParseOilsFile reads a spec file named name from r, as ParseTestFile of
// sh_spec.py does.
func ParseOilsFile(name string, r io.Reader) (*OilsFile, error) {
	l := &oilsLexer{r: bufio.NewReader(r)}
	file := &OilsFile{Name: name, Meta: make(map[string]string)}
	if err := l.next(false); err != nil {
		return nil, err
	}
	for l.cur.kind == oilsKeyValue {
		if l.cur.qualifier != "" {
			return nil, fmt.Errorf("line %d: the metadata of the file has a qualifier", l.cur.line)
		}
		file.Meta[l.cur.key] = l.cur.value
		if err := l.next(false); err != nil {
			return nil, err
		}
	}
	for l.cur.kind != oilsEOF {
		c, err := parseOilsCase(l)
		if err != nil {
			return nil, err
		}
		file.Cases = append(file.Cases, c)
	}
	return file, nil
}

// parseOilsCase reads one case, from its line "####".
func parseOilsCase(l *oilsLexer) (OilsCase, error) {
	if l.cur.kind != oilsCaseBegin {
		return OilsCase{}, l.unexpected("a line ####")
	}
	c := OilsCase{Name: l.cur.text, Line: l.cur.line}
	if err := l.next(false); err != nil {
		return c, err
	}
	code, err := parseOilsKeyValues(l, &c)
	if err != nil {
		return c, err
	}
	if code {
		return c, nil
	}
	if l.cur.kind != oilsPlain {
		return c, l.unexpected("a line of code")
	}
	var b strings.Builder
	for l.cur.kind == oilsPlain {
		b.WriteString(l.cur.text)
		if err := l.next(true); err != nil {
			return c, err
		}
	}
	c.Code = b.String()
	if _, err := parseOilsKeyValues(l, &c); err != nil {
		return c, err
	}
	return c, nil
}

// parseOilsKeyValues reads the lines of metadata at the current token into
// c. It reports whether one of them gave the code of the case.
func parseOilsKeyValues(l *oilsLexer, c *OilsCase) (bool, error) {
	code := false
	for {
		t := l.cur
		var value string
		switch t.kind {
		case oilsKeyValueBlock:
			if t.value != "" {
				return code, fmt.Errorf("line %d: %s has the value %q, which must be on the lines that follow", t.line, t.key, t.value)
			}
			var b strings.Builder
			for {
				if err := l.next(true); err != nil {
					return code, err
				}
				if l.cur.kind != oilsPlain {
					break
				}
				b.WriteString(l.cur.text)
			}
			value = b.String()
			// The line ## END is optional.
			if l.cur.kind == oilsEnd {
				if err := l.next(false); err != nil {
					return code, err
				}
			}
		case oilsKeyValue:
			value = t.value
			if err := l.next(false); err != nil {
				return code, err
			}
		case -1:
			return code, fmt.Errorf("line %d: the line %q is not metadata", t.line, strings.TrimSuffix(t.text, "\n"))
		default:
			return code, nil
		}
		key := strings.ToLower(t.key)
		if t.qualifier == "" && key == "code" {
			c.Code, code = value, true
			continue
		}
		if err := c.set(t.qualifier, t.shells, key, value); err != nil {
			return code, fmt.Errorf("line %d: %w", t.line, err)
		}
	}
}

// set records the value of a key that Oils expects, for every shell, or for
// the shells of a qualifier.
func (c *OilsCase) set(qualifier, shells, key, value string) error {
	if qualifier == "" {
		return c.Want.set(key, value)
	}
	if c.Shells == nil {
		c.Shells = make(map[string]OilsWant)
	}
	for sh := range strings.SplitSeq(shells, "/") {
		w := c.Shells[sh]
		if w.Qualifier != "" && w.Qualifier != qualifier {
			return fmt.Errorf("the qualifier %s of %s differs from %s before", qualifier, sh, w.Qualifier)
		}
		w.Qualifier = qualifier
		if err := w.set(key, value); err != nil {
			return err
		}
		c.Shells[sh] = w
	}
	return nil
}

// set records one value. A key of "-json" holds a string in JSON. Keys
// that Oils reads only for itself are left out.
func (w *OilsWant) set(key, value string) error {
	base, isJSON := strings.CutSuffix(key, "-json")
	if isJSON {
		var s string
		if err := json.Unmarshal([]byte(value), &s); err != nil {
			return fmt.Errorf("reading %s: %w", key, err)
		}
		value = s
	}
	switch base {
	case "stdout":
		w.Stdout = &value
	case "stderr":
		w.Stderr = &value
	case "status":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("reading the status: %w", err)
		}
		w.Status = &n
	}
	return nil
}

// unexpected returns the error for a token where the reader wants another.
func (l *oilsLexer) unexpected(want string) error {
	got := "the end of the file"
	if l.cur.kind != oilsEOF {
		got = strconv.Quote(strings.TrimSuffix(l.cur.text, "\n"))
		if l.cur.kind == oilsKeyValue || l.cur.kind == oilsKeyValueBlock {
			got = "metadata " + l.cur.key
		}
	}
	return fmt.Errorf("line %d: want %s, got %s", l.cur.line, want, got)
}

// LoadOilsFiles reads every file spec/*.test.sh in root, the folder of a
// copy of Oils, in order of their names, and marks the files that the
// harness leaves out (excludeOils). It takes the cases that pass only when
// a subshell is a process out of the cases of their file (D44). It refuses
// a copy whose file HAIL-COMMIT does not hold OilsCommit.
func LoadOilsFiles(root string) ([]OilsFile, error) {
	stamp, err := os.ReadFile(filepath.Join(root, OilsStamp))
	if err != nil {
		return nil, fmt.Errorf("reading the commit of the copy of Oils: %w. Fetch it with contrib/fetch-oils.sh", err)
	}
	if got := string(bytes.TrimSpace(stamp)); got != OilsCommit {
		return nil, fmt.Errorf("checking the copy of Oils: %s holds the commit %s, and the pin is %s. Fetch it again with contrib/fetch-oils.sh", root, got, OilsCommit)
	}
	paths, err := filepath.Glob(filepath.Join(root, "spec", "*.test.sh"))
	if err != nil {
		return nil, fmt.Errorf("listing the spec files: %w", err)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("finding the spec files: %s holds no file spec/*.test.sh", root)
	}
	slices.Sort(paths)
	files := make([]OilsFile, 0, len(paths))
	for _, path := range paths {
		f, err := ReadOilsFile(path)
		if err != nil {
			return nil, err
		}
		f.Excluded = excludeOils(f)
		f.Cases = slices.DeleteFunc(f.Cases, func(c OilsCase) bool {
			why := processOnly(oilsProcessOnly, f.Name, c.Name)
			if why != "" {
				f.ProcessOnly = append(f.ProcessOnly, ProcessSkip{File: f.Name, Name: c.Name, Why: why})
			}
			return why != ""
		})
		files = append(files, *f)
	}
	return files, nil
}

// excludeOils returns why the harness leaves out a spec file, or "" for a
// file that it runs. It runs the files that compare the shell of Oils with
// bash, and that Oils itself runs. It leaves out these files:
//
//   - The files of YSH, the new language of Oils, whose names start with
//     ysh- or hay. bash cannot run them.
//   - A file whose line compare_shells does not name bash. Such a file tests
//     only the shell of Oils, or another shell such as zsh.
//   - A file that the line "suite: disabled" marks. Oils does not run it.
func excludeOils(f *OilsFile) string {
	switch {
	case strings.HasPrefix(f.Name, "ysh-"), strings.HasPrefix(f.Name, "hay"):
		return "it tests YSH, the new language of Oils"
	case f.Meta["suite"] == "disabled":
		return "Oils marks it disabled"
	}
	for sh := range strings.FieldsSeq(f.Meta["compare_shells"]) {
		if sh == "bash" || strings.HasPrefix(sh, "bash-") {
			return ""
		}
	}
	return "it does not compare with bash"
}
