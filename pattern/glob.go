package pattern

// This file ports the filename expansion of src/patterns.rs of brush-core,
// with the rules of bash: hidden files, globstar and GLOBIGNORE.

import (
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/vfs"
)

// GlobConfig holds what [Glob] needs from the shell.
type GlobConfig struct {
	// Namespace gives the files.
	Namespace vfs.Namespace
	// Dir is the working directory of the shell. It is absolute. A
	// relative pattern is read from it, and its matches stay relative.
	Dir string
	// Mode is the mode of the patterns. NoCase gives nocaseglob.
	Mode Mode
	// DotGlob lets a pattern match a name that starts with ".", as shopt
	// -s dotglob does. The names "." and ".." still need a "." in the
	// pattern.
	DotGlob bool
	// GlobStar makes "**" alone in a part of the path match any number of
	// directories, as shopt -s globstar does.
	GlobStar bool
	// MatchDots lets a pattern that starts with "." match "." and "..", as
	// shopt -u globskipdots does.
	MatchDots bool
	// Ignore holds the patterns of GLOBIGNORE. A match that one of them
	// matches is dropped.
	Ignore []string
}

// Glob returns the names of the files that the pattern pat matches, in the
// order of bash: each directory sorted by name, in the C locale, or all
// of them sorted when the pattern holds "**" with GlobStar. It
// returns nil when no file matches. A directory that cannot be read
// matches nothing, as in bash.
func Glob(pat string, cfg *GlobConfig) []string {
	g := &globber{cfg: cfg}
	parts := strings.Split(pat, "/")
	prefixes := []string{""}
	star := false
	if parts[0] == "" && len(parts) > 1 {
		prefixes = []string{"/"}
		parts = parts[1:]
	}
	for i, comp := range parts {
		last := i == len(parts)-1
		star = star || cfg.GlobStar && comp == "**"
		var next []string
		for _, prefix := range prefixes {
			next = g.component(next, prefix, comp, last)
		}
		prefixes = next
		if len(prefixes) == 0 {
			return nil
		}
	}
	if len(cfg.Ignore) > 0 {
		prefixes = g.ignore(prefixes)
	}
	// "**" with nothing before it gives the directory itself as "".
	prefixes = slices.DeleteFunc(prefixes, func(p string) bool { return p == "" })
	if star {
		// bash sorts the matches of a pattern with "**" as a whole.
		slices.Sort(prefixes)
	}
	if len(prefixes) == 0 {
		return nil
	}
	return prefixes
}

// globber expands one pattern.
type globber struct {
	cfg *GlobConfig
}

// component appends to out the paths that the part comp of a pattern gives
// after prefix. prefix is "" or ends with "/". A part that is not the last
// gives directories only, each with a "/" after it. An empty last part,
// from a pattern that ends with "/", gives the prefix.
func (g *globber) component(out []string, prefix, comp string, last bool) []string {
	switch {
	case comp == "":
		if last {
			return append(out, prefix)
		}
		return append(out, prefix+"/")
	case g.cfg.GlobStar && comp == "**":
		return g.globStar(out, prefix, last)
	case !HasMeta(comp, g.cfg.Mode):
		name := prefix + Unescape(comp)
		if last {
			if g.exists(name) {
				out = append(out, name)
			}
			return out
		}
		return append(out, name+"/")
	}
	p := Compile(comp, g.cfg.Mode)
	for _, name := range g.names(prefix, comp) {
		if !p.Match(name) {
			continue
		}
		if last {
			out = append(out, prefix+name)
		} else if g.isDir(prefix + name) {
			out = append(out, prefix+name+"/")
		}
	}
	return out
}

// names returns the names in the directory prefix that the part comp can
// match, sorted. A name that starts with "." is left out unless comp
// starts with a "." or DotGlob is set.
func (g *globber) names(prefix, comp string) []string {
	entries := g.readDir(prefix)
	dot := strings.HasPrefix(comp, ".") || strings.HasPrefix(comp, `\.`)
	var names []string
	if dot && g.cfg.MatchDots {
		names = append(names, ".", "..")
	}
	for _, e := range entries {
		name := e.Name()
		if name[0] == '.' && !dot && !g.cfg.DotGlob {
			continue
		}
		names = append(names, name)
	}
	return names
}

// globStar appends to out the paths that "**" gives after prefix: with
// last, every file and directory under prefix, and otherwise prefix and
// every directory under it, each with a "/" after it. It does not follow a
// symbolic link to a directory, as bash does not.
func (g *globber) globStar(out []string, prefix string, last bool) []string {
	if last {
		if prefix != "" {
			out = append(out, prefix)
		}
	} else {
		out = append(out, prefix)
	}
	for _, e := range g.readDir(prefix) {
		name := e.Name()
		if name[0] == '.' && !g.cfg.DotGlob {
			continue
		}
		path := prefix + name
		dir := e.IsDir()
		if last {
			out = append(out, path)
		}
		if dir {
			out = g.globStarUnder(out, path+"/", last)
		}
	}
	return out
}

// globStarUnder appends the paths under the directory prefix, as globStar
// does, without prefix itself when last is true.
func (g *globber) globStarUnder(out []string, prefix string, last bool) []string {
	if !last {
		out = append(out, prefix)
	}
	for _, e := range g.readDir(prefix) {
		name := e.Name()
		if name[0] == '.' && !g.cfg.DotGlob {
			continue
		}
		path := prefix + name
		if last {
			out = append(out, path)
		}
		if e.IsDir() {
			out = g.globStarUnder(out, path+"/", last)
		}
	}
	return out
}

// resolve returns the file system and the name of path, which is absolute
// or relative to the working directory. The empty path is the working
// directory.
func (g *globber) resolve(path string) (fs.FS, string, error) {
	if path == "" {
		path = "."
	}
	return g.cfg.Namespace.Resolve(vfs.Abs(g.cfg.Dir, path))
}

// readDir reads the directory prefix, sorted by name. It returns nil when
// the directory cannot be read.
func (g *globber) readDir(prefix string) []fs.DirEntry {
	fsys, name, err := g.resolve(prefix)
	if err != nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil
	}
	return entries
}

// exists reports whether path names a file, even a symbolic link that
// points nowhere.
func (g *globber) exists(path string) bool {
	fsys, name, err := g.resolve(path)
	if err != nil {
		return false
	}
	_, err = fs.Lstat(fsys, name)
	return err == nil
}

// isDir reports whether path names a directory, after symbolic links.
func (g *globber) isDir(path string) bool {
	fsys, name, err := g.resolve(path)
	if err != nil {
		return false
	}
	info, err := fs.Stat(fsys, name)
	return err == nil && info.IsDir()
}

// ignore drops the paths that a pattern of GLOBIGNORE matches, and the
// names "." and "..", as bash does when GLOBIGNORE is set.
func (g *globber) ignore(paths []string) []string {
	pats := make([]*Pattern, 0, len(g.cfg.Ignore))
	for _, s := range g.cfg.Ignore {
		if s != "" {
			pats = append(pats, Compile(s, g.cfg.Mode))
		}
	}
	out := paths[:0]
next:
	for _, path := range paths {
		base := strings.TrimSuffix(path, "/")
		if i := strings.LastIndexByte(base, '/'); i >= 0 {
			base = base[i+1:]
		}
		if base == "." || base == ".." {
			continue
		}
		for _, p := range pats {
			if p.Match(path) {
				continue next
			}
		}
		out = append(out, path)
	}
	return out
}
