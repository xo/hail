package expand

// This file follows the filename expansion of src/expansion.rs of
// brush-core: the step that turns a field with a pattern into the names
// of the files that it matches.

import (
	"strings"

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
	return m
}

// MatchMode returns the mode of the patterns of case, [[ == ]] and
// ${x/pattern/text}: extglob, and nocasematch.
func (cfg *Config) MatchMode() pattern.Mode {
	var m pattern.Mode
	if cfg.ExtGlob {
		m |= pattern.ExtGlob
	}
	if cfg.NoCaseMatch {
		m |= pattern.NoCase
	}
	return m
}

// patternMode returns the mode of the patterns of ${x#pattern} and its
// kin, which ignore nocasematch.
func (cfg *Config) patternMode() pattern.Mode {
	if cfg.ExtGlob {
		return pattern.ExtGlob
	}
	return 0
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
	gc := &pattern.GlobConfig{
		Namespace: cfg.Namespace,
		Dir:       cfg.Dir,
		Mode:      cfg.globMode(),
		DotGlob:   cfg.DotGlob,
		GlobStar:  cfg.GlobStar,
		MatchDots: !cfg.GlobSkipDots,
	}
	if ignore, ok := cfg.Env.Param("GLOBIGNORE"); ok && ignore != "" {
		gc.Ignore = strings.Split(ignore, ":")
		gc.DotGlob = true
	}
	names := pattern.Glob(f.pattern, gc)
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
