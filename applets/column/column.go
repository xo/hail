// Package column is the applet column, which follows column of util-linux
// (D47, D51). Without -t it fills columns with the lines of its input, as
// the column of 4.3BSD does. With -t it makes a table of the words of each
// line, as the library libsmartcols of util-linux lays it out, and with -J
// it writes the table as JSON. A character takes the columns that a
// terminal gives it, and a byte that is not a character of the locale is
// written as \xHH.
//
// The applet does not take -C (--table-column), -r, -i and -p (the trees).
// --color and --table-colorscheme do nothing, because a color comes only
// from -C.
package column

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/ox"
)

// Column is the applet column.
var Column = &applet.Command{Name: "column", Run: run}

// options holds the command line of one run.
type options struct {
	table, json, fillRows bool
	tableName             string
	names                 string
	namesSet              bool
	limit                 int
	noExtreme, hide       string
	right, trunc, wrap    string
	order                 string
	noExtremeSet          bool
	noHeadings, maxout    bool
	headerRepeat          bool
	headerAsColumns       bool
	wrapSep               string
	keepEmpty             bool
	termWidth             int
	termWidthSet          bool
	outSep                string
	inSepSet              bool
	spaces                int
	spacesSet             bool
	// seps holds the characters of -s.
	seps []rune
	// tableOnly is set when an option that needs a table is given.
	tableOnly bool
	// notTaken is the long name of the first option given that the
	// applet does not take, or "".
	notTaken string
	// tree, treeID and treeParent are set by -r, -i and -p.
	tree, treeID, treeParent bool
}

// exclusive holds the groups of options that cannot be given together.
var exclusive = [][]string{
	{"table-columns", "table-header-as-columns"},
	{"json", "fillrows"},
	{"table", "fillrows"},
}

// longOptions holds the long names in the order of the table of column of
// util-linux.
var longOptions = []string{
	"columns", "fillrows", "help", "json", "keep-empty-lines",
	"output-separator", "output-width", "separator", "input-separator",
	"table", "table-colorscheme", "table-columns", "table-column", "table-columns-limit",
	"table-hide", "table-name", "table-maxout", "table-noextreme",
	"table-noheadings", "table-order", "table-right", "table-truncate",
	"table-wrap", "wrap-separator", "table-empty-lines",
	"table-header-repeat", "table-header-as-columns", "tree", "tree-id",
	"tree-parent", "use-spaces",
	"version", "color",
}

