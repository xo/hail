package zwrap

import (
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/cmp"
	"github.com/xo/hail/applets/diff"
)

// comparer runs cmp or diff on the outputs of decompressors.
type comparer struct {
	ctx context.Context
	inv *applet.Invocation
	// cmp is cmp or diff with its options.
	cmp tool
	// temp is the start of the name of a temporary file.
	temp string
}

// otherFile is the name of the file that is not the standard input when both
// files are compressed. A message of cmp shows it.
const otherFile = "/dev/fd/5"

// newComparer returns a comparer that runs cmp, or diff. The variables CMP
// and DIFF name another program. With empty true, an empty variable counts.
func newComparer(ctx context.Context, inv *applet.Invocation, isCmp, empty bool, name string) *comparer {
	c := &comparer{ctx: ctx, inv: inv, temp: tempDir(inv) + name}
	if isCmp {
		c.cmp = use(cmp.Cmp).from(inv, "CMP", empty)
	} else {
		c.cmp = use(diff.Diff).from(inv, "DIFF", empty)
	}
	return c
}

// plain compares the files a and b as they are.
func (c *comparer) plain(a, b string) int {
	return c.cmp.with(a, b).run(c.ctx, c.inv)
}

// one compares the output of t with a file. names holds the two names for
// cmp, and one of them or both are "-", which is the output of t. It returns
// the status of t and of cmp.
func (c *comparer) one(t tool, names ...string) (int, int) {
	src := start(c.ctx, c.inv, c.inv.Stdin, t, true)
	child := *c.inv
	child.Stdin = src
	status := c.cmp.with(names...).run(c.ctx, &child)
	return src.Close(), status
}

// two compares the outputs of t1 and t2, where the second is the standard
// input of cmp, as in the scripts of gzip and XZ Utils. With swap true, the
// first is, as in bzdiff. It returns the statuses of t1, t2 and cmp.
func (c *comparer) two(t1, t2 tool, swap bool) (int, int, int) {
	names := func(other string) []string {
		if swap {
			return []string{"-", other}
		}
		return []string{other, "-"}
	}
	if swap {
		t1, t2 = t2, t1
	}
	first := start(c.ctx, c.inv, c.inv.Stdin, t1, true)
	if c.cmp.shell != "" {
		// Another program sees only the files of the system.
		name, done, err := copyAll(c.inv, c.temp, first)
		packed := first.Close()
		if err != nil {
			complain(c.inv, "%s", applet.ErrorText(err))
			return packed, 0, 2
		}
		defer done()
		defer func() { _ = remove(c.inv, name) }()
		inv := *c.inv
		inv.Stdin = empty()
		sub := *c
		sub.inv = &inv
		packed2, status := sub.one(t2, names(name)...)
		return packed, packed2, status
	}
	second := start(c.ctx, c.inv, empty(), t2, true)
	child := *overlaid(c.inv, otherFile, func() io.Reader { return first })
	child.Stdin = second
	status := c.cmp.with(names(otherFile)...).run(c.ctx, &child)
	return first.Close(), second.Close(), status
}

// zipped reports whether zdiff decompresses the file name.
func zipped(name string) bool {
	return strings.Contains(name, ".gz") || strings.Contains(name, "-gz") ||
		hasAnySuffix(name, ".z", ".Z", "-z", "-Z", ".tgz", ".taz")
}

// cutSuffix returns name before its last "-" or ".", when only letters of
// the set come after that. Otherwise it returns "", as expr does in the
// scripts.
func cutSuffix(name, set string) string {
	i := strings.LastIndexAny(name, "-.")
	if i < 0 || strings.Trim(name[i+1:], set) != "" {
		return ""
	}
	return name[:i]
}

// diffHelp writes the help of the wrappers of cmp and diff.
func diffHelp(inv *applet.Invocation, isCmp bool) applet.Result {
	name := "diff"
	if isCmp {
		name = "cmp"
	}
	return help(inv, "compare files that can be compressed, or FILE1 with the same file without its suffix",
		"FILE1 [FILE2]", name)
}

