package glob

// This file ports the filename expansion of src/patterns.rs of brush-core,
// with the rules of bash: glob_filename and glob_vector of
// lib/glob/glob.c, hidden files, globstar and GLOBIGNORE. bash expands the
// directory part of a pattern first, and then each name in it, and so
// does this file, so that "**" gives the names of bash, in the same
// number.

import (
	"io/fs"
	"strings"

	"github.com/xo/hail/pattern"
	"github.com/xo/hail/vfs"
)

// Config holds what [Expand] needs from the shell.
type Config struct {
	// Namespace gives the files.
	Namespace vfs.Namespace
	// Dir is the working directory of the shell. It is absolute. A
	// relative pattern is read from it, and its matches stay relative.
	Dir string
	// Mode is the mode of the patterns. pattern.NoCase gives nocaseglob.
	Mode pattern.Mode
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
	// Sort is the value of GLOBSORT, which orders the matches. Unset or
	// empty, it sorts them by name.
	Sort string
}

// Expand returns the names of the files that the pattern pat matches,
// sorted as GLOBSORT says, by name in the C locale by default. It returns
// nil when no file matches. A directory that cannot be read matches
// nothing, as in bash.
func Expand(pat string, cfg *Config) []string {
	g := &globber{cfg: cfg}
	var flags globFlags
	if cfg.GlobStar {
		flags |= gxGlobStar
	}
	names, ok := g.filename(pat, flags)
	if !ok || len(names) == 0 {
		return nil
	}
	if len(cfg.Ignore) > 0 {
		names = g.ignore(names)
		if len(names) == 0 {
			return nil
		}
	}
	g.sort(names)
	return names
}

// globFlags are the flags of glob_filename and glob_vector of bash.
type globFlags uint

// The flags.
const (
	// gxAllDirs gives every name under the directory, as "**" does.
	gxAllDirs globFlags = 1 << iota
	// gxNullDir is set when no directory comes before the pattern.
	gxNullDir
	// gxAddCurDir adds the directory itself to the names.
	gxAddCurDir
	// gxGlobStar is shopt globstar.
	gxGlobStar
	// gxRecurse is set when filename expands the directory part of a
	// pattern.
	gxRecurse
)

// globber expands one pattern.
type globber struct {
	cfg *Config
}

// filename returns the paths that pathname matches, as glob_filename of
// bash does: it expands the directory part first, and then the last part
// in each directory that it gives. The bool is false when a directory
// cannot be read, which bash tells apart from no match.
func (g *globber) filename(pathname string, flags globFlags) ([]string, bool) {
	slash := strings.LastIndexByte(pathname, '/')
	if slash >= 0 && g.cfg.Mode&pattern.ExtGlob != 0 {
		slash = dirScan(pathname)
	}
	dirName, file := "", pathname
	if slash >= 0 {
		dirName, file = pathname[:slash+1], pathname[slash+1:]
	}
	if dirName != "" && globPattern(dirName) {
		return g.underDirs(dirName, file, flags)
	}
	return g.onlyFile(dirName, file, flags)
}

