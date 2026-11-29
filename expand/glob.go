package expand

// This file follows the filename expansion of src/expansion.rs of
// brush-core: the step that turns a field with a pattern into the names
// of the files that it matches.

import (
	"strings"

	"github.com/xo/hail/glob"
	"github.com/xo/hail/pattern"
)

// mode returns the mode of the patterns of filename expansion.
func (cfg *Config) globMode() pattern.Mode {
	var m pattern.Mode
	if cfg.ExtGlob {
		m |= pattern.ExtGlob
	}
	if cfg.NoCaseGlob {
		m |= pattern.NoCase
	}
	if cfg.UTF8 {
		m |= pattern.UTF8
	}
	return m
}

// MatchMode returns the mode of the patterns of case, [[ == ]] and
// ${x/pattern/text}: extglob, nocasematch, and the characters of a UTF-8
// locale.
func (cfg *Config) MatchMode() pattern.Mode {
	var m pattern.Mode
	if cfg.ExtGlob {
		m |= pattern.ExtGlob
	}
	if cfg.NoCaseMatch {
		m |= pattern.NoCase
	}
	if cfg.UTF8 {
		m |= pattern.UTF8
	}
	return m
}

// patternMode returns the mode of the patterns of ${x#pattern} and its
// kin, which ignore nocasematch.
func (cfg *Config) patternMode() pattern.Mode {
	var m pattern.Mode
	if cfg.ExtGlob {
		m |= pattern.ExtGlob
	}
	if cfg.UTF8 {
		m |= pattern.UTF8
	}
	return m
}

// glob returns the fields that the field f gives after filename expansion:
// the names that its pattern matches, or the field itself when it holds no
// pattern or matches nothing. With nullglob, a pattern that matches nothing
// gives no field, and with failglob it is an error.
func (x *expander) glob(f field) ([]string, error) {
	cfg := x.cfg
	if cfg.NoGlob || cfg.Namespace == nil || !pattern.HasMeta(f.pattern, cfg.globMode()) {
		return []string{f.text}, nil
	}
	gc := &glob.Config{
		Namespace: cfg.Namespace,
		Dir:       cfg.Dir,
		Mode:      cfg.globMode(),
		DotGlob:   cfg.DotGlob,
		GlobStar:  cfg.GlobStar,
		MatchDots: !cfg.GlobSkipDots,
	}
	if sort, ok := cfg.Env.Param("GLOBSORT"); ok {
		gc.Sort = sort
	}
	if ignore, ok := cfg.Env.Param("GLOBIGNORE"); ok && ignore != "" {
		gc.Ignore = splitIgnore(ignore, cfg.ExtGlob)
		gc.DotGlob = true
	}
	names := glob.Expand(f.pattern, gc)
	switch {
	case len(names) > 0:
		return names, nil
	case cfg.FailGlob:
		return nil, &NoMatchError{Pattern: f.text}
	case cfg.NullGlob:
		return nil, nil
	}
	return []string{f.text}, nil
}

// splitIgnore splits the value of GLOBIGNORE into patterns at each ":",
// as split_ignorespec of bash does. A ":" inside a bracket expression,
// inside a form of extglob when ext is set, inside quotes or after a
// backslash does not split, so "[[:alnum:]]" is one pattern.
func splitIgnore(v string, ext bool) []string {
	var out []string
	start := 0
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case c == '\\':
			i++
		case c == ':':
			out = append(out, v[start:i])
			start = i + 1
		case c == '\'':
			if j := strings.IndexByte(v[i+1:], '\''); j >= 0 {
				i += j + 1
			} else {
				i = len(v)
			}
		case c == '"':
			i = skipNested(v, i+1, 0, '"')
		case c == '[':
			i = skipNested(v, i+1, '[', ']')
		case ext && i+1 < len(v) && v[i+1] == '(' && strings.IndexByte("?*+!@", c) >= 0:
			i = skipNested(v, i+2, '(', ')')
		}
	}
	return append(out, v[start:])
}

// skipNested returns the offset of the close that ends the text that
// starts at the offset i of v, after each nested open and its close, or
// the end of v. A backslash makes the next byte plain.
func skipNested(v string, i int, open, close byte) int {
	depth := 0
	for ; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case close:
			if depth == 0 {
				return i
			}
			depth--
		case open:
			depth++
		}
	}
	return len(v)
}
