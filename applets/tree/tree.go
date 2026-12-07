// Package tree is the applet tree, which follows tree 2.3.2 (D47, D51). It
// lists the contents of folders as a tree, in text, JSON, XML or HTML.
//
// tree reads its arguments by hand, and not with getopt: a cluster of short
// options such as -dL takes the arguments of its options from the next
// arguments, in order, and a long option takes its value after "=" or as
// the next argument.
package tree

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Tree is the applet tree.
var Tree = &applet.Command{Name: "tree", Run: run}

// The kinds of sort of --sort.
const (
	sortName = iota
	sortVersion
	sortSize
	sortMtime
	sortCtime
	sortNone
)

// The colors of -C and -n.
const (
	colorAuto = iota
	colorOn
	colorOff
)

// options holds what the options ask for.
type options struct {
	all, dirsOnly, follow, fullPath, oneFS, noIndent bool
	ansi, cp437                                      bool
	level                                            int
	patterns, ignores                                []string
	gitignore                                        bool
	gitfiles                                         []string
	ignoreCase, matchDirs, prune, noReport           bool
	fileLimit                                        int
	charset                                          string
	charsetSet                                       bool
	output                                           string

	question, asIs, quote                   bool
	perms, user, group, size, human, si, du bool
	date, ctime                             bool
	timefmt                                 string
	classify, inodes, device                bool

	sort                  int
	reverse               bool
	dirsFirst, filesFirst bool

	colorOn, colorOff bool

	xml, json bool
	html      bool
	htmlBase  string
	title     string
	noLinks   bool
	// hintro and houtro name the files of --hintro and --houtro, which
	// take the place of the head and the foot of a page of -H.
	hintro, houtro       string
	hintroSet, houtroSet bool
	fromFile             bool
	fromTabFile          bool
}

// tree is one run of tree.
type tree struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	w   *bufio.Writer
	// status is 2 after an error that tree counts: a top folder that does
	// not exist, or a folder below a top folder that tree could not open.
	status int
	// jsonErrors counts the errors of status in the JSON form, as it
	// writes the nodes.
	jsonErrors int
	// utf8 is true in a locale of UTF-8.
	utf8 bool
	// lines holds the indentation lines.
	lines lines
	// colors holds the colors, or is nil without colors.
	colors *colors
}

// run runs tree.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	t := &tree{ctx: ctx, inv: inv, utf8: inv.UTF8()}
	dirs, res, ok := t.parse()
	if !ok {
		return res
	}
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	out := inv.Stdout
	if t.o.output != "" {
		f, err := inv.OpenFile(t.o.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			inv.Errorf("invalid filename '%s'", t.o.output)
			return applet.Exit(1)
		}
		defer f.Close()
		out = f
	}
	t.w = bufio.NewWriterSize(out, 64*1024)
	t.lines = t.chooseLines()
	t.colors = t.chooseColors(out)
	t.list(dirs)
	if err := t.w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if err := ctx.Err(); err != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(t.status)
}

// usageError writes the message of an unknown option and the usage, and
// returns the status 1.
func (t *tree) usageError(format string, args ...any) applet.Result {
	t.inv.Errorf(format, args...)
	writeUsage(t.inv.Stderr, t.inv.ShortName())
	return applet.Exit(1)
}

// fail writes a message of tree and returns the status 1.
func (t *tree) fail(format string, args ...any) applet.Result {
	t.inv.Errorf(format, args...)
	return applet.Exit(1)
}