// zdiff runs zdiff of gzip, and zcmp with isCmp.
func zdiff(ctx context.Context, inv *applet.Invocation, isCmp bool) applet.Result {
	args := inv.Args[1:]
	if isCmp {
		if len(args) > 0 && args[0] == "--help" {
			return diffHelp(inv, isCmp)
		}
		if len(args) > 0 && args[0] == "--version" {
			return version(inv)
		}
		// zcmp is a script that runs zdiff.
		inv = renamed(inv, "zdiff")
	}
	c := newComparer(ctx, inv, isCmp, true, "zdiff")
	var files, opts []string
	// need is a flag that waits for its value.
	need, ended := "", false
	for _, a := range args {
		switch {
		case need != "":
			opts = append(opts, need, a)
			need = ""
		case !ended && strings.HasPrefix(a, "--h"):
			return diffHelp(inv, isCmp)
		case !ended && strings.HasPrefix(a, "--v"):
			return version(inv)
		case !ended && a == "--":
			ended = true
		case !ended && isOneOf(a, "CDFISUWXx"):
			need = a
		case !ended && len(a) > 1 && a[0] == '-':
			opts = append(opts, a)
		case a == "":
			return failf(inv, 2, "empty file name")
		case len(files) == 2:
			return failf(inv, 2, "extra operand")
		default:
			files = append(files, a)
		}
	}
	if need != "" {
		return failf(inv, 2, ": option requires an argument -- '%s'", need)
	}
	if len(files) == 0 {
		return failf(inv, 2, "missing operand")
	}
	for _, name := range files {
		if name != "-" && !readable(inv, name) {
			return applet.Exit(2)
		}
	}
	c.cmp = c.cmp.with(append(opts, "--")...)
	var packed, packed2, status int
	switch a := files[0]; {
	case len(files) == 1 && !zipped(a):
		return failf(inv, 2, "unknown compressed file extension")
	case len(files) == 1:
		packed, status = c.one(gzipOut.with(a), "-", cutSuffix(a, "zZtga"))
	case a == "-" && files[1] == "-":
		packed, status = c.one(gzipPass.with("-"), "-", "-")
	case zipped(a) || a == "-":
		if b := files[1]; zipped(b) || b == "-" {
			packed, packed2, status = c.two(gzipPass.with(a), gzipPass.with(b), false)
		} else {
			packed, status = c.one(gzipPass.with(a), "-", b)
		}
	default:
		if b := files[1]; zipped(b) || b == "-" {
			packed, status = c.one(gzipPass.with(b), a, "-")
		} else {
			status = c.plain(a, b)
		}
	}
	if packed != 0 || packed2 != 0 {
		status = 2
	}
	return result(ctx, status)
}

// packing is a format that xzdiff knows by the suffix of a name.
type packing struct {
	// ends holds the suffixes that come after "." or "-", and others the
	// whole suffixes.
	ends, others []string
	tool         tool
}

// packings returns the formats of xzdiff. Each tool writes to its standard
// output with -cd.
func packings() []packing {
	outside := func(argv ...string) tool { return tool{argv: argv} }
	return []packing{
		{ends: []string{"xz", "lzma", "lz"}, others: []string{".txz", ".tlz"}, tool: use(xzPass.cmd, "--format=auto", "-qQ")},
		{ends: []string{"bz2"}, others: []string{".tbz", ".tbz2"}, tool: use(bzip2Pass.cmd)},
		{ends: []string{"z", "Z", "gz"}, others: []string{"_z", ".taz", ".tgz"}, tool: use(gzipFiles.cmd)},
		{ends: []string{"lzo"}, others: []string{".tzo"}, tool: outside("lzop")},
		{ends: []string{"zst"}, others: []string{".tzst"}, tool: outside("zstd", "-q")},
		{ends: []string{"lz4"}, tool: outside("lz4")},
	}
}

// xzPacking returns the tool for the file name, and false when its suffix is
// not one of a compressed file.
func xzPacking(name string) (tool, bool) {
	for _, p := range packings() {
		if hasAnySuffix(name, p.others...) {
			return p.tool, true
		}
		for _, s := range p.ends {
			if hasAnySuffix(name, "."+s, "-"+s) {
				return p.tool, true
			}
		}
	}
	return packings()[0].tool, false
}

// xzPlainName returns the name of the file that the compressed file name
// holds: without the suffix, or with .tar for a suffix such as .txz.
func xzPlainName(name string) string {
	switch {
	case strings.HasSuffix(name, "_z"):
		return strings.TrimSuffix(name, "_z")
	case hasAnySuffix(name, ".taz", ".tbz", ".tgz", ".tlz", ".txz"):
		return name[:len(name)-2] + "ar"
	case strings.HasSuffix(name, ".tbz2"), strings.HasSuffix(name, ".tzst"):
		return name[:len(name)-3] + "ar"
	case strings.HasSuffix(name, ".tzo"):
		return name[:len(name)-2] + "ar"
	}
	return cutSuffix(name, "abglmostxzZ24")
}

