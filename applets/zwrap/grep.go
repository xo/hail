package zwrap

import (
	"bytes"
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/grep"
)

// grepper runs grep on the output of a decompressor for each file.
type grepper struct {
	ctx  context.Context
	inv  *applet.Invocation
	grep tool
	args []string
	// merge writes the messages of grep to the standard output.
	merge bool
	// list is -l and unlist -L, which write the names of files.
	list, unlist bool
	// noName is -h, and withName -H or more than one file.
	noName, withName bool
	files            []string
}

// split takes the first flag off a cluster of flags without values, such as
// -in, with the digits after it. It returns the flag and the rest as a new
// word, or "" when a has nothing to split. first holds the letters that
// take no value.
func split(a, first string) (string, string) {
	if len(a) < 3 || a[0] != '-' || !strings.Contains(first, a[1:2]) {
		return a, ""
	}
	n := 2
	for n < len(a) && a[n] >= '0' && a[n] <= '9' {
		n++
	}
	if n == len(a) {
		return a, ""
	}
	return a[:n], "-" + a[n:]
}

// hasAnyPrefix reports whether s starts with one of the prefixes.
func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, x := range prefixes {
		if strings.HasPrefix(s, x) {
			return true
		}
	}
	return false
}

// isOneOf reports whether a is a flag of one of the letters, alone in its
// word.
func isOneOf(a, letters string) bool {
	return len(a) == 2 && a[0] == '-' && strings.Contains(letters, a[1:])
}

// abbreviates reports whether a is the long flag full or a prefix of it that
// is at least as long as least.
func abbreviates(a, least, full string) bool {
	return strings.HasPrefix(a, least) && strings.HasPrefix(full, a)
}

// unsupported reports whether a is a flag that no wrapper of grep takes,
// because it is about folders or about lines that end with NUL.
func unsupported(a string) bool {
	return isOneOf(a, "drRzZ") || hasAnyPrefix(a, "--di", "--exc", "--inc", "--rec", "--nu")
}

// takesValue reports whether the flag a takes the next word as its value.
// letters holds the short flags that do.
func takesValue(a, letters string) bool {
	if isOneOf(a, letters) || a == "--file" || strings.HasPrefix(a, "--binary-") && !strings.Contains(a, "=") {
		return true
	}
	return (hasAnyPrefix(a, "--la", "--ma") || strings.HasPrefix(a, "--reg")) && !strings.Contains(a, "=")
}

// run decompresses the file name with t and runs grep on the output. It
// returns the status of the decompressor and of grep. With -l and -L it
// writes the name of the file and not the output of grep.
func (g *grepper) run(t tool, name string, args []string, names bool) (int, int) {
	child := *g.inv
	src := start(g.ctx, g.inv, g.inv.Stdin, t.with(name), false)
	child.Stdin = src
	if names {
		child.Stdout = io.Discard
		if g.grep.shell == "" {
			// grep of the scripts sees /dev/null as its output, and then
			// ends at the first match without a message, as with -q.
			args = append([]string{"-q"}, args...)
		}
	}
	if g.merge {
		child.Stderr = g.inv.Stdout
	}
	status := g.grep.with(args...).run(g.ctx, &child)
	if g.list && status == 0 || g.unlist && !g.list && status == 1 {
		if _, err := io.WriteString(g.inv.Stdout, name+"\n"); err != nil {
			status = 2
			if applet.IsPipe(err) && !g.inv.PipeIgnored {
				status = 128 + int(applet.SIGPIPE)
			}
		}
	}
	return src.Close(), status
}