// underDirs returns the paths that file matches in each directory that the
// pattern dirName matches. A run of "**/" counts as one, as in bash.
func (g *globber) underDirs(dirName, file string, flags globFlags) ([]string, bool) {
	d := dirName
	dflags := flags
	allStarStar, lastStarStar := false, false
	if flags&gxGlobStar != 0 && isStarStar(d, 0) {
		p, i := 0, 0
		for isStarStar(d, i) {
			p = i
			if i+2 == len(d) {
				break
			}
			i += 3
			for i < len(d) && d[i] == '/' {
				i++
			}
			if i == len(d) {
				break
			}
		}
		allStarStar = i == len(d)
		d = d[p:]
		dflags |= gxAllDirs | gxAddCurDir
	}
	dlen := len(d)
	if flags&gxGlobStar != 0 && !allStarStar {
		// A run of "/**/" at the end counts as one.
		dl, prev := dlen, dlen
		for dl >= 4 && d[dl-1] == '/' && d[dl-2] == '*' && d[dl-3] == '*' && d[dl-4] == '/' {
			prev = dl
			dl -= 3
		}
		lastStarStar = dl != dlen
		dlen = prev
	}
	if lastStarStar && dlen > 4 && file == "**" {
		// The "**" of file reads every directory again.
		dlen -= 3
	}
	if d[dlen-1] == '/' {
		dlen--
	}
	dirs, ok := g.filename(d[:dlen], dflags|gxRecurse)
	if !ok || len(dirs) == 0 {
		return nil, false
	}
	if allStarStar && file == "**" {
		// "**/**" reads the tree once.
		return g.onlyFile("", file, flags)
	}
	var out []string
	for _, dir := range dirs {
		dname := dir
		df := flags &^ (gxAllDirs | gxAddCurDir)
		if flags&gxGlobStar != 0 && file == "**" {
			df |= gxAllDirs | gxAddCurDir
		}
		if dname == "" && file != "" {
			df |= gxNullDir
			dname = "."
		}
		var names []string
		if allStarStar && df&gxNullDir == 0 && g.testDir(dname, true) == dirLink && g.testDir(dname, false) == dirOK {
			// "**" does not go into a symbolic link to a directory. The
			// link itself counts when file is empty.
			if file != "" {
				continue
			}
			names = []string{""}
		} else if names, ok = g.vector(file, dname, df); !ok {
			continue
		}
		if df&gxAllDirs != 0 && isStarStar(file, 0) {
			// The names of "**" hold their directory already.
			if df&gxNullDir != 0 && flags&gxNullDir == 0 && len(names) > 0 && names[0] == "" {
				// Under the working directory, "**" read everything at
				// once. A second pass would repeat it.
				n := 0
				for n < len(names) && names[n] == "" {
					n++
				}
				out = append(out, names[n:]...)
				break
			}
			out = append(out, names...)
			continue
		}
		out = append(out, joinDir(dir, names)...)
	}
	return out, true
}

// onlyFile returns the paths that file matches in the directory dirName,
// which holds no pattern. An empty file gives dirName.
func (g *globber) onlyFile(dirName, file string, flags globFlags) ([]string, bool) {
	if file == "" {
		return []string{dirName}, true
	}
	dirName = pattern.UnescapeChars(dirName, g.cfg.Mode)
	df := flags
	if dirName == "" {
		df |= gxNullDir
	}
	if flags&gxGlobStar != 0 && file == "**" {
		df |= gxAllDirs | gxAddCurDir
		if dirName == "" && flags&gxAllDirs == 0 {
			df &^= gxAddCurDir
		}
	}
	dir := dirName
	if dir == "" {
		dir = "."
	}
	names, ok := g.vector(file, dir, df)
	if !ok {
		return nil, false
	}
	if df&gxAllDirs != 0 {
		return names, true
	}
	return joinDir(dirName, names), true
}

// vector returns the names in the directory dir that pat matches, as
// glob_vector of bash does. With gxAllDirs, it returns every name under
// dir, each with dir before it. The bool is false when dir is not a
// directory that can be read.
func (g *globber) vector(pat, dir string, flags globFlags) ([]string, bool) {
	var out []string
	switch {
	case pat == "":
		if g.testDir(dir, false) != dirOK {
			return nil, false
		}
		out = append(out, "")
	case !globPattern(pat):
		if g.testDir(dir, false) != dirOK {
			return nil, false
		}
		name := pattern.UnescapeChars(pat, g.cfg.Mode)
		// The system needs to search dir to find "." or ".." in it,
		// though the path of vfs drops them.
		if g.exists(makePath(dir, name, false)) && (!isDotName(name) || g.searchable(dir)) {
			out = append(out, name)
		}
	default:
		names, ok := g.readDir(dir)
		if !ok {
			return nil, false
		}
		p := pattern.Compile(pat, g.cfg.Mode)
		for _, name := range names {
			if g.skipName(pat, name) {
				continue
			}
			if flags&gxAllDirs != 0 {
				sub := makePath(dir, name, flags&gxNullDir != 0)
				if g.testDir(sub, true) == dirOK {
					under, _ := g.vector(pat, sub, flags&^gxAddCurDir)
					out = append(out, under...)
				}
				out = append(out, sub)
				continue
			}
			if p.MatchName(name, !g.cfg.DotGlob) {
				out = append(out, name)
			}
		}
	}
	if flags&(gxAllDirs|gxAddCurDir) == gxAllDirs|gxAddCurDir {
		if flags&gxNullDir != 0 {
			out = append(out, "")
		} else {
			out = append(out, dir)
		}
	}
	return out, true
}