// parse reads the arguments. It returns the folders.
func (t *tree) parse() (dirs []string, res applet.Result, ok bool) {
	o := &t.o
	args := t.inv.Args[1:]
	ended := false
	for n := 0; n < len(args); n++ {
		a := args[n]
		if ended || len(a) < 2 || a[0] != '-' {
			dirs = append(dirs, a)
			continue
		}
		if a == "--" {
			ended = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			var stop bool
			n, res, stop = t.long(args, n)
			if stop {
				return nil, res, false
			}
			continue
		}
		// next takes the argument of an option from the next argument.
		next := func(letter byte) (string, bool) {
			if n+1 >= len(args) {
				return "", false
			}
			n++
			return args[n], true
		}
		for j := 1; j < len(a); j++ {
			switch c := a[j]; c {
			case 'a':
				o.all = true
			case 'c':
				o.ctime = true
				o.sort = sortCtime
			case 'd':
				o.dirsOnly = true
			case 'f':
				o.fullPath = true
			case 'g':
				o.group = true
			case 'h':
				o.human, o.size = true, true
			case 'i':
				o.noIndent = true
			case 'l':
				o.follow = true
			case 'n':
				o.colorOff = true
			case 'p':
				o.perms = true
			case 'q':
				o.question, o.asIs = true, false
			case 'r':
				o.reverse = true
			case 's':
				o.size = true
			case 't':
				o.sort = sortMtime
			case 'u':
				o.user = true
			case 'v':
				o.sort = sortVersion
			case 'x':
				o.oneFS = true
			case 'A':
				o.ansi, o.cp437 = true, false
			case 'C':
				o.colorOn = true
			case 'D':
				o.date = true
			case 'F':
				o.classify = true
			case 'J':
				// The last of -J, -X and -H wins.
				o.json, o.xml, o.html = true, false, false
			case 'Q':
				o.quote = true
			case 'N':
				o.asIs, o.question = true, false
			case 'S':
				o.cp437, o.ansi = true, false
			case 'U':
				o.sort = sortNone
			case 'X':
				o.xml, o.json, o.html = true, false, false
			case 'R':
				// tree reruns itself into files of HTML at the last
				// level. hail does not.
			case 'L':
				var v string
				if j+1 < len(a) && a[j+1] >= '0' && a[j+1] <= '9' {
					k := j + 1
					for k < len(a) && a[k] >= '0' && a[k] <= '9' {
						k++
					}
					v, j = a[j+1:k], k-1
				} else {
					var got bool
					if v, got = next(c); !got {
						return nil, t.fail("Missing argument to -L option."), false
					}
				}
				level, err := strconv.Atoi(v)
				if err != nil || level < 1 {
					return nil, t.fail("Invalid level, must be greater than 0."), false
				}
				o.level = level
			case 'P', 'I', 'H', 'T', 'o':
				v, got := next(c)
				if !got {
					return nil, t.fail("Missing argument to -%c option.", c), false
				}
				switch c {
				case 'P':
					o.patterns = append(o.patterns, v)
				case 'I':
					o.ignores = append(o.ignores, v)
				case 'H':
					o.html, o.htmlBase = true, v
					o.json, o.xml = false, false
				case 'T':
					o.title = v
				case 'o':
					o.output = v
				}
			default:
				return nil, t.usageError("Invalid argument -`%c'.", c), false
			}
		}
	}
	// tree turns off --prune for -d.
	if o.dirsOnly {
		o.prune = false
	}
	return dirs, applet.Result{}, true
}

// fullTree reports whether tree reads the whole tree before it writes it,
// as tree does for --du, --prune, --matchdirs and --fromfile. A folder
// below a top folder that tree cannot open then does not change the
// status, and the JSON form marks it in another way.
func (t *tree) fullTree() bool {
	o := &t.o
	return o.du || o.prune || o.matchDirs || o.fromFile || o.fromTabFile
}

// long reads the long option at args[n]. It returns the index of the last
// argument that it took.
func (t *tree) long(args []string, n int) (int, applet.Result, bool) {
	o := &t.o
	a := args[n]
	name, value, hasValue := strings.Cut(a[2:], "=")
	// arg returns the value of an option that takes one.
	arg := func() (string, bool) {
		if hasValue {
			return value, true
		}
		if n+1 < len(args) {
			n++
			return args[n], true
		}
		return "", false
	}
	flags := map[string]*bool{
		"inodes": &o.inodes, "device": &o.device, "noreport": &o.noReport,
		"nolinks": &o.noLinks, "dirsfirst": &o.dirsFirst, "filesfirst": &o.filesFirst,
		"si": &o.si, "du": &o.du, "prune": &o.prune, "matchdirs": &o.matchDirs,
		"ignore-case": &o.ignoreCase, "gitignore": &o.gitignore, "fromfile": &o.fromFile,
		"fromtabfile": &o.fromTabFile,
	}
	if p, ok := flags[name]; ok && !hasValue {
		*p = true
		switch name {
		case "si":
			o.size = true
		case "du":
			o.size = true
		case "dirsfirst":
			o.filesFirst = false
		case "filesfirst":
			o.dirsFirst = false
		}
		return n, applet.Result{}, false
	}
	switch name {
	case "help":
		if !hasValue {
			writeHelp(t.inv.Stdout, t.inv.ShortName())
			return n, applet.Exit(0), true
		}
	case "version":
		if !hasValue {
			t.inv.WriteVersion()
			return n, applet.Exit(0), true
		}
	case "metafirst", "info", "fflinks", "hyperlink", "opt-toggle", "condense", "acl", "selinux":
		// hail takes these and ignores them.
		if !hasValue {
			return n, applet.Result{}, false
		}
	case "sort", "filelimit", "charset", "timefmt", "gitfile", "infofile", "hintro", "houtro", "scheme", "authority", "compress":
		v, ok := arg()
		if !ok {
			if name == "charset" {
				t.inv.Errorf("Missing argument to --charset")
				return n, applet.Exit(1), true
			}
			return n, t.fail("Missing argument to --%s", name), true
		}
		switch name {
		case "sort":
			kinds := map[string]int{"name": sortName, "version": sortVersion, "size": sortSize, "mtime": sortMtime, "ctime": sortCtime, "none": sortNone}
			k, ok := kinds[v]
			if !ok {
				// tree writes the list of the kinds to the standard output.
				_, _ = fmt.Fprintf(t.inv.Stderr, "%s: Sort type '%s' not valid, should be one of: ", t.inv.ShortName(), v)
				_, _ = io.WriteString(t.inv.Stdout, "name,version,size,mtime,ctime,none\n")
				return n, applet.Exit(1), true
			}
			o.sort = k
		case "filelimit":
			o.fileLimit = atoi(v)
		case "charset":
			o.charset, o.charsetSet = v, true
		case "timefmt":
			o.timefmt, o.date = v, true
		case "gitfile":
			o.gitfiles = append(o.gitfiles, v)
		case "hintro":
			o.hintro, o.hintroSet = v, true
		case "houtro":
			o.houtro, o.houtroSet = v, true
		}
		return n, applet.Result{}, false
	}
	return n, t.usageError("Invalid argument `%s'.", a), true
}

