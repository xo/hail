//go:build !tinygo && !js && !wasip1

package git

import (
	"path"
	"slices"
	"strings"

	"github.com/xo/hail/vfs"
)

// pathSpec is one path of a command line, relative to the top of the work
// tree.
type pathSpec struct {
	// path is a file, a folder, or a pattern. It is "" for the top.
	path string
	// literal is true when a * is only a character. With parts, a * does not
	// match a slash, and ** does.
	literal, fold bool
	parts         []string
	// exclude leaves out the files that match.
	exclude bool
	// attrs are the attributes that a file must have, by rules.
	attrs []attrValue
	rules *attrRules
}

// specs holds the paths of a command line. No path means every file.
type specs []pathSpec

// specs returns the paths args, which are relative to the working directory.
// A path can start with words of Git, as in :(exclude)NAME, :!NAME or
// :/NAME.
func (g *git) specs(r *repo, args []string) (specs, error) {
	var list specs
	for _, a := range args {
		if a == "" {
			return nil, fatalf("empty string is not a valid pathspec. please use . instead if you meant to match all paths")
		}
		s := pathSpec{literal: g.literal}
		p, top := a, false
		if strings.HasPrefix(a, ":") && !g.literal {
			var err error
			if p, top, err = s.magic(a); err != nil {
				return nil, err
			}
			if len(s.attrs) > 0 {
				if s.rules, err = g.pathRules(r); err != nil {
					return nil, err
				}
			}
		}
		before := r.prefix
		if top {
			before = ""
		}
		full := path.Clean(before + slash(p))
		if vfs.IsAbs(p) && !top {
			rest, ok := strings.CutPrefix(g.clean(p)+"/", strings.TrimRight(r.top, "/")+"/")
			if !ok {
				return nil, fatalf("%s: '%s' is outside repository at '%s'", a, p, r.top)
			}
			full = path.Clean("/" + rest)[1:]
		}
		if full == ".." || strings.HasPrefix(full, "../") {
			return nil, fatalf("%s: '%s' is outside repository at '%s'", a, p, r.top)
		}
		if full = strings.TrimPrefix(full, "/"); full == "." {
			full = ""
		}
		if s.path = full; s.parts != nil {
			s.parts = strings.Split(full, "/")
		}
		list = append(list, s)
	}
	return list, nil
}

// specsHere is specs for a command that works in the working directory when
// each argument only leaves files out.
func (g *git) specsHere(r *repo, args []string) (specs, error) {
	list, err := g.specs(r, args)
	if err != nil || len(list) == 0 || slices.ContainsFunc(list, func(s pathSpec) bool { return !s.exclude }) {
		return list, err
	}
	return g.specs(r, append(slices.Clone(args), "."))
}

// magic reads the words at the start of the path a, and returns the rest.
// top is true for a path from the top of the work tree.
func (s *pathSpec) magic(a string) (rest string, top bool, err error) {
	if !strings.HasPrefix(a, ":(") {
		for i := 1; i < len(a); i++ {
			switch a[i] {
			case '/':
				top = true
			case '!', '^':
				s.exclude = true
			case ':':
				return a[i+1:], top, nil
			default:
				if strings.IndexByte("\"#$%&'(),-;<=>@`{}~", a[i]) >= 0 {
					return "", false, fatalf("Unimplemented pathspec magic '%c' in '%s'", a[i], a)
				}
				return a[i:], top, nil
			}
		}
		return "", top, nil
	}
	words, rest, ok := strings.Cut(a[2:], ")")
	if !ok {
		return "", false, fatalf("Missing ')' at the end of pathspec magic in '%s'", a)
	}
	for w := range strings.SplitSeq(words, ",") {
		switch w {
		case "":
		case "top":
			top = true
		case "exclude":
			s.exclude = true
		case "literal":
			s.literal = true
		case "icase":
			s.fold = true
		case "glob":
			s.parts = []string{}
		default:
			text, isAttr := strings.CutPrefix(w, "attr:")
			if !isAttr {
				return "", false, fatalf("Invalid pathspec magic '%s' in '%s'", w, a)
			}
			for f := range strings.FieldsSeq(text) {
				name, value, has := strings.Cut(f, "=")
				switch {
				case has:
				case f[0] == '-':
					name, value = f[1:], attrUnset
				case f[0] == '!':
					name = f[1:]
				default:
					value = attrSet
				}
				s.attrs = append(s.attrs, attrValue{name, value})
			}
		}
	}
	if s.literal && s.parts != nil {
		return "", false, fatalf("%s: 'literal' and 'glob' are incompatible", a)
	}
	return rest, top, nil
}

