package rar

import (
	"path"
	"strings"

	"github.com/xo/magic/compress/rar"
)

// hasWildcard reports whether s has a wildcard.
func hasWildcard(s string) bool { return strings.ContainsAny(s, "*?") }

// matchText reports whether the pattern matches s. "*" also takes "/".
// "*.*" takes every name, and "x." a name without an extension.
func matchText(pattern, s string) bool {
	if strings.HasSuffix(pattern, "*.*") && !strings.Contains(path.Base(s), ".") {
		pattern = strings.TrimSuffix(pattern, ".*")
	}
	if t, ok := strings.CutSuffix(pattern, "."); ok && t != "" && !strings.HasSuffix(s, ".") {
		if strings.Contains(path.Base(s), ".") {
			return false
		}
		pattern = t
	}
	// This way to match takes no more than the product of the sizes.
	p, t := []rune(pattern), []rune(s)
	i, j, star, from := 0, 0, -1, 0
	for j < len(t) {
		switch {
		case i < len(p) && p[i] == '*':
			star, from = i, j
			i++
		case i < len(p) && (p[i] == '?' || p[i] == t[j]):
			i++
			j++
		case star >= 0:
			from++
			i, j = star+1, from
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}

// matches reports whether the mask takes the name of an archive. A mask
// without a wildcard takes the name, and all below it. A mask with a
// wildcard in its path matches the whole name. Any other mask matches the
// last part of each name in its folder or below it.
func matches(mask, name string) bool {
	mask = strings.TrimPrefix(mask, "./")
	if name == mask || strings.HasPrefix(name, mask) && name[len(mask)] == '/' {
		return true
	}
	dir, last := path.Split(mask)
	if hasWildcard(dir) {
		return matchText(mask, name)
	}
	if !hasWildcard(last) {
		return false
	}
	return strings.HasPrefix(name, dir) && matchText(last, path.Base(name))
}

// inList reports whether a mask of -x or -n takes the name. A mask with "/"
// at its end takes only folders, and what is in them. Another mask with a
// wildcard in its last part takes no folder.
func inList(masks []string, name string, dir bool) bool {
	for _, m := range masks {
		folder, only := strings.CutSuffix(m, "/")
		switch {
		case only && dir:
			if matches(folder, name) {
				return true
			}
		case only:
			for d := path.Dir(name); d != "." && d != "/"; d = path.Dir(d) {
				if matches(folder, d) {
					return true
				}
			}
		case dir && hasWildcard(path.Base(m)):
		case matches(m, name):
			return true
		}
	}
	return false
}

// listed reports whether -x and -n take the name.
func (o *options) listed(name string, dir bool) bool {
	if inList(o.exclude, name, dir) {
		return false
	}
	return len(o.include) == 0 || inList(o.include, name, dir)
}

// wants reports whether the command takes the file f of an archive of the
// format format.
func (p *program) wants(f *rar.File, format rar.Format) bool {
	o := p.o
	name := strings.TrimSuffix(f.Name, "/")
	if !o.listed(name, f.Dir) {
		return false
	}
	if !p.wantsVersion(f) {
		return false
	}
	if !f.Dir && (o.smaller >= 0 && f.UnpackedSize >= o.smaller || o.larger >= 0 && f.UnpackedSize <= o.larger) {
		return false
	}
	if !p.inTime(p.zone(f.Modified, format)) {
		return false
	}
	if len(o.names) == 0 {
		return true
	}
	for _, m := range o.names {
		if len(m) > 1 {
			m = strings.TrimSuffix(m, "/")
		}
		if matches(m, name) || f.Version > 0 && matches(m, baseVersion(name)) {
			return true
		}
	}
	return false
}

// wantsVersion reports whether the command takes the file f. It takes an old
// copy only with -ver, or when a name names the version, and with -verN only
// the copies with that number.
func (p *program) wantsVersion(f *rar.File) bool {
	o := p.o
	switch o.command {
	case "l", "lt", "lb", "v", "vt", "vb", "d", "rn":
		return true
	}
	if o.hasVersions && o.versions > 0 && !f.Dir {
		return uint64(o.versions) == f.Version
	}
	if f.Version == 0 {
		return true
	}
	if o.hasVersions {
		return true
	}
	for _, m := range o.names {
		if m == f.Name {
			return true
		}
	}
	return false
}

// baseVersion returns the name without the number of its version.
func baseVersion(name string) string {
	i := strings.LastIndexByte(name, ';')
	if i > 0 && isDigits(name[i+1:]) {
		return name[:i]
	}
	return name
}