// isStarStar reports whether "**" is a whole part of the pattern p at the
// offset i: it is followed by "/" or by the end of p.
func isStarStar(p string, i int) bool {
	return i+1 < len(p) && p[i] == '*' && p[i+1] == '*' && (i+2 == len(p) || p[i+2] == '/')
}

// joinDir returns each of names with dir before it, as glob_dir_to_array
// of bash does. An empty name gives dir with a "/" after it.
func joinDir(dir string, names []string) []string {
	if dir == "" {
		return names
	}
	sep := "/"
	if strings.HasSuffix(dir, "/") {
		sep = ""
	}
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = dir + sep + name
	}
	return out
}

// makePath returns name in the directory dir, as sh_makepath of bash
// does. With nullDir, the directory "." adds nothing.
func makePath(dir, name string, nullDir bool) string {
	if nullDir && (dir == "." || dir == "./") {
		return name
	}
	if dir == "" {
		dir = "."
	}
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// globPattern reports whether p holds a special character of a pattern,
// as glob_pattern_p of bash does: "*", "?", a "[" with a "]" after it, or
// "+", "@" or "!" before "(". A character after a backslash is not
// special.
func globPattern(p string) bool {
	open := false
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '?', '*':
			return true
		case '[':
			open = true
		case ']':
			if open {
				return true
			}
		case '+', '@', '!':
			if i+1 < len(p) && p[i+1] == '(' {
				return true
			}
		case '\\':
			if i+1 == len(p) {
				return false
			}
			i++
		}
	}
	return false
}

// dirScan returns the offset of the last "/" of p that is not inside a
// form of extglob, or -1, as glob_dirscan of bash does.
func dirScan(p string) int {
	d := -1
	for i := 0; i < len(p); i++ {
		if isExtStart(p[i:]) {
			if end := patScan(p, i+2, len(p), 0); end >= 0 {
				if end == len(p) {
					break
				}
				i = end - 1
				continue
			}
			continue
		}
		if p[i] == '/' {
			d = i
		}
	}
	return d
}

// isExtStart reports whether p starts with a form of extglob: one of
// "*?+@!" before "(".
func isExtStart(p string) bool {
	return len(p) > 1 && isExtOp(p[0]) && p[1] == '('
}

// patScan scans p from the offset start, before end, for the ")" that
// closes a form of extglob, or with delim '|' for a "|" outside nested
// parentheses. It returns the offset after it, end when it reaches end,
// or -1, as glob_patscan of bash does.
func patScan(p string, start, end int, delim byte) int {
	if start == end {
		return -1
	}
	pnest, bnest := 0, 0
	bfirst := -1
	for s := start; s < len(p); s++ {
		if s >= end {
			return s
		}
		switch p[s] {
		case '\\':
			s++
		case '[':
			if bnest == 0 {
				bfirst = s + 1
				if bfirst < len(p) && (p[bfirst] == '!' || p[bfirst] == '^') {
					bfirst++
				}
				bnest++
			} else if s+1 < len(p) && (p[s+1] == ':' || p[s+1] == '.' || p[s+1] == '=') {
				if t, ok := subBracket(p, s+1); ok {
					s = t + 1
				}
			}
		case ']':
			if bnest > 0 && s != bfirst {
				bnest--
				bfirst = -1
			}
		case '(':
			if bnest == 0 {
				pnest++
			}
		case ')':
			if bnest == 0 {
				if pnest <= 0 {
					return s + 1
				}
				pnest--
			}
		case '|':
			if bnest == 0 && pnest == 0 && delim == '|' {
				return s + 1
			}
		}
	}
	return -1
}

// skipName reports whether the name of a file is left out before the
// pattern pat is tried on it, as skipname of bash does: "." and ".." with
// globskipdots, and a name that starts with "." unless pat does or
// dotglob is set.
func (g *globber) skipName(pat, name string) bool {
	if isExtStart(pat) {
		return g.extSkipName(pat, name)
	}
	dotPat := strings.HasPrefix(pat, ".") || strings.HasPrefix(pat, `\.`)
	switch {
	case !g.cfg.MatchDots && isDotName(name):
		return true
	case g.cfg.DotGlob && !dotPat && isDotName(name):
		return true
	case !g.cfg.DotGlob && name[0] == '.' && !dotPat:
		return true
	}
	return false
}