// atoi reads the number at the start of s, as atoi of C does.
func atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n")
	i := 0
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	v, _ := strconv.Atoi(s[:i])
	return v
}

// writeUsage writes the short usage of tree to w.
func writeUsage(w io.Writer, name string) {
	_, _ = fmt.Fprintf(w, "usage: %s [-acdfghilnpqrstuvxACDFJQNSUX] [-L level] [-P pattern] [-I pattern]\n"+
		"\t[-H baseHREF] [-T title] [-o filename] [--long-options] [--] [directory ...]\n", name)
}

// writeHelp writes the help of tree to w.
func writeHelp(w io.Writer, name string) {
	writeUsage(w, name)
	_, _ = io.WriteString(w, `List the contents of each folder as a tree. Without a folder, list the
working folder.

What to list:
  -a              list hidden files too
  -d              list folders only
  -l              follow symbolic links to folders
  -f              show the whole path of each file
  -x              stay on the file system of each folder
  -L LEVEL        go down at most LEVEL folders
  -P PATTERN      list only the files that match PATTERN
  -I PATTERN      leave out the files that match PATTERN
  --gitignore     leave out what the .gitignore files leave out
  --gitfile FILE  read FILE as a .gitignore file
  --ignore-case   match the patterns without case
  --matchdirs     match folders against -P too
  --prune         leave out empty folders
  --filelimit N   do not open a folder with more than N entries
  --noreport      leave out the count at the end
  --charset X     draw the lines in the character set X
  -o FILE         write to FILE

What to show of each file:
  -q              show each character that cannot print as ?
  -N              show each character as it is
  -Q              put each name in double quotes
  -p              show the permissions
  -u              show the owner
  -g              show the group
  -s              show the size in bytes
  -h              show the size with a unit
  --si            show the size with a unit of powers of 1000
  --du            give each folder the size of its contents
  -D              show the time of the last change
  --timefmt FMT   show the time in the format FMT, as strftime does
  -F              add /, =, *, | or > after each name, as ls -F does
  --inodes        show the inode number
  --device        show the device number

How to sort:
  -v              sort by version
  -t              sort by the time of the last change
  -c              sort by the time of the last change of the status
  -U              do not sort
  -r              sort in reverse
  --dirsfirst     list folders first
  --filesfirst    list files first
  --sort X        sort by X: name, version, size, mtime, ctime or none

How to draw:
  -i              draw no lines
  -A              draw the lines with the graphics of ANSI
  -S              draw the lines with the graphics of CP437
  -n              never color
  -C              always color

Other formats:
  -X              write XML
  -J              write JSON
  -H BASE         write HTML, with links under BASE
  -T TITLE        give the HTML the title TITLE
  --nolinks       write HTML without links
  --hintro FILE   write FILE in place of the head of the HTML
  --houtro FILE   write FILE in place of the foot of the HTML
  --fromfile      read the paths from each file, or the standard input for .
  --fromtabfile   read a tree indented with tabs from each file

  --help          show this help and exit
  --version       show the version and exit
`)
}