// zgrep runs zgrep of gzip. first is a flag before those of the command
// line, or "".
func zgrep(ctx context.Context, inv *applet.Invocation, first string) applet.Result {
	if first != "" {
		// zegrep and zfgrep are scripts that run zgrep.
		inv = renamed(inv, "zgrep")
	}
	g := &grepper{ctx: ctx, inv: inv, grep: use(grep.Grep).from(inv, "GREP", true)}
	args := inv.Args[1:]
	if first != "" {
		args = append([]string{first}, args...)
	}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	havePattern := false
	// patterns holds the lines of -f when grep cannot read its file
	// itself: the standard input, or a pipe that has only one reading.
	var patterns *bytes.Buffer
	const patternFile = "/dev/fd/9"
	var operands []string
loop:
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		var rest string
		if a, rest = split(a, "0123456789EFGHIKLPRTUVZabchilnoqrsuvwxyz"); rest != "" {
			args = append([]string{rest}, args...)
		}
		value, valued := "", false
		switch {
		case takesValue(a, "ABCDXdefm"):
			if len(args) == 0 {
				return failf(inv, 1, "1: %s option requires an argument", a)
			}
			value, valued, args = args[0], true, args[1:]
		case strings.HasPrefix(a, "-f") && len(a) > 2:
			value, valued, a = a[2:], true, "-f"
		case strings.HasPrefix(a, "--file="):
			value, valued, a = a[len("--file="):], true, "--file"
		case a == "--":
			break loop
		case len(a) < 2 || a[0] != '-':
			operands = append(operands, a)
			if posix {
				break loop
			}
			continue
		}
		switch {
		case unsupported(a):
			return failf(inv, 2, "option not supported")
		case hasAnyPrefix(a, "-e", "--reg"):
			havePattern = true
		case a == "-f" || a == "--file":
			havePattern = true
			if value != "-" && value != "/dev/stdin" && value != "/dev/fd/0" && regular(inv, value) {
				break
			}
			b, err := readPatterns(inv, value)
			if err != nil {
				complain(renamed(inv, "cat"), "%s: %s", inv.QuoteFile(value), applet.ErrorText(err))
				return applet.Exit(2)
			}
			if patterns != nil {
				patterns.Write(b)
				continue
			}
			patterns = bytes.NewBuffer(b)
			value = patternFile
		case abbreviates(a, "--h", "--help"):
			return zgrepHelp(inv)
		case a == "-H" || abbreviates(a, "--wi", "--with-filename"):
			g.withName = true
			continue
		case a == "-l" || strings.HasPrefix(a, "--files-with-"):
			g.list = true
		case a == "-L" || strings.HasPrefix(a, "--files-witho"):
			g.unlist = true
		case a == "-h" || strings.HasPrefix(a, "--no-f"):
			g.noName = true
		case a == "-V" || abbreviates(a, "--v", "--version"):
			return version(inv)
		}
		g.args = append(g.args, a)
		if valued {
			g.args = append(g.args, value)
		}
	}
	files := append(operands, args...)
	if !havePattern {
		if len(files) == 0 {
			return failf(inv, 1, "1: missing pattern; try `%s --help' for help", inv.Args[0])
		}
		g.args = append(g.args, "--", files[0])
		files = files[1:]
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	if len(files) > 1 && !g.noName {
		g.withName = true
	}
	if patterns != nil {
		if g.grep.shell == "" {
			b := patterns.Bytes()
			g.inv = overlaid(inv, patternFile, func() io.Reader { return bytes.NewReader(b) })
		} else {
			// Another program sees only the files of the system.
			name, done, err := copyAll(inv, tempDir(inv)+"zgrep", patterns)
			if err != nil {
				return failf(inv, 2, "%s", applet.ErrorText(err))
			}
			defer done()
			defer func() { _ = remove(inv, name) }()
			for i, a := range g.args {
				if a == patternFile {
					g.args[i] = name
				}
			}
		}
	}
	g.files = files
	return result(ctx, g.zgrep())
}

