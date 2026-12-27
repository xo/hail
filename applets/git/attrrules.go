//go:build !tinygo && !js && !wasip1

package git

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// attrRules holds the lines of files .gitattributes, in their order. A later
// line wins. The matcher of go-git v6.0.0-beta.2 stops the program for a
// pattern that ends in a slash, as in "docs/ export-ignore".
type attrRules struct {
	rules  []attrRule
	macros map[string][]attrValue
	// names has each attribute, in the order in which the files name them.
	names []string
}

// attrRule is one line.
type attrRule struct {
	// dir is the folder of the file, with a slash at its end, or "".
	dir string
	// parts holds the pattern between its slashes. One part alone is for a
	// name in each folder, unless rooted is true.
	parts           []string
	rooted, folders bool
	set             []attrValue
}

// attrValue is an attribute with its value: attrSet, attrUnset, "" for one
// that has no value any more, or the text after its "=".
type attrValue struct{ name, value string }

const (
	attrSet   = "\x00set"
	attrUnset = "\x00unset"
)

// maxAttrLine is the longest line that counts, as in Git.
const maxAttrLine = 2048

// parse adds the lines of a file in the folder dir, which is "" for the top.
// A macro counts only there.
func (a *attrRules) parse(text, dir string) {
	if dir != "" {
		dir = strings.TrimSuffix(dir, "/") + "/"
	}
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line = strings.Trim(line, " \t\r\n")
		if line == "" || line[0] == '#' || len(line) > maxAttrLine {
			continue
		}
		pat, rest := attrPattern(line)
		var set []attrValue
		for f := range strings.FieldsSeq(rest) {
			name, value, ok := strings.Cut(f, "=")
			switch {
			case ok:
			case f[0] == '-':
				name, value = f[1:], attrUnset
			case f[0] == '!':
				name = f[1:]
			default:
				value = attrSet
			}
			if name != "" {
				a.name(name)
				set = append(set, attrValue{name, value})
			}
		}
		if name, ok := strings.CutPrefix(pat, "[attr]"); ok {
			if dir == "" {
				a.name(name)
				if a.macros == nil {
					a.macros = map[string][]attrValue{}
				}
				a.macros[name] = set
			}
			continue
		}
		if pat == "" || pat[0] == '!' {
			// Git has no such pattern in this file
			continue
		}
		r := attrRule{dir: dir, set: set}
		pat, r.folders = strings.CutSuffix(pat, "/")
		pat, r.rooted = strings.CutPrefix(pat, "/")
		r.parts = strings.Split(pat, "/")
		r.rooted = r.rooted || len(r.parts) > 1
		a.rules = append(a.rules, r)
	}
}

// attrPattern returns the pattern at the start of the line, and the rest. A
// pattern can be in quotes.
func attrPattern(line string) (pat, rest string) {
	if line[0] == '"' {
		var b strings.Builder
		for i := 1; i < len(line); i++ {
			switch c := line[i]; {
			case c == '"':
				return b.String(), line[i+1:]
			case c == '\\' && i+1 < len(line):
				i++
				b.WriteByte(line[i])
			default:
				b.WriteByte(c)
			}
		}
	}
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		return line[:i], line[i:]
	}
	return line, ""
}

// has reports whether a line gives a value to one of the attributes.
func (a *attrRules) has(names ...string) bool {
	in := func(set []attrValue) bool {
		for _, v := range set {
			for _, n := range names {
				if v.name == n {
					return true
				}
			}
		}
		return false
	}
	for _, r := range a.rules {
		if in(r.set) {
			return true
		}
	}
	for _, set := range a.macros {
		if in(set) {
			return true
		}
	}
	return false
}

// matches reports whether the rule is for the file p, or for the folder p.
func (r *attrRule) matches(p string, isDir bool) bool {
	rest, ok := strings.CutPrefix(p, r.dir)
	if !ok || r.folders && !isDir {
		return false
	}
	if !r.rooted {
		return glob(r.parts[0], path.Base(rest))
	}
	return globParts(r.parts, strings.Split(rest, "/"))
}

// of returns the attributes of the file p, or of the folder p.
func (a *attrRules) of(p string, isDir bool) map[string]string {
	m := map[string]string{}
	set := func(v attrValue) {
		if v.name == "binary" && v.value == attrSet && a.macros["binary"] == nil {
			m["diff"], m["merge"], m["text"] = attrUnset, attrUnset, attrUnset
		}
		if v.value == attrSet {
			for _, w := range a.macros[v.name] {
				m[w.name] = w.value
			}
		}
		m[v.name] = v.value
	}
	for i := range a.rules {
		if !a.rules[i].matches(p, isDir) {
			continue
		}
		for _, v := range a.rules[i].set {
			set(v)
		}
	}
	return m
}

// valueOf returns the value of the attribute name for the file p, or "".
// An attribute that is only set has the value "set".
func (a *attrRules) valueOf(p, name string) string {
	switch v := a.of(p, false)[name]; v {
	case attrSet:
		return "set"
	case attrUnset:
		return ""
	default:
		return v
	}
}

// name notes the attribute n.
func (a *attrRules) name(n string) {
	if !slices.Contains(a.names, n) {
		a.names = append(a.names, n)
	}
}

// inOrder returns the names of the attributes in m that have a value, in
// the order of Git. The ones of the macro binary come first.
func (a *attrRules) inOrder(m map[string]string) []string {
	var list []string
	for _, n := range slices.Concat([]string{"binary", "diff", "merge", "text"}, a.names) {
		if m[n] != "" && !slices.Contains(list, n) {
			list = append(list, n)
		}
	}
	return list
}

// join adds the lines of b, which win over those of a.
func (a *attrRules) join(b *attrRules) {
	a.rules = append(a.rules, b.rules...)
	for _, n := range b.names {
		a.name(n)
	}
	for name, set := range b.macros {
		if a.macros == nil {
			a.macros = map[string][]attrValue{}
		}
		a.macros[name] = set
	}
}

// readRules adds the lines of the file p, if it is there.
func (g *git) readRules(a *attrRules, p string) error {
	f, err := g.inv.Open(p)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil {
		return fatalf("cannot read '%s': %s", p, errText(err))
	}
	b, err := io.ReadAll(io.LimitReader(f, maxAttributes))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	a.parse(string(b), "")
	return nil
}

// userRules adds the lines of the file of the user, which
// core.attributesFile names.
func (g *git) userRules(r *repo, a *attrRules) error {
	p, ok := g.lookup(r, "core.attributesfile")
	if ok {
		p = g.homePath(p)
	} else {
		p = g.userAttributes()
	}
	if p == "" {
		return nil
	}
	return g.readRules(a, p)
}

// userAttributes returns the file of the attributes of the user, or "".
func (g *git) userAttributes() string {
	if dir := g.inv.Env.Get("XDG_CONFIG_HOME"); dir != "" {
		return path.Join(dir, "git/attributes")
	}
	if home := g.inv.Env.Get("HOME"); home != "" {
		return path.Join(home, ".config/git/attributes")
	}
	return ""
}
