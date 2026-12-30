// Package whereis is the applet whereis, which follows whereis of util-linux
// 2.42.4 (D47, D51, W327). It finds the program, the manual pages and the
// sources of a command, by the names in the folders that hold them.
//
// The folders are those that a system has for them, and those of PATH and
// MANPATH. dirs.go lists them for each system. Three things differ from
// util-linux:
//
//   - The names of a folder come in their order. util-linux takes them as the
//     system gives them.
//   - A folder of MANPATH also stands for the folders man* in it, because it
//     holds the pages there. util-linux reads only the folder itself.
//   - An empty name finds nothing. util-linux finds every folder of manuals.
package whereis

import (
	"bufio"
	"context"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Whereis is the applet whereis.
var Whereis = &applet.Command{Name: "whereis", Run: run}

// kind is a kind of file that whereis finds.
type kind uint8

const (
	binaries kind = 1 << iota
	manuals
	sources

	everything = binaries | manuals | sources
)

// folder is a folder to search.
type folder struct {
	kind kind
	path string
}

// searcher holds the state of one command line.
type searcher struct {
	ctx  context.Context
	inv  *applet.Invocation
	out  *bufio.Writer
	goos string
	// folders holds the folders, in the order of the search.
	folders []folder
	// want holds the kinds to search for the next names. fresh is true when
	// a flag -b, -m or -s after a name starts a new set.
	want  kind
	fresh bool
	// glob is -g, and unusual is -u.
	glob, unusual bool
	// exts holds the extensions of programs on Windows.
	exts []string
}

// spec returns the flags for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "find the program, the manual pages and the sources of a command",
		Operands: "[-BMS DIR... -f] NAME...",
		Flags: ox.Flags().
			Bool("binaries", "find programs", ox.Short("b"), ox.ShortOnly()).
			String("binary-dirs", "find programs in the folders DIR", ox.Short("B"), ox.ShortOnly(), ox.Spec("DIR...")).
			Bool("manuals", "find manual pages and pages of info", ox.Short("m"), ox.ShortOnly()).
			String("manual-dirs", "find manual pages in the folders DIR", ox.Short("M"), ox.ShortOnly(), ox.Spec("DIR...")).
			Bool("sources", "find sources", ox.Short("s"), ox.ShortOnly()).
			String("source-dirs", "find sources in the folders DIR", ox.Short("S"), ox.ShortOnly(), ox.Spec("DIR...")).
			Bool("end", "end the folders DIR", ox.Short("f"), ox.ShortOnly()).
			Bool("unusual", "write only the names with more than one file", ox.Short("u"), ox.ShortOnly()).
			Bool("glob", "read the names as patterns", ox.Short("g"), ox.ShortOnly()).
			Bool("list", "list the folders", ox.Short("l"), ox.ShortOnly()),
	}
}

// run runs whereis. The flags and the names act in their order, so whereis
// reads them itself.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 0 {
		return inv.Usage(1, "not enough arguments")
	}
	switch args[0] {
	case "-h", "--help":
		c := *inv
		c.Args = []string{inv.Args[0], "--help"}
		_, res, _ := c.Parse(spec())
		return res
	case "-V", "--version":
		inv.WriteVersion()
		return applet.Exit(0)
	}
	s := &searcher{ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout), goos: runtime.GOOS, want: everything}
	if s.goos == "windows" {
		s.exts = vfs.PathExts(inv.Env.Get("PATHEXT"))
	}
	res := s.run(args)
	if err := s.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return res
}