// readPatterns reads the patterns of -f from the file name, or from the
// standard input for "-".
func readPatterns(inv *applet.Invocation, name string) ([]byte, error) {
	if name == "-" || name == "/dev/stdin" || name == "/dev/fd/0" {
		return io.ReadAll(inv.Stdin)
	}
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// zgrepHelp writes the help of the wrappers of grep.
func zgrepHelp(inv *applet.Invocation) applet.Result {
	return help(inv, "find lines that match a pattern in files that can be compressed",
		"[-e] PATTERN [FILE]...", "grep, but not -d, -R, -r, -Z, -z and the options about folders")
}

// zgrep runs grep on each file, and returns the status of the whole: 0 when
// a file has a match, 1 when none has, and a larger status after an error.
func (g *grepper) zgrep() int {
	res := 1
	names := g.list || g.unlist
	for _, name := range g.files {
		var args []string
		if g.withName {
			args = append(args, "-H")
		}
		if name != "-" && !names {
			args = append(args, "--label", name)
		}
		packed, status := g.run(gzipPass, name, append(args, g.args...), names)
		// The status 2 of gzip is only a warning. Its status 1 is an
		// error, as the status 2 of grep is.
		switch packed {
		case 2, 128 + int(applet.SIGPIPE):
			packed = 0
		case 1:
			packed = 2
		}
		status = max(status, packed)
		if status <= 1 && res <= 1 {
			res = min(res, status)
		} else {
			res = max(res, status)
		}
		if res >= 126 || g.ctx.Err() != nil {
			break
		}
	}
	return res
}

// xzTool returns the decompressor of the file name for xzgrep, by the suffix
// of the name.
func xzTool(name string) tool {
	outside := func(argv ...string) tool { return tool{argv: argv} }
	switch {
	case hasAnySuffix(name, "-z", ".z", "-Z", ".Z", "_z", "-gz", ".gz") || strings.HasSuffix(name, ".taz") || strings.HasSuffix(name, ".tgz"):
		return use(gzipFiles.cmd, "-cdf", "--")
	case hasAnySuffix(name, "-bz2", ".bz2", "-tbz", ".tbz", ".tbz2"):
		return use(bzip2Pass.cmd, "-cdf", "--")
	case hasAnySuffix(name, "-lzo", ".lzo", "-tzo", ".tzo"):
		return outside("lzop", "-cdf", "--")
	case hasAnySuffix(name, "-zst", ".zst", "-tzst", ".tzst"):
		return outside("zstd", "-cdfq", "--")
	case hasAnySuffix(name, "-lz4", ".lz4"):
		return outside("lz4", "-cdf", "--")
	}
	return xzPass
}

// xzgrep runs xzgrep of XZ Utils. first is the flag of grep that the name of
// the wrapper stands for, or "".
func xzgrep(ctx context.Context, inv *applet.Invocation, first string) applet.Result {
	g := &grepper{ctx: ctx, inv: inv, grep: use(grep.Grep)}
	if first != "" {
		g.grep = g.grep.with(first)
	}
	if v := inv.Env.Get("GREP"); v != "" {
		g.grep = tool{shell: v + ` "$@"`, argv: []string{"sh"}}
	}
	args := inv.Args[1:]
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	havePattern := false
	var operands []string
loop:
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		var rest string
		if a, rest = split(a, "0123456789abcdEFGhHiIKlLnoPqrRsTuUvVwxyzZ"); rest != "" {
			args = append([]string{rest}, args...)
		}
		value, valued := "", false
		switch {
		case takesValue(a, "ABCDefmX"):
			if len(args) == 0 {
				return failf(inv, 1, "1: %s option requires an argument", a)
			}
			value, valued, args = args[0], true, args[1:]
		case a == "--":
			break loop
		case len(a) < 2 || a[0] != '-':
			operands = append(operands, a)
			if posix {
				break loop
			}
			continue
		}
		switch {
		case unsupported(a):
			return failf(inv, 2, "%s: Option not supported", a)
		case hasAnyPrefix(a, "-e", "-f", "--file=", "--reg") || a == "--file":
			havePattern = true
		case abbreviates(a, "--h", "--help"):
			return zgrepHelp(inv)
		case a == "-H" || abbreviates(a, "--wi", "--with-filename"):
			g.withName = true
			continue
		case a == "-l" || strings.HasPrefix(a, "--files-with-"):
			g.list = true
			continue
		case a == "-L" || strings.HasPrefix(a, "--files-witho"):
			g.unlist = true
			continue
		case a == "-h" || strings.HasPrefix(a, "--no-f"):
			g.noName = true
		case a == "-V" || abbreviates(a, "--v", "--version"):
			return version(inv)
		}
		g.args = append(g.args, a)
		if valued {
			g.args = append(g.args, value)
		}
	}
	g.files = append(operands, args...)
	if !havePattern {
		if len(g.files) == 0 {
			return failf(inv, 1, "1: Missing pattern; try '%s --help' for help", inv.ShortName())
		}
		g.args = append(g.args, "-e", g.files[0])
		g.files = g.files[1:]
	}
	if len(g.files) == 0 {
		g.files = []string{"-"}
	}
	return result(ctx, g.xzgrep())
}