// xzdiff runs xzdiff of XZ Utils, and xzcmp with isCmp.
func xzdiff(ctx context.Context, inv *applet.Invocation, isCmp bool) applet.Result {
	c := newComparer(ctx, inv, isCmp, false, "xzdiff")
	files := inv.Args[1:]
	var opts []string
loop:
	for ; len(files) > 0; files = files[1:] {
		switch a := files[0]; {
		case strings.HasPrefix(a, "--h"):
			return diffHelp(inv, isCmp)
		case strings.HasPrefix(a, "--v"):
			return version(inv)
		case a == "--":
			files = files[1:]
			break loop
		case len(a) > 1 && a[0] == '-':
			opts = append(opts, a)
		default:
			break loop
		}
	}
	for _, name := range files {
		if name != "-" && !readable(inv, name) {
			return applet.Exit(2)
		}
	}
	c.cmp = c.cmp.with(append(opts, "--")...)
	var packed, packed2, status int
	switch len(files) {
	case 1:
		t, ok := xzPacking(files[0])
		if !ok {
			return failf(inv, 2, "%s: Unknown compressed file name suffix", files[0])
		}
		packed, status = c.one(t.with("-cd", "--", files[0]), "-", xzPlainName(files[0]))
	case 2:
		a, b := files[0], files[1]
		t1, zip1 := xzPacking(a)
		t2, zip2 := xzPacking(b)
		zip1, zip2 = zip1 || a == "-", zip2 || b == "-"
		t1, t2 = t1.with("-cdf", "--", a), t2.with("-cdf", "--", b)
		switch {
		case a == "-" && b == "-":
			packed, status = c.one(t1, "-", "-")
		case zip1 && zip2:
			packed, packed2, status = c.two(t1, t2, false)
		case zip1:
			packed, status = c.one(t1, "-", b)
		case zip2:
			packed, status = c.one(t2, a, "-")
		default:
			status = c.plain(a, b)
		}
	default:
		return failf(inv, 2, "Invalid number of operands; try '%s --help' for help", inv.ShortName())
	}
	for _, s := range []int{packed, packed2} {
		// The end by SIGPIPE only says that cmp has seen enough.
		if s != 0 && s != 128+int(applet.SIGPIPE) {
			status = 2
		}
	}
	return result(ctx, status)
}

// bzdiff runs bzdiff of bzip2, and bzcmp with isCmp.
func bzdiff(ctx context.Context, inv *applet.Invocation, isCmp bool) applet.Result {
	args := inv.Args[1:]
	name := "diff"
	if isCmp {
		name = "cmp"
	}
	if len(args) == 1 && args[0] == "--help" {
		return diffHelp(inv, isCmp)
	}
	if len(args) == 1 && args[0] == "--version" {
		return version(inv)
	}
	if v, ok := inv.Env.Lookup(strings.ToUpper(name)); ok {
		name = v
	}
	c := newComparer(ctx, inv, isCmp, true, "bzdiff.")
	var opts, files []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			opts = append(opts, applet.Fields(a)...)
			continue
		}
		if !regular(inv, a) {
			if res, ok := printf(inv, "%s: %s not found or not a regular file\n", inv.ShortName(), a); !ok {
				return res
			}
			return applet.Exit(1)
		}
		files = append(files, a)
	}
	c.cmp = c.cmp.with(opts...)
	isZip := func(name string) bool { return strings.HasSuffix(name, ".bz2") }
	var status int
	switch {
	case len(files) == 1:
		base := files[0]
		if len(base) > 3 && strings.HasSuffix(base, "bz2") {
			base = base[:len(base)-4]
		}
		_, status = c.one(bzip2Out.with(base+".bz2"), "-", base)
	case len(files) != 2:
		if res, ok := printf(inv, "Usage: %s [%s_options] file [file]\n", inv.ShortName(), name); !ok {
			return res
		}
		return applet.Exit(1)
	case isZip(files[0]) && isZip(files[1]):
		_, _, status = c.two(bzip2Pass.with(files[0]), bzip2Pass.with(files[1]), true)
	case isZip(files[0]):
		_, status = c.one(bzip2Pass.with(files[0]), "-", files[1])
	case isZip(files[1]):
		_, status = c.one(bzip2Pass.with(files[1]), files[0], "-")
	default:
		status = c.plain(files[0], files[1])
	}
	return result(ctx, status)
}