// extSkipName is skipName for a pattern that starts with a form of
// extglob: the name is left out when each of its patterns leaves it out,
// as extglob_skipname of bash does.
func (g *globber) extSkipName(pat, name string) bool {
	wild := pat[0] == '*' || pat[0] == '?'
	pp, se := 2, len(pat)
	pe := patScan(pat, pp, se, 0)
	if pe < 0 {
		return false
	}
	if pe == se && pat[pe-1] == ')' && !strings.Contains(pat[pp:], "|") {
		return g.skipName(pat[pp:pe-1], name)
	}
	r := true
	for {
		t := patScan(pat, pp, pe, '|')
		if t < 0 {
			break
		}
		sub := pat[pp : t-1]
		if pat[t-1] == ')' && isExtStart(pat[pp:]) {
			sub = pat[pp:]
		}
		if r = g.skipName(sub, name); !r {
			return false
		}
		pp = t
		if pp == pe {
			break
		}
	}
	if pp == se {
		return r
	}
	if wild && pe < se {
		return g.skipName(pat[pe:], name)
	}
	return true
}

// isDotName reports whether name is "." or "..".
func isDotName(name string) bool {
	return name == "." || name == ".."
}

// dirKind is what testDir finds.
type dirKind int

// The kinds.
const (
	dirOK dirKind = iota
	dirLink
	dirNone
)

// testDir reports whether path names a directory, after symbolic links,
// as glob_testdir of bash does. With noFollow, a symbolic link gives
// dirLink. The empty path names nothing.
func (g *globber) testDir(path string, noFollow bool) dirKind {
	if path == "" {
		return dirNone
	}
	fsys, name, err := g.resolve(path)
	if err != nil {
		return dirNone
	}
	var info fs.FileInfo
	if noFollow {
		info, err = fs.Lstat(fsys, name)
	} else {
		info, err = fs.Stat(fsys, name)
	}
	switch {
	case err != nil:
		return dirNone
	case info.Mode()&fs.ModeSymlink != 0:
		return dirLink
	case !info.IsDir():
		return dirNone
	}
	return dirOK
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

// readDir returns the names in the directory dir, with "." and "..", as
// readdir gives them to bash. The bool is false when dir cannot be read.
func (g *globber) readDir(dir string) ([]string, bool) {
	fsys, name, err := g.resolve(dir)
	if err != nil {
		return nil, false
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, false
	}
	names := make([]string, 0, len(entries)+2)
	names = append(names, ".", "..")
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, true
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

// searchable reports whether the user can search the directory dir.
func (g *globber) searchable(dir string) bool {
	fsys, name, err := g.resolve(dir)
	return err == nil && vfs.Access(fsys, name, vfs.AccessExec) == nil
}

// ignore drops the paths that a pattern of GLOBIGNORE matches, and the
// names "." and "..", as bash does when GLOBIGNORE is set. A "*" of
// GLOBIGNORE does not match a "/".
func (g *globber) ignore(paths []string) []string {
	pats := make([]*pattern.Pattern, 0, len(g.cfg.Ignore))
	for _, s := range g.cfg.Ignore {
		if s != "" {
			pats = append(pats, pattern.Compile(s, g.cfg.Mode))
		}
	}
	out := paths[:0]
next:
	for _, path := range paths {
		base := path
		if i := strings.LastIndexByte(path, '/'); i >= 0 && i+1 < len(path) {
			base = path[i+1:]
		}
		if isDotName(base) {
			continue
		}
		for _, p := range pats {
			if p.MatchPath(path) {
				continue next
			}
		}
		out = append(out, path)
	}
	return out
}

// isExtOp reports whether c starts a form of extglob before "(". It is the
// function of the same name in package pattern, which keeps it
// unexported.
func isExtOp(c byte) bool {
	return c == '?' || c == '*' || c == '+' || c == '@' || c == '!'
}

// subBracket returns the offset of the ".]", "=]" or ":]" that closes the
// collating symbol, the equivalence class or the character class whose
// delimiter is at the offset j of p, and whether one closes it. It is the
// function of the same name in package pattern, which keeps it
// unexported.
func subBracket(p string, j int) (int, bool) {
	delim := p[j]
	for k := j + 1; k < len(p); k++ {
		if p[k] == delim && k+1 < len(p) && p[k+1] == ']' {
			return k, true
		}
		if delim != '.' && p[k] == ']' {
			return 0, false
		}
	}
	return 0, false
}