// xzgrep runs grep on each file, and returns the status of the whole.
func (g *grepper) xzgrep() int {
	res := 1
	names := g.list || g.unlist
	for _, name := range g.files {
		args := append([]string(nil), g.args...)
		switch {
		case names:
			args = append(args, "-q")
		case !g.withName && (len(g.files) == 1 || g.noName):
		case name == "-":
			args = append(args, "-H")
		default:
			args = append(args, "-H", "--label", name)
		}
		packed, status := g.run(xzTool(name), name, args, names)
		switch {
		case status >= 128:
			return status
		case packed >= 128 && packed != 128+int(applet.SIGPIPE):
			return packed
		case packed > 0 && packed < 128:
			status = max(status, 2)
		}
		if status >= 2 {
			res = max(res, status)
		} else if status == 0 && res == 1 {
			res = 0
		}
		if g.ctx.Err() != nil {
			break
		}
	}
	return res
}

// bzgrep runs bzgrep of bzip2. It knows only a few flags of grep that take a
// value, and gives the others to grep as they are.
func bzgrep(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 1 && args[0] == "--help" {
		return zgrepHelp(inv)
	}
	if len(args) == 1 && args[0] == "--version" {
		return version(inv)
	}
	g := &grepper{ctx: ctx, inv: inv, grep: use(grep.Grep).from(inv, "GREP", true)}
	// opts holds the flags in one text, which the script splits into
	// words again.
	opts, pattern := "", ""
	shift := func() string {
		if len(args) == 0 {
			return ""
		}
		a := args[0]
		args = args[1:]
		return a
	}
	for len(args) > 0 {
		a := args[0]
		if !strings.HasPrefix(a, "-") && pattern != "" {
			break
		}
		args = args[1:]
		switch {
		case a == "-e" || a == "-f":
			opts += " " + a
			pattern = shift()
			if g.grep.shell == "" {
				g.grep = use(grep.Egrep)
			}
		case a == "-A" || a == "-B":
			opts += " " + a + " " + shift()
		case strings.HasPrefix(a, "-"):
			opts += " " + a
		default:
			pattern = a
		}
	}
	if pattern == "" {
		if res, ok := printf(inv, "grep through bzip2 files\nusage: %s [grep_options] pattern [files]\n", inv.ShortName()); !ok {
			return res
		}
		return applet.Exit(1)
	}
	g.args = append(applet.Fields(opts), pattern)
	g.list = strings.Contains(opts, "l")
	silent := strings.Contains(opts, "h")
	if len(args) == 0 {
		g.list = false
		src := start(ctx, inv, inv.Stdin, bzip2Pass, false)
		child := *inv
		child.Stdin = src
		status := g.grep.with(g.args...).run(ctx, &child)
		src.Close()
		return result(ctx, status)
	}
	res := 0
	for _, name := range args {
		if !regular(inv, name) && regular(inv, name+".bz2") {
			name += ".bz2"
		}
		if g.list || len(args) == 1 || silent {
			g.merge = g.list
			_, status := g.run(bzip2Pass, name, g.args, g.list)
			if status != 0 {
				res = status
			}
			continue
		}
		// The script puts the name before each line with sed, and not
		// with a flag of grep.
		p := &prefixer{out: inv.Stdout, prefix: strings.ReplaceAll(name, "\n", " ") + ":"}
		c := *g
		child := *inv
		child.Stdout = p
		c.inv = &child
		if _, status := c.run(bzip2Pass, name, g.args, false); status != 0 {
			res = status
		}
		if err := p.end(); err != nil {
			return inv.WriteError(err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return result(ctx, res)
}

// prefixer writes prefix before each line.
type prefixer struct {
	out    io.Writer
	prefix string
	// inLine is true after a line that has no newline yet.
	inLine bool
	err    error
}

// Write satisfies [io.Writer].
func (p *prefixer) Write(b []byte) (int, error) {
	if p.err != nil {
		return 0, p.err
	}
	var buf bytes.Buffer
	for line := range bytes.Lines(b) {
		if !p.inLine {
			buf.WriteString(p.prefix)
		}
		buf.Write(line)
		p.inLine = line[len(line)-1] != '\n'
	}
	if _, p.err = p.out.Write(buf.Bytes()); p.err != nil {
		return 0, p.err
	}
	return len(b), nil
}

// end returns the first error of the output.
func (p *prefixer) end() error {
	return p.err
}