// run runs column.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{tableName: "table", outSep: "  "}
	// seen holds the option of each group of exclusive that was given.
	seen := make([]string, len(exclusive))
	excl := func(long string) error {
		for i, g := range exclusive {
			if !slices.Contains(g, long) {
				continue
			}
			if seen[i] != "" && seen[i] != long {
				inv.Errorf("options --%s and --%s cannot be combined", seen[i], long)
				return &applet.Stop{Status: 1}
			}
			seen[i] = long
		}
		return nil
	}
	// mode sets the mode of the output. The last of -t, -x, -K and -J
	// decides it.
	mode := func(long string, table bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			if err := excl(long); err != nil {
				return err
			}
			o.table, o.fillRows = table, !table
			switch long {
			case "json":
				o.json = true
			case "table-header-as-columns":
				o.headerAsColumns = true
			}
			return nil
		}
	}
	notTaken := func(long string, tableOnly bool) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			if o.notTaken == "" {
				o.notTaken = long
			}
			o.tableOnly = o.tableOnly || tableOnly
			return nil
		}
	}
	tree := func(dst *bool) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			*dst = true
			return nil
		}
	}
	str := func(dst *string, set *bool, tableOnly bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*dst = s
			if set != nil {
				*set = true
			}
			if tableOnly {
				o.tableOnly = true
			}
			return nil
		}
	}
	number := func(what string, dst *int, set *bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := ulopt.Uint(s, math.MaxUint32)
			if err != nil {
				ulopt.NumberError(inv, what, s, err)
				return &applet.Stop{Status: 1}
			}
			*dst = int(n)
			if set != nil {
				*set = true
			}
			return nil
		}
	}
	// ox gives the same empty value to --color and --color=, and only the
	// second is an error.
	emptyColor := false
	for _, arg := range inv.Args[1:] {
		if arg == "--" {
			break
		}
		if arg == "--colo=" || arg == "--color=" {
			emptyColor = true
		}
	}
	files, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:       "lay out lists in columns or in a table",
		Operands:    "[FILE]...",
		LongOptions: longOptions,
		Flags: ox.Flags().
			Hook("table", "make a table", mode("table", true), ox.Short("t")).
			Var("table-name", "name the table NAME in the JSON output", ox.HookT,
				ox.Default(str(&o.tableName, nil, true)), ox.Short("n"), ox.Spec("NAME")).
			Var("table-order", "write the COLUMNS first, in this order", ox.HookT,
				ox.Default(str(&o.order, nil, true)), ox.Short("O"), ox.Spec("COLUMNS")).
			Var("table-colorscheme", "do nothing, as the applet has no colors", ox.HookT,
				ox.Default(func(*ox.Context, string) error { return nil }), ox.Spec("NAME")).
			Var("table-columns", "name the columns NAMES, split by commas", ox.HookT,
				ox.Default(func(c *ox.Context, s string) error {
					if err := excl("table-columns"); err != nil {
						return err
					}
					return str(&o.names, &o.namesSet, true)(c, s)
				}), ox.Short("N"), ox.Spec("NAMES")).
			Var("table-column", "not taken by the applet", ox.HookT,
				ox.Default(notTaken("table-column", true)), ox.Short("C"), ox.Spec("PROPERTIES")).
			Var("table-columns-limit", "split a line into at most NUMBER columns", ox.HookT,
				ox.Default(func(c *ox.Context, s string) error {
					if err := number("invalid columns limit argument", &o.limit, nil)(c, s); err != nil {
						return err
					}
					if o.limit == 0 {
						inv.Errorf("columns limit must be greater than zero")
						return &applet.Stop{Status: 1}
					}
					return nil
				}), ox.Short("l"), ox.Spec("NUMBER")).
			Var("table-noextreme", "let the long text of the COLUMNS shrink first", ox.HookT,
				ox.Default(str(&o.noExtreme, &o.noExtremeSet, true)), ox.Short("E"), ox.Spec("COLUMNS")).
			Hook("table-noheadings", "write no line of names", func(*ox.Context) { o.noHeadings = true }, ox.Short("d")).
			Hook("table-maxout", "fill the whole width", func(*ox.Context) { o.maxout = true }, ox.Short("m")).
			Hook("table-header-repeat", "write the names again on each page of a terminal", func(*ox.Context) { o.headerRepeat = true }, ox.Short("e")).
			Hook("table-header-as-columns", "take the names from the first line", mode("table-header-as-columns", true), ox.Short("K")).
			Var("tree", "not taken by the applet", ox.HookT, ox.Default(tree(&o.tree)), ox.Short("r"), ox.Spec("COLUMN")).
			Var("tree-id", "not taken by the applet", ox.HookT, ox.Default(tree(&o.treeID)), ox.Short("i"), ox.Spec("COLUMN")).
			Var("tree-parent", "not taken by the applet", ox.HookT, ox.Default(tree(&o.treeParent)), ox.Short("p"), ox.Spec("COLUMN")).
			Var("table-hide", "do not write the COLUMNS", ox.HookT,
				ox.Default(str(&o.hide, nil, true)), ox.Short("H"), ox.Spec("COLUMNS")).
			Var("table-right", "align the COLUMNS to the right", ox.HookT,
				ox.Default(str(&o.right, nil, true)), ox.Short("R"), ox.Spec("COLUMNS")).
			Var("table-truncate", "cut the text of the COLUMNS when the table is too wide", ox.HookT,
				ox.Default(str(&o.trunc, nil, true)), ox.Short("T"), ox.Spec("COLUMNS")).
			Var("table-wrap", "write the text of the COLUMNS on more lines when the table is too wide", ox.HookT,
				ox.Default(str(&o.wrap, nil, true)), ox.Short("W"), ox.Spec("COLUMNS")).
			Var("wrap-separator", "start a new line of a cell of -W at each STRING", ox.HookT,
				ox.Default(str(&o.wrapSep, nil, false)), ox.Spec("STRING")).
			Hook("keep-empty-lines", "keep the lines of only blanks", func(*ox.Context) { o.keepEmpty = true }, ox.Short("L"), ox.HiddenAliases("table-empty-lines")).
			Hook("json", "write the table as JSON", mode("json", true), ox.Short("J")).
			Var("output-width", "lay out the output in WIDTH columns, or unlimited", ox.HookT,
				ox.Default(func(c *ox.Context, s string) error {
					if s == "unlimited" {
						o.termWidth, o.termWidthSet = 0, true
						return nil
					}
					return number("invalid columns argument", &o.termWidth, &o.termWidthSet)(c, s)
				}), ox.Short("c"), ox.Spec("WIDTH"), ox.HiddenAliases("columns")).
			Var("output-separator", "write STRING between the columns of a table", ox.HookT,
				ox.Default(str(&o.outSep, nil, false)), ox.Short("o"), ox.Spec("STRING")).
			Var("separator", "split the words of a line at each of CHARS", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) error {
					seps, err := separators(s, inv.UTF8())
					if err != nil {
						inv.Errorf("failed to parse input separator: %s", applet.ErrorText(err))
						return &applet.Stop{Status: 1}
					}
					o.seps, o.inSepSet = seps, true
					return nil
				}), ox.Short("s"), ox.Spec("CHARS"), ox.Aliases("input-separator")).
			Hook("fillrows", "fill the rows before the columns", mode("fillrows", false), ox.Short("x")).
			Var("use-spaces", "pad with spaces, at least NUMBER, and not with tabs", ox.HookT,
				ox.Default(number("invalid spaces argument", &o.spaces, &o.spacesSet)), ox.Short("S"), ox.Spec("NUMBER")).
			Hook("color", "do nothing, as the applet has no colors: WHEN is auto, always or never", func(_ *ox.Context, s string) error {
				switch {
				case s == "" && !emptyColor, s == "auto", s == "always", s == "never":
					return nil
				}
				inv.Errorf("unsupported color mode: %s", s)
				return &applet.Stop{Status: 1}
			}, ox.OptionalValue("WHEN")),
	})
	if !ok {
		return res
	}
	switch {
	case o.tree && (!o.treeID || !o.treeParent):
		inv.Errorf("options --tree-id and --tree-parent are required for tree formatting")
		return applet.Exit(1)
	case o.tree:
		inv.Errorf("the applet does not take --tree")
		return applet.Exit(1)
	case o.tableOnly && !o.table:
		inv.Errorf("option --table required for all --table-*")
		return applet.Exit(1)
	case o.notTaken != "":
		inv.Errorf("the applet does not take --%s", o.notTaken)
		return applet.Exit(1)
	case o.json && !o.namesSet && !o.headerAsColumns:
		inv.Errorf("option --table-columns or --table-column required for --json")
		return applet.Exit(1)
	}
	c := &columnizer{inv: inv, o: o, utf8: inv.UTF8(), seps: o.seps}
	if !o.termWidthSet {
		o.termWidth = c.terminalWidth()
	}
	if o.table {
		c.tab = newTable(c)
	}
	failures, res, ok := c.read(ctx, files)
	if !ok {
		return res
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	status := 0
	if o.table {
		if len(c.tab.rows) == 0 {
			if failures > 0 {
				status = 1
			}
			return applet.Exit(status)
		}
		if res, ok := c.tab.prepare(); !ok {
			return res
		}
		if o.json {
			c.tab.writeJSON(out)
		} else {
			c.tab.write(out)
		}
	} else {
		if len(c.entries) == 0 {
			return applet.Exit(min(failures, 255))
		}
		if failures > 0 {
			status = 1
		}
		c.fill(out)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// columnizer reads the input of one run.
type columnizer struct {
	inv  *applet.Invocation
	o    *options
	utf8 bool
	// seps holds the characters that split the words of a line after -s.
	// Without -s, runs of blanks split them.
	seps []rune
	// entries holds the lines of the fill modes.
	entries []string
	// tab is the table of -t.
	tab *table
}

// separators returns the characters of s, or EILSEQ when a byte of s is
// not a character of the locale.
func separators(s string, utf8Locale bool) ([]rune, error) {
	var seps []rune
	for i := 0; i < len(s); {
		r, n := rune(s[i]), 1
		if r >= utf8.RuneSelf {
			if !utf8Locale {
				return nil, syscall.EILSEQ
			}
			r, n = utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n <= 1 {
				return nil, syscall.EILSEQ
			}
		}
		seps = append(seps, r)
		i += n
	}
	return seps, nil
}

// terminalWidth returns the width of the terminal on the standard output,
// or the value of COLUMNS, or 80.
func (c *columnizer) terminalWidth() int {
	if ws, err := c.inv.TerminalSize(1); err == nil && ws.Cols > 0 {
		return int(ws.Cols)
	}
	if n, ok := envInt(c.inv.Env.Get("COLUMNS")); ok {
		return n
	}
	return 80
}

// terminalHeight returns the height of the terminal on the standard
// output, or the value of LINES, or 0.
func (c *columnizer) terminalHeight() int {
	if ws, err := c.inv.TerminalSize(1); err == nil && ws.Rows > 0 {
		return int(ws.Rows)
	}
	if n, ok := envInt(c.inv.Env.Get("LINES")); ok {
		return n
	}
	return 0
}

// envInt reads the value of a variable that holds a positive number.
func envInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// read reads the files, or the standard input when there is none. It
// returns the number of files that it could not open. ok is false when the
// applet must end with res.
func (c *columnizer) read(ctx context.Context, files []string) (failures int, res applet.Result, ok bool) {
	readOne := func(r io.Reader) (applet.Result, bool) {
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			if ctx.Err() != nil {
				return applet.Canceled(ctx), false
			}
			line, err := br.ReadString('\n')
			if line != "" {
				line = strings.TrimSuffix(line, "\n")
				// A NUL byte ends the line, as it ends a string of C.
				if i := strings.IndexByte(line, 0); i >= 0 {
					line = line[:i]
				}
				if res, ok := c.add(c.encode(line)); !ok {
					return res, false
				}
			}
			if errors.Is(err, io.EOF) {
				return applet.Result{}, true
			}
			if err != nil {
				c.inv.Errorf("read failed: %s", applet.ErrorText(err))
				return applet.Exit(1), false
			}
		}
	}
	if len(files) == 0 {
		res, ok := readOne(c.inv.Stdin)
		return 0, res, ok
	}
	for _, name := range files {
		f, err := c.inv.Open(name)
		if err != nil {
			c.inv.Errorf("%s: %s", name, applet.ErrorText(err))
			failures++
			continue
		}
		res, ok := readOne(f)
		f.Close()
		if !ok {
			return failures, res, false
		}
	}
	return failures, applet.Result{}, true
}

// encode returns the line s with each byte that is not part of a character
// of the locale written as \xHH.
func (c *columnizer) encode(s string) string {
	i := 0
	for i < len(s) && s[i] < utf8.RuneSelf {
		i++
	}
	if i == len(s) {
		return s
	}
	var b strings.Builder
	b.WriteString(s[:i])
	for i < len(s) {
		if s[i] < utf8.RuneSelf {
			b.WriteByte(s[i])
			i++
			continue
		}
		if c.utf8 {
			if r, n := utf8.DecodeRuneInString(s[i:]); r != utf8.RuneError || n > 1 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
		}
		fmt.Fprintf(&b, `\x%02x`, s[i])
		i++
	}
	return b.String()
}

// blank reports whether the line s holds only white space, as iswspace
// says.
func blank(s string) bool {
	for i := range len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\v', '\f', '\r':
		default:
			return false
		}
	}
	return true
}

// add adds the line s, after encode.
func (c *columnizer) add(s string) (applet.Result, bool) {
	if blank(s) {
		if !c.o.keepEmpty {
			return applet.Result{}, true
		}
		s = ""
	}
	if c.tab != nil {
		return c.tab.addLine(s)
	}
	c.entries = append(c.entries, s)
	return applet.Result{}, true
}

// textWidth returns the columns that the text s takes on a terminal. A
// character that does not print takes none.
func textWidth(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			if s[i] >= 0x20 && s[i] < 0x7f {
				n++
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		n += max(width.Rune(r), 0)
		i += size
	}
	return n
}
