// Package du is the applet du, which follows du of GNU coreutils (D47,
// D51). It walks each tree with directories that are open (D56).
package du

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/blocks"
	dt "github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Du is the applet du.
var Du = &applet.Command{Name: "du", Run: run}

// Which time --time shows.
const (
	timeNone = iota
	timeMtime
	timeAtime
	timeCtime
)

// counter holds the options and the state of one run of du.
type counter struct {
	inv       *applet.Invocation
	out       *bufio.Writer
	names     *quotestyle.Quoter
	all       bool
	apparent  bool
	inodes    bool
	links     bool
	separate  bool
	maxDepth  int
	threshold int64
	size      blocks.Size
	end       byte
	time      int
	style     string
	loc       *time.Location
	excludes  []string
	follow    walk.Follow
	oneFS     bool
	// hashAll is true when du counts each file once, and not only each
	// file with more than one link: with more than one operand, and with
	// -L.
	hashAll bool
	// seen holds the device and the inode of each directory, and of each
	// file with more than one link, that du counted.
	seen map[[2]uint64]bool
	// stack holds the sum of each directory that the walk is in, by depth.
	stack []sum
	ok    bool
}

// sum is what du counts for a file or a tree: its size, or its number of
// inodes, and its latest time.
type sum struct {
	n    uint64
	time time.Time
}

// add adds t to s.
func (s *sum) add(t sum) {
	s.n += t.n
	if t.time.After(s.time) {
		s.time = t.time
	}
}