// run reads the arguments.
func (s *searcher) run(args []string) applet.Result {
	s.addDefaults(everything)
	s.fresh = true
	// open is true after -B, -M or -S, until -f.
	open := false
	for i := 0; i < len(args); i++ {
		if s.ctx.Err() != nil {
			return applet.Canceled(s.ctx)
		}
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			s.find(a)
			s.fresh = true
			continue
		}
		if len(a) == 1 || a[1] == '-' {
			return s.bad()
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 'b':
				s.choose(binaries)
			case 'm':
				s.choose(manuals)
			case 's':
				s.choose(sources)
			case 'u':
				s.unusual = true
			case 'g':
				s.glob = true
			case 'f':
				open = false
			case 'l':
				s.list()
			case 'B', 'M', 'S':
				if j+1 < len(a) {
					return s.bad()
				}
				k := map[byte]kind{'B': binaries, 'M': manuals, 'S': sources}[c]
				s.folders = slices.DeleteFunc(s.folders, func(f folder) bool { return f.kind == k })
				for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					s.add(k, args[i])
				}
				open = true
			default:
				return s.bad()
			}
		}
	}
	if open {
		_ = s.out.Flush()
		s.inv.Errorf("option -f is missing")
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// bad writes the message of a usage error.
func (s *searcher) bad() applet.Result {
	_ = s.out.Flush()
	return s.inv.Usage(1, "bad usage")
}

// choose adds k to the kinds to search, or starts a new set with it.
func (s *searcher) choose(k kind) {
	if s.fresh {
		s.want, s.fresh = 0, false
	}
	s.want |= k
}

// add adds the folder p, when it is a folder that is not there yet.
func (s *searcher) add(k kind, p string) {
	if fi, err := s.inv.Stat(p); err != nil || !fi.IsDir() {
		return
	}
	if q, err := s.inv.PhysicalPath(p, true); err == nil {
		p = q
	}
	if f := (folder{k, p}); !slices.Contains(s.folders, f) {
		s.folders = append(s.folders, f)
	}
}

// addAll adds the folders that the names list gives. A name that ends with
// /* stands for each folder in it, and one with a star before that for the
// folders whose names fit.
func (s *searcher) addAll(k kind, list []string) {
	for _, p := range list {
		dir, last := path.Split(p)
		if !strings.Contains(last, "*") {
			s.add(k, p)
			continue
		}
		for _, name := range s.names(dir) {
			if ok, err := path.Match(last, name); err == nil && ok {
				s.add(k, dir+name)
			}
		}
	}
}

// addDefaults adds the folders of the system, of PATH and of MANPATH.
func (s *searcher) addDefaults(k kind) {
	d := dirsOf(s.goos)
	if k&binaries != 0 {
		s.addAll(binaries, d.binaries)
		list := s.inv.Env.Get("PATH")
		if s.goos == "windows" {
			list = vfs.HostMSYS().ShellList(list)
		}
		for p := range strings.SplitSeq(list, ":") {
			if p != "" {
				s.add(binaries, p)
			}
		}
	}
	if k&manuals != 0 {
		for p := range strings.SplitSeq(s.inv.Env.Get("MANPATH"), ":") {
			if p != "" {
				s.addAll(manuals, []string{p, strings.TrimSuffix(p, "/") + "/man*"})
			}
		}
		s.addAll(manuals, d.manuals)
	}
	if k&sources != 0 {
		s.addAll(sources, d.sources)
	}
}

// names returns the names in the folder p, in their order. A folder that
// whereis cannot read has none.
func (s *searcher) names(p string) []string {
	fsys, rel, err := s.inv.Resolve(p)
	if err != nil {
		return nil
	}
	list, _ := fs.ReadDir(fsys, rel)
	names := make([]string, len(list))
	for i, e := range list {
		names[i] = e.Name()
	}
	return names
}

// list writes the folders of every kind, for -l.
func (s *searcher) list() {
	for _, f := range s.folders {
		label := map[kind]string{binaries: "bin", manuals: "man", sources: "src"}[f.kind]
		_, _ = s.out.WriteString(label + ": " + quotestyle.Terminal(s.inv, 1, f.path) + "\n")
	}
}

// find finds the files of the command name, and writes them.
func (s *searcher) find(name string) {
	name = name[strings.LastIndexByte(name, '/')+1:]
	var found []string
	if name != "" {
		for _, f := range s.folders {
			if s.ctx.Err() != nil {
				return
			}
			if f.kind&s.want == 0 {
				continue
			}
			for _, file := range s.names(f.path) {
				if s.fits(f.kind, name, file) {
					found = append(found, strings.TrimSuffix(f.path, "/")+"/"+file)
				}
			}
		}
	}
	if s.unusual && len(found) < 2 {
		return
	}
	_, _ = s.out.WriteString(quotestyle.Terminal(s.inv, 1, name) + ":")
	for _, p := range found {
		_, _ = s.out.WriteString(" " + quotestyle.Terminal(s.inv, 1, p))
	}
	_ = s.out.WriteByte('\n')
}

// packed holds the ends of the names of manual pages that a program made
// smaller.
var packed = []string{".gz", ".bz2", ".xz", ".zst", ".lzma", ".Z"}

// fits reports whether file is a file of the kind k of the command name.
//
// A program has the name of the command. A page and a source can have one
// extension after it, a page can have one of packed after that, and a source
// can have "s." of SCCS before it.
func (s *searcher) fits(k kind, name, file string) bool {
	if s.glob {
		return pattern.Match(name, file, 0)
	}
	if file == name {
		return true
	}
	switch k {
	case binaries:
		for _, ext := range s.exts {
			if strings.EqualFold(file, name+ext) || strings.EqualFold(file, name) {
				return true
			}
		}
		return false
	case manuals:
		for _, ext := range packed {
			if short, ok := strings.CutSuffix(file, ext); ok {
				if hasOneExt(short, name) {
					return true
				}
				break
			}
		}
	case sources:
		if short, ok := strings.CutPrefix(file, "s."); ok && (short == name || hasOneExt(short, name)) {
			return true
		}
	}
	return hasOneExt(file, name)
}

// hasOneExt reports whether file is name with one extension after it.
func hasOneExt(file, name string) bool {
	ext, ok := strings.CutPrefix(file, name+".")
	return ok && !strings.Contains(ext, ".")
}