// pathRules returns the attributes of the files of the work tree, or of
// HEAD in a bare repository.
func (g *git) pathRules(r *repo) (*attrRules, error) {
	rules := &attrRules{}
	if err := g.userRules(r, rules); err != nil {
		return nil, err
	}
	if r.work != nil {
		idx, err := r.Storer.Index()
		if err != nil {
			return nil, err
		}
		names := make([]string, len(idx.Entries))
		for i, e := range idx.Entries {
			names[i] = e.Name
		}
		found, err := g.workAttributes(r, names)
		if err != nil {
			return nil, err
		}
		rules.join(found)
	} else if c, err := r.commitOf("HEAD"); err == nil {
		t, err := c.Tree()
		if err != nil {
			return nil, err
		}
		found, _, err := g.attributeFiles(r, t)
		if err != nil {
			return nil, err
		}
		rules.join(found)
	}
	return rules, g.readRules(rules, r.common+"/info/attributes")
}

// match reports whether the paths name the file p, and no path leaves it
// out.
func (s specs) match(p string) bool {
	in, only := false, true
	for i := range s {
		if s[i].exclude {
			if s.one(i, p) {
				return false
			}
			continue
		}
		only = false
		in = in || s.one(i, p)
	}
	return in || only
}

// one reports whether the path i names the file p: it is the file, a folder
// above it, or a pattern whose * also takes a slash.
func (s specs) one(i int, p string) bool {
	spec := &s[i]
	if len(spec.attrs) > 0 {
		has := spec.rules.of(p, false)
		for _, a := range spec.attrs {
			if has[a.name] != a.value {
				return false
			}
		}
	}
	name := spec.path
	if spec.fold {
		name, p = strings.ToLower(name), strings.ToLower(p)
	}
	if name == "" || name == p || strings.HasPrefix(p, name+"/") {
		return true
	}
	switch {
	case spec.literal || !strings.ContainsAny(name, "*?["):
		return false
	case spec.parts != nil:
		parts := spec.parts
		if spec.fold {
			parts = strings.Split(name, "/")
		}
		return globParts(parts, strings.Split(p, "/"))
	}
	return glob(name, p)
}

// inside reports whether a file in the folder dir can match a path.
func (s specs) inside(dir string) bool {
	for i := range s {
		p := s[i].path
		if !s[i].exclude && (p == "" || s[i].fold || strings.HasPrefix(p, dir+"/") || s.isPattern(i) || s.one(i, dir)) {
			return true
		}
	}
	return len(s) == 0
}

// isPattern reports whether the path i is a pattern.
func (s specs) isPattern(i int) bool {
	return !s[i].literal && strings.ContainsAny(s[i].path, "*?[")
}

// plain reports whether each path is the name of one file or folder.
func (s specs) plain() bool {
	for i := range s {
		if s.isPattern(i) || s[i].exclude || s[i].fold || len(s[i].attrs) > 0 {
			return false
		}
	}
	return true
}

// missed returns the number of the first path that names nothing, or -1.
// seen has an entry for each path.
func (s specs) missed(seen []bool) int {
	for i, ok := range seen {
		if !ok && !s[i].exclude {
			return i
		}
	}
	return -1
}