// run runs du.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &counter{inv: inv, maxDepth: -1, end: '\n', seen: map[[2]uint64]bool{}, ok: true}
	c.size = blocks.FromEnv(inv, "DU_BLOCK_SIZE", 1024)
	var sizeErr error
	var sizeText string
	setSize := func(sz blocks.Size) func(*ox.Context) {
		return func(*ox.Context) { c.size, sizeErr = sz, nil }
	}
	var summarize, derefArgs, total bool
	var depthText, thresholdText, files0 string
	var depthSet, thresholdSet, files0Set bool
	var styleText string
	var styleSet bool
	var excludeFrom []string
	timeWords := []string{"atime", "access", "use", "ctime", "status"}
	timeValues := []int{timeAtime, timeAtime, timeAtime, timeCtime, timeCtime}
	setTime := func(_ *ox.Context, s string) error {
		if s == "" && !argmatch.HasValue(inv.Args[1:], "time") {
			c.time = timeMtime
			return nil
		}
		i := argmatch.Match(s, timeWords, timeValues)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--time", s, i, timeWords, timeValues)
		}
		c.time = timeValues[i]
		return nil
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "show the disk usage of each FILE, and of each directory under it",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Hook("null", "end each line with a NUL, not a newline", func(*ox.Context) { c.end = 0 }, ox.Short("0")).
			Bool("all", "show each file, not only the directories", ox.Short("a"), ox.Bind(&c.all)).
			Bool("apparent-size", "count the sizes of the files, not the disk that they use", ox.Short("A"), ox.Bind(&c.apparent)).
			Var("block-size", "show sizes in blocks of SIZE", ox.HookT, ox.Short("B"), ox.Spec("SIZE"), ox.Default(func(_ *ox.Context, s string) {
				sizeText = s
				c.size, sizeErr = blocks.Parse(s)
			})).
			Hook("bytes", "same as --apparent-size --block-size=1", func(*ox.Context) {
				c.apparent = true
				c.size, sizeErr = blocks.Size{Block: 1, Base: 1024}, nil
			}, ox.Short("b")).
			Bool("total", "show a grand total", ox.Short("c"), ox.Bind(&total)).
			Bool("dereference-args", "follow a symbolic link on the command line", ox.Short("D"), ox.Bind(&derefArgs)).
			String("max-depth", "show a total only for a directory N or fewer levels below the command line", ox.Short("d"), ox.Spec("N"), ox.BindSet(&depthText, &depthSet)).
			String("files0-from", "count the files whose names, ended by NULs, are in the file F", ox.Spec("F"), ox.BindSet(&files0, &files0Set)).
			Hook("H", "same as --dereference-args", func(*ox.Context) { c.follow = walk.Physical; derefArgs = true }, ox.Short("H"), ox.ShortOnly()).
			Hook("human-readable", "show sizes with a suffix, as 1K, 234M and 2G", setSize(blocks.Size{Block: 1, Human: true, Base: 1024}), ox.Short("h")).
			Bool("inodes", "count inodes, not sizes", ox.Bind(&c.inodes)).
			Hook("k", "same as --block-size=1K", setSize(blocks.Size{Block: 1024, Base: 1024}), ox.Short("k"), ox.ShortOnly()).
			Hook("dereference", "follow each symbolic link", func(*ox.Context) { c.follow = walk.Logical }, ox.Short("L")).
			Bool("count-links", "count each hard link of a file", ox.Short("l"), ox.Bind(&c.links)).
			Hook("m", "same as --block-size=1M", setSize(blocks.Size{Block: 1 << 20, Base: 1024}), ox.Short("m"), ox.ShortOnly()).
			Hook("no-dereference", "follow no symbolic link (the default)", func(*ox.Context) { c.follow = walk.Physical; derefArgs = false }, ox.Short("P")).
			Bool("separate-dirs", "do not count the subdirectories in the total of a directory", ox.Short("S"), ox.Bind(&c.separate)).
			Hook("si", "like -h, but with powers of 1000", setSize(blocks.Size{Block: 1, Human: true, Base: 1000})).
			Bool("summarize", "show only a total for each FILE", ox.Short("s"), ox.Bind(&summarize)).
			String("threshold", "skip an entry smaller than SIZE, or with a negative SIZE, larger", ox.Short("t"), ox.Spec("SIZE"), ox.BindSet(&thresholdText, &thresholdSet)).
			Var("time", "show the latest time of the last change of the data, or of WORD: atime, access, use, ctime or status", ox.HookT, ox.Default(setTime), ox.OptionalValue("WORD")).
			String("time-style", "show times in STYLE: full-iso, long-iso, iso or +FORMAT", ox.Spec("STYLE"), ox.BindSet(&styleText, &styleSet)).
			Array("exclude-from", "skip the files that match a pattern in FILE", ox.Short("X"), ox.Spec("FILE"), ox.Bind(&excludeFrom)).
			Array("exclude", "skip the files that match PATTERN", ox.Spec("PATTERN"), ox.Bind(&c.excludes)).
			Bool("one-file-system", "skip a directory on another file system", ox.Short("x"), ox.Bind(&c.oneFS)),
	})
	if !ok {
		return res
	}
	if sizeErr != nil {
		name := flagName(inv.Args[1:], "--block-size", 'B')
		switch {
		case errors.Is(sizeErr, blocks.ErrTooLarge):
			inv.Errorf("%s argument %s too large", name, inv.Quote(sizeText))
		case errors.Is(sizeErr, blocks.ErrSuffix):
			inv.Errorf("invalid suffix in %s argument %s", name, inv.Quote(sizeText))
		default:
			inv.Errorf("invalid %s argument %s", name, inv.Quote(sizeText))
		}
		return applet.Exit(1)
	}
	c.size = c.size.Localize(inv)
	if c.inodes && c.apparent {
		inv.Errorf("warning: options --apparent-size and -b are ineffective with --inodes")
	}
	if depthSet {
		n, err := strconv.ParseUint(depthText, 10, 31)
		if err != nil {
			return inv.Usage(1, "invalid maximum depth %s", inv.Quote(depthText))
		}
		c.maxDepth = int(n)
	}
	if summarize {
		switch {
		case c.all:
			return inv.Usage(1, "cannot both summarize and show all entries")
		case depthSet && c.maxDepth == 0:
			inv.Errorf("warning: summarizing is the same as using --max-depth=0")
		case depthSet:
			return inv.Usage(1, "warning: summarizing conflicts with --max-depth=%d", c.maxDepth)
		}
		c.maxDepth = 0
	}
	if thresholdSet {
		v, ok := threshold(thresholdText)
		if !ok {
			name := flagName(inv.Args[1:], "--threshold", 't')
			if thresholdText == "-0" {
				name = "--threshold"
			}
			inv.Errorf("invalid %s argument %s", name, inv.Quote(thresholdText))
			return applet.Exit(1)
		}
		c.threshold = v
	}
	if c.time != timeNone {
		style, ok := c.timeStyle(styleText, styleSet)
		if !ok {
			return inv.Usage(1, "")
		}
		c.style = style
		c.loc = inv.Zone()
	}
	for _, f := range excludeFrom {
		data, err := readFile(inv, f, 1<<24)
		if err != nil {
			inv.Errorf("%s: %s", inv.QuoteFile(f), applet.ErrorText(err))
			return applet.Exit(1)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if line != "" {
				c.excludes = append(c.excludes, line)
			}
		}
	}
	if files0Set {
		if len(ops) > 0 {
			inv.Errorf("extra operand %s", inv.QuoteAlways(ops[0]))
			_, _ = io.WriteString(inv.Stderr, "file operands cannot be combined with --files0-from\n")
			return inv.Usage(1, "")
		}
		names, ok := c.files0(files0)
		if !ok && len(names) == 0 {
			return applet.Exit(1)
		}
		ops = names
	} else if len(ops) == 0 {
		ops = []string{"."}
	}
	c.hashAll = len(ops) > 1 || files0Set || c.follow == walk.Logical
	rootFollow := c.follow
	if derefArgs && rootFollow == walk.Physical {
		rootFollow = walk.CommandLine
	}
	c.out = bufio.NewWriter(inv.Stdout)
	c.names = quotestyle.Output(inv, c.end == 0)
	var grand sum
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		if p == "" {
			c.out.Flush()
			inv.Errorf("invalid zero-length file name")
			c.ok = false
			continue
		}
		grand.add(c.tree(ctx, p, rootFollow))
	}
	if total {
		c.line(grand, "total")
	}
	if err := c.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if !c.ok {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// flagName returns long when the last of the flags long and -short in args
// is long, and -short otherwise, for a message about the value of the flag.
func flagName(args []string, long string, short byte) string {
	name := "-" + string(short)
	for _, a := range args {
		if a == "--" {
			break
		}
		f, _, _ := strings.Cut(a, "=")
		switch {
		case len(f) > 3 && strings.HasPrefix(long, f):
			name = long
		case len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.IndexByte(a, short) > 0:
			name = "-" + string(short)
		}
	}
	return name
}

// threshold reads the SIZE of --threshold: bytes, with a suffix, and a
// minus for at most SIZE. It refuses -0.
func threshold(s string) (int64, bool) {
	neg := strings.HasPrefix(s, "-")
	v, err := num.Parse(strings.TrimPrefix(s, "-"), "kKmMGTPEZYRQ0")
	if err != nil || v > 1<<63-1 || neg && v == 0 || strings.HasPrefix(s, "--") {
		return 0, false
	}
	if neg {
		return -int64(v), true
	}
	return int64(v), true
}

// timeStyle returns the format of the time of --time: the style s of
// --time-style when set is true, else TIME_STYLE, else long-iso. It writes
// the error of a style that is not valid and returns false.
func (c *counter) timeStyle(s string, set bool) (string, bool) {
	inv := c.inv
	if !set {
		var ok bool
		// TIME_STYLE=locale, as ls takes it, is the default of du. An
		// empty TIME_STYLE is an error.
		if s, ok = inv.Env.Lookup("TIME_STYLE"); !ok || s == "locale" {
			s = "long-iso"
		}
		// In the C locale, a style posix-STYLE is STYLE.
		for strings.HasPrefix(s, "posix-") {
			s = s[len("posix-"):]
		}
	}
	if strings.HasPrefix(s, "+") {
		f, _, _ := strings.Cut(s[1:], "\n")
		return f, true
	}
	words := []string{"full-iso", "long-iso", "iso"}
	formats := []string{"%Y-%m-%d %H:%M:%S.%N %z", "%Y-%m-%d %H:%M", "%Y-%m-%d"}
	i := argmatch.Match(s, words, nil)
	if i < 0 {
		what := "invalid"
		if i == -2 {
			what = "ambiguous"
		}
		inv.Errorf("%s argument %s for %s", what, inv.Quote(s), inv.Quote("time style"))
		_, _ = io.WriteString(inv.Stderr, "Valid arguments are:\n  - full-iso\n  - long-iso\n  - iso\n  - +FORMAT (e.g., +%H:%M) for a 'date'-style format\n")
		return "", false
	}
	return formats[i], true
}

// readFile reads the file p, up to limit bytes.
func readFile(inv *applet.Invocation, p string, limit int64) ([]byte, error) {
	var r io.Reader = inv.Stdin
	if p != "-" {
		f, err := inv.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	}
	buf, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > limit {
		return nil, errors.New("file too large")
	}
	return buf, nil
}

// files0 reads the names of --files0-from=f. It reports false when a name
// was not valid.
func (c *counter) files0(f string) ([]string, bool) {
	inv := c.inv
	data, err := readFile(inv, f, 1<<26)
	if err != nil {
		inv.Errorf("cannot open %s for reading: %s", inv.QuoteAlways(f), applet.ErrorText(err))
		c.ok = false
		return nil, false
	}
	var names []string
	ok := true
	parts := strings.Split(string(data), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	for i, name := range parts {
		switch {
		case name == "":
			inv.Errorf("%s:%d: invalid zero-length file name", inv.QuoteFile(f), i+1)
			ok, c.ok = false, false
		case f == "-" && name == "-":
			inv.Errorf("when reading file names from standard input, no file name of %s allowed", inv.QuoteAlways("-"))
			ok, c.ok = false, false
		default:
			names = append(names, name)
		}
	}
	return names, ok
}

// excluded reports whether the file p matches a pattern of --exclude.
func (c *counter) excluded(p string) bool {
	base := path.Base(p)
	for _, pat := range c.excludes {
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
		if ok, _ := path.Match(pat, base); ok {
			return true
		}
	}
	return false
}

// count returns what du counts for the file of info alone.
func (c *counter) count(info fs.FileInfo) sum {
	st, ok := vfs.StatOf(info)
	var s sum
	switch {
	case c.inodes:
		s.n = 1
	case c.apparent && info.IsDir():
	case c.apparent:
		s.n = uint64(max(info.Size(), 0))
	case ok:
		s.n = uint64(st.Blocks) * 512
	default:
		s.n = uint64(max(info.Size(), 0))
	}
	switch c.time {
	case timeMtime:
		s.time = info.ModTime()
	case timeAtime:
		if ok {
			s.time = st.Atime
		}
	case timeCtime:
		if ok {
			s.time = st.Ctime
		}
	}
	return s
}

// duplicate reports whether du counted the file of info already, and
// records it.
func (c *counter) duplicate(info fs.FileInfo) bool {
	key, nlink, ok := vfs.FileID(info)
	if !ok || !info.IsDir() && (c.links || nlink < 2 && !c.hashAll) {
		return false
	}
	if c.seen[key] {
		return true
	}
	c.seen[key] = true
	return false
}

// shown reports whether du shows a line for s: the threshold passes.
func (c *counter) shown(s sum) bool {
	switch {
	case c.threshold > 0:
		return s.n >= uint64(c.threshold)
	case c.threshold < 0:
		return s.n <= uint64(-c.threshold)
	}
	return true
}

// line writes the line of s with the text name, the quoted name of a file or
// "total".
func (c *counter) line(s sum, name string) {
	if c.inodes && !c.size.Human {
		c.out.WriteString(strconv.FormatUint(s.n, 10))
	} else {
		c.out.WriteString(c.size.Format(s.n))
	}
	c.out.WriteByte('\t')
	if c.time != timeNone {
		t, err := dt.String(s.time.In(c.loc), c.style)
		if err != nil {
			t = strconv.FormatInt(s.time.Unix(), 10)
		}
		c.out.WriteString(t)
		c.out.WriteByte('\t')
	}
	c.out.WriteString(name)
	c.out.WriteByte(c.end)
}

// tree counts the tree at p, and shows its lines. It returns its sum.
func (c *counter) tree(ctx context.Context, p string, follow walk.Follow) sum {
	if follow == walk.CommandLine && c.follow == walk.Logical {
		follow = walk.Logical
	}
	if c.follow == walk.Logical {
		follow = walk.Logical
	}
	c.stack = c.stack[:0]
	var result sum
	_ = walk.Walk(ctx, c.inv, p, walk.Options{Follow: follow, Post: true, OneFS: c.oneFS}, func(e *walk.Entry) error {
		if e.Err != nil && !e.Post {
			c.out.Flush()
			c.inv.Errorf("cannot access %s: %s", c.inv.QuoteAlways(e.Path), applet.ErrorText(e.Err))
			c.ok = false
			return nil
		}
		if !e.Post && (e.Depth == 0 && follow != walk.Physical || follow == walk.Logical) && e.Info.Mode()&fs.ModeSymlink != 0 {
			// The link names no file. GNU du gives no reason.
			c.out.Flush()
			c.inv.Errorf("cannot access %s", c.inv.QuoteAlways(e.Path))
			c.ok = false
			return nil
		}
		if e.Depth > 0 && c.excluded(e.Path) || e.Depth == 0 && len(c.excludes) > 0 && c.excluded(e.Path) {
			return walk.SkipDir
		}
		if !e.Post {
			if c.duplicate(e.Info) {
				return walk.SkipDir
			}
			s := c.count(e.Info)
			if e.Info.IsDir() {
				c.stack = append(c.stack, s)
				return nil
			}
			c.file(e, s)
			if e.Depth == 0 {
				result = s
			}
			return nil
		}
		if e.Err != nil {
			c.out.Flush()
			c.inv.Errorf("cannot read directory %s: %s", c.inv.QuoteAlways(e.Path), applet.ErrorText(e.Err))
			c.ok = false
		}
		if len(c.stack) == 0 {
			return nil
		}
		s := c.stack[len(c.stack)-1]
		c.stack = c.stack[:len(c.stack)-1]
		if c.maxDepth < 0 || e.Depth <= c.maxDepth {
			if c.shown(s) {
				c.line(s, c.names.Name(e.Path))
			}
		}
		if len(c.stack) > 0 {
			if c.separate {
				// -S keeps the size of a subdirectory out of the total
				// of its parent, but not its latest time.
				c.stack[len(c.stack)-1].add(sum{time: s.time})
			} else {
				c.stack[len(c.stack)-1].add(s)
			}
		}
		if e.Depth == 0 {
			result = s
		}
		return nil
	})
	return result
}

// file counts the file of e, which is not a directory, whose count is s.
func (c *counter) file(e *walk.Entry, s sum) {
	if len(c.stack) > 0 {
		c.stack[len(c.stack)-1].add(s)
	}
	if (c.all || e.Depth == 0) && (c.maxDepth < 0 || e.Depth <= c.maxDepth) && c.shown(s) {
		c.line(s, c.names.Name(e.Path))
	}
}
