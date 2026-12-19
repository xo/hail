// Package pstree is the applet pstree, which follows pstree of psmisc (D47,
// D51). It draws the processes as a tree, from the part Procs of the host,
// as the applet ps reads them.
package pstree

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Pstree is the applet pstree.
var Pstree = &applet.Command{Name: "pstree", Run: run}

// rootPID is the process at the root of the tree by default.
const rootPID = 1

// longArgs is the most bytes of the arguments of a process that pstree
// reads with -l. Without -l it reads as many bytes as the width.
const longArgs = 8192

// defaultWidth is the width of the output when neither COLUMNS nor a
// terminal gives one.
const defaultWidth = 132

// options holds what the flags of pstree ask for.
type options struct {
	args, noCompact, pgids, long, numeric, pids, parents bool
	threadNames, hideThreads, uids                       bool
	// symbols is the set of drawing characters that -A, -G or -U chose,
	// or nil.
	symbols *symbols
	// highlight is the process to highlight with its parents, or 0.
	highlight int
	// unsupported names the flag that hail does not have, or "".
	unsupported string
}

// run runs pstree.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	choose := func(s symbols) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.symbols = &s
			return nil
		}
	}
	refuse := func(flag string) func(*ox.Context) error {
		return func(*ox.Context) error {
			if o.unsupported == "" {
				o.unsupported = flag
			}
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "draw the processes as a tree",
		Operands:     "[PID|USER]",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("arguments", "show the arguments of each command", ox.Short("a"), ox.Bind(&o.args)).
			Hook("ascii", "draw with ASCII characters", choose(asciiSymbols), ox.Short("A")).
			Bool("compact-not", "do not merge equal subtrees", ox.Short("c"), ox.Bind(&o.noCompact)).
			Var("color", "color the processes by TYPE, which hail does not do", ox.HookT, ox.Short("C"), ox.Spec("TYPE"), ox.Default(func(c *ox.Context, s string) error {
				if s != "age" {
					return &applet.Stop{Status: 1, Usage: true}
				}
				return refuse("-C")(c)
			})).
			Bool("show-pgids", "show the process group of each process", ox.Short("g"), ox.Bind(&o.pgids)).
			Hook("vt100", "draw with the characters of a VT100", choose(vt100Symbols), ox.Short("G")).
			Hook("highlight-all", "highlight this process and its parents", func(*ox.Context) error {
				if o.highlight != 0 {
					return &applet.Stop{Status: 1, Usage: true}
				}
				if term, ok := inv.Env.Lookup("TERM"); ok {
					if _, err := tinfo.Load(inv, term); err == nil {
						o.highlight = inv.PID()
					}
				}
				return nil
			}, ox.Short("h")).
			Var("highlight-pid", "highlight PID and its parents", ox.HookT, ox.Short("H"), ox.Spec("PID"), ox.Default(func(_ *ox.Context, s string) error {
				if o.highlight != 0 {
					return &applet.Stop{Status: 1, Usage: true}
				}
				term, ok := inv.Env.Lookup("TERM")
				if !ok {
					io.WriteString(inv.Stderr, "TERM is not set\n")
					return &applet.Stop{Status: 1}
				}
				if _, err := tinfo.Load(inv, term); err != nil {
					io.WriteString(inv.Stderr, "Can't get terminal capabilities\n")
					return &applet.Stop{Status: 1}
				}
				if o.highlight = atoi(s); o.highlight == 0 {
					return &applet.Stop{Status: 1, Usage: true}
				}
				return nil
			})).
			Bool("long", "do not cut long lines", ox.Short("l"), ox.Bind(&o.long)).
			Bool("numeric-sort", "sort the processes by their IDs", ox.Short("n"), ox.Bind(&o.numeric)).
			Var("ns-sort", "sort by the namespace TYPE, which hail does not do", ox.HookT, ox.Short("N"), ox.Spec("TYPE"), ox.Default(func(c *ox.Context, s string) error {
				return refuse("-N")(c)
			})).
			Bool("show-pids", "show the ID of each process", ox.Short("p"), ox.Bind(&o.pids)).
			Bool("show-parents", "show the parents of the process PID", ox.Short("s"), ox.Bind(&o.parents)).
			Hook("ns-changes", "show the changes of namespace, which hail does not do", refuse("-S"), ox.Short("S")).
			Bool("thread-names", "show the names of the threads", ox.Short("t"), ox.Bind(&o.threadNames)).
			Bool("hide-threads", "show no threads", ox.Short("T"), ox.Bind(&o.hideThreads)).
			Bool("uid-changes", "show the user where it changes", ox.Short("u"), ox.Bind(&o.uids)).
			Hook("unicode", "draw with the characters of UTF-8", choose(utf8Symbols), ox.Short("U")).
			Hook("security-context", "show the security context, which hail does not do", refuse("-Z"), ox.Short("Z")),
	})
	if !ok {
		return res
	}
	if o.unsupported != "" {
		inv.Errorf("%s is not supported by this pstree", o.unsupported)
		return applet.Exit(1)
	}
	pid, user := rootPID, -1
	switch {
	case len(operands) > 1:
		return inv.Usage(1, "")
	case len(operands) == 1:
		arg := operands[0]
		if arg != "" && arg[0] >= '0' && arg[0] <= '9' {
			n, rest, _ := strtol(arg, 10)
			if rest != "" {
				return inv.Usage(1, "")
			}
			pid = int(int32(n))
			break
		}
		var u applet.User
		err := applet.ErrNotFound
		if inv.Host.Users != nil {
			u, err = inv.Host.Users.LookupUser(arg, 0, false)
		}
		if err != nil {
			fmt.Fprintf(inv.Stderr, "No such user name: %s\n", arg)
			return applet.Exit(1)
		}
		user = u.UID
	}
	p := newPrinter(inv, &o)
	t, err := readTree(ctx, inv, &o, p.argLimit())
	if err != nil {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		fmt.Fprintf(inv.Stderr, "%s\n", err)
		return applet.Exit(1)
	}
	for n := t.find(o.highlight); o.highlight != 0 && n != nil; n = n.parent {
		n.hilite = true
	}
	if o.parents && len(operands) == 1 && user < 0 {
		n := t.find(pid)
		if n == nil {
			fmt.Fprintf(inv.Stderr, "Process %d not found.\n", pid)
			return applet.Exit(1)
		}
		trim(n)
		pid = rootPID
	}
	if user < 0 {
		if n := t.find(pid); n != nil {
			p.dump(n, 0, 1, true, true, 0, 0)
		}
	} else if !p.dumpUser(t.find(rootPID), user) {
		if err := p.w.Flush(); err != nil {
			return inv.WriteError(err)
		}
		io.WriteString(inv.Stderr, "No processes found.\n")
		return applet.Exit(1)
	}
	if err := p.w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// atoi reads the number at the start of s as atoi of C does: white space,
// a sign and digits, and 0 when s starts with none.
func atoi(s string) int {
	n, _, _ := strtol(s, 10)
	return int(int32(n))
}

// strtol reads a number as strtol of C does in the base base, 0 for the
// prefixes 0x and 0. It returns the number, the rest of s, and whether it
// read a digit.
func strtol(s string, base int) (int64, string, bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || (s[i] >= '\t' && s[i] <= '\r')) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	if (base == 0 || base == 16) && i+1 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') && i+2 < len(s) && digitValue(s[i+2]) < 16 {
		base = 16
		i += 2
	} else if base == 0 && i < len(s) && s[i] == '0' {
		base = 8
	} else if base == 0 {
		base = 10
	}
	var n int64
	start := i
	for i < len(s) {
		d := digitValue(s[i])
		if d >= base {
			break
		}
		if n > (math.MaxInt64-int64(d))/int64(base) {
			n = math.MaxInt64
		} else {
			n = n*int64(base) + int64(d)
		}
		i++
	}
	if i == start {
		return 0, s, false
	}
	if neg {
		n = -n
	}
	return n, s[i:], true
}

// digitValue returns the value of the digit c in any base up to 36, or 99.
func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 99
}

// node is one process or thread of the tree.
type node struct {
	pid, pgid, uid int
	comm           string
	// argv holds the arguments after the name of the command, as pstree
	// splits them, and argc is their count: -1 for a process with no
	// arguments, which -a shows in parentheses.
	argv   []string
	argc   int
	thread bool
	hilite bool
	parent *node
	kids   []*node
}

// tree holds the processes, by ID and in the order in which they were made.
type tree struct {
	byPID   map[int]*node
	list    []*node
	numeric bool
}

// find returns the process pid, or nil.
func (t *tree) find(pid int) *node {
	return t.byPID[pid]
}

// make returns a new process pid with the name comm.
func (t *tree) make(comm string, pid, uid int) *node {
	n := &node{pid: pid, uid: uid, comm: comm}
	t.byPID[pid] = n
	t.list = append(t.list, n)
	return n
}

// addChild puts child among the children of parent, sorted by ID with -n,
// and by name and then user otherwise. A child goes after the children
// that sort as equal.
func (t *tree) addChild(parent, child *node) {
	i := 0
	for ; i < len(parent.kids); i++ {
		k := parent.kids[i]
		if t.numeric {
			if k.pid > child.pid {
				break
			}
		} else if c := strings.Compare(k.comm, child.comm); c > 0 || (c == 0 && k.uid > child.uid) {
			break
		}
	}
	parent.kids = slices.Insert(parent.kids, i, child)
}

// add adds the process or thread pid with its parent ppid, as add_proc of
// pstree does. A parent that does not exist yet gets a node named "?",
// which its own line fills in later.
func (t *tree) add(comm string, pid, ppid, pgid, uid int, cmdline []byte, args, thread bool) {
	n := t.find(pid)
	if n == nil {
		n = t.make(comm, pid, uid)
	} else {
		n.comm, n.uid = comm, uid
	}
	if args {
		n.setArgs(cmdline)
	}
	n.pgid, n.thread = pgid, thread
	if pid == ppid {
		ppid = 0
	}
	parent := t.find(ppid)
	if parent == nil {
		parent = t.make("?", ppid, 0)
	}
	if pid != 0 {
		t.addChild(parent, n)
		n.parent = parent
	}
}

// setArgs splits the arguments of the file cmdline as pstree does. Each run
// of NUL bytes ends an argument, and the first argument, the name, is left
// out. An argument starts after the first NUL of a run, so a run of more
// than one NUL gives an empty argument, and the text after the last run
// is the last argument, with no NUL after it.
func (n *node) setArgs(cmdline []byte) {
	if len(cmdline) == 0 {
		n.argc = -1
		return
	}
	n.argc = 0
	for i := 0; i < len(cmdline); i++ {
		if cmdline[i] == 0 {
			n.argc++
			for i+1 < len(cmdline) && cmdline[i+1] == 0 {
				i++
			}
		}
	}
	if n.argc == 0 {
		return
	}
	buf := append(slices.Clip(cmdline), 0)
	start := strings.IndexByte(string(buf), 0) + 1
	for i := 0; i < n.argc; i++ {
		end := start + strings.IndexByte(string(buf[start:]), 0)
		n.argv = append(n.argv, string(buf[start:end]))
		start = end + 1
		if start >= len(buf) {
			start = len(buf) - 1
		}
	}
}

// readTree reads the processes and their threads. limit is the most bytes
// of arguments to read for each process.
func readTree(ctx context.Context, inv *applet.Invocation, o *options, limit int) (*tree, error) {
	procs, err := proc.Procs(inv)
	if err != nil {
		return nil, fmt.Errorf("/proc: %s", applet.ErrorText(err))
	}
	pids, err := procs.PIDs()
	if err != nil {
		return nil, fmt.Errorf("/proc: %s", applet.ErrorText(err))
	}
	// pstree reads the time since the start of the system for -C, and
	// stops when it cannot.
	if _, err := procs.ReadFile(0, "uptime"); err != nil {
		return nil, fmt.Errorf("error opening uptime file")
	}
	t := &tree{byPID: make(map[int]*node), numeric: o.numeric}
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := proc.Read(procs, pid)
		if err != nil {
			continue
		}
		ppid, pgid := int(p.Field(proc.FieldPPID)), int(p.Field(proc.FieldPGRP))
		uid := p.IDs("Uid")[1]
		if uid < 0 {
			uid = 0
		}
		var cmdline []byte
		if o.args {
			cmdline, _ = procs.ReadFile(pid, "cmdline")
			if len(cmdline) > limit {
				cmdline = cmdline[:limit]
			}
		}
		t.add(p.Comm, pid, ppid, pgid, uid, cmdline, o.args, false)
		if o.hideThreads {
			continue
		}
		tids := proc.Tasks(procs, pid)
		slices.Sort(tids)
		for _, tid := range tids {
			if tid == pid {
				continue
			}
			name := p.Comm
			if o.threadNames {
				if tp, err := proc.ReadTask(procs, pid, tid); err == nil {
					name = tp.Comm
				}
			}
			t.add("{"+name+"}", tid, pid, pgid, uid, nil, false, true)
		}
	}
	// A node with no parent, other than the processes 0 and 1, goes under
	// the process 1, newest first, as fix_orphans of pstree puts it.
	root := t.find(rootPID)
	if root == nil {
		root = t.make("?", rootPID, 0)
	}
	for i := len(t.list) - 1; i >= 0; i-- {
		n := t.list[i]
		if n.pid == 0 || n.pid == rootPID || n.parent != nil {
			continue
		}
		t.addChild(root, n)
		n.parent = root
	}
	return t, nil
}

// trim leaves each parent of n, up to the root, with one child: the one on
// the way to n.
func trim(n *node) {
	for ; n.parent != nil; n = n.parent {
		n.parent.kids = []*node{n}
	}
}

// equal reports whether the subtrees a and b look the same, so that pstree
// can draw them once.
func equal(a, b *node, uids bool) bool {
	if a.comm != b.comm || (uids && a.uid != b.uid) || len(a.kids) != len(b.kids) {
		return false
	}
	for i := range a.kids {
		if !equal(a.kids[i], b.kids[i], uids) {
			return false
		}
	}
	return true
}

// symbols holds the pieces that draw the lines of the tree.
type symbols struct {
	empty2, branch2, vert2, last2, single3, first3 string
}

var (
	asciiSymbols = symbols{"  ", "|-", "| ", "`-", "---", "-+-"}
	utf8Symbols  = symbols{"  ", "├─", "│ ", "└─", "───", "─┬─"}
	vt100Symbols = symbols{
		"  ",
		"\x1b(0\x0ftq\x1b(B",
		"\x1b(0\x0fx\x1b(B ",
		"\x1b(0\x0fmq\x1b(B",
		"\x1b(0\x0fqqq\x1b(B",
		"\x1b(0\x0fqwq\x1b(B",
	}
)

// printer writes the tree as dump_tree of pstree does: it counts the
// columns of each line, and with a width it cuts a line that is too long
// with a "+" in its last column.
type printer struct {
	inv *applet.Invocation
	o   *options
	w   *bufio.Writer
	sym *symbols

	width int
	trunc bool
	// x is the column of the next character, from 1.
	x int
	// charLen counts the bytes left of the character of UTF-8 that is
	// being written, and charX is its column.
	charLen, charX int
	// widths and more hold, for each level, the width of the text before
	// the lines of the children, and whether a sibling comes after.
	widths []int
	more   []bool
	// bold and normal turn the highlight on and off.
	bold, normal string
	names        map[int]string
	// dumped is true after the first tree of a user.
	dumped bool
}

// newPrinter returns the printer for inv and o.
func newPrinter(inv *applet.Invocation, o *options) *printer {
	p := &printer{inv: inv, o: o, w: bufio.NewWriter(inv.Stdout), x: 1, trunc: !o.long, names: make(map[int]string)}
	p.width = outputWidth(inv)
	p.sym = o.symbols
	if p.sym == nil {
		p.sym = &asciiSymbols
		if inv.IsTerminal(1) && inv.LocaleUTF8("LC_CTYPE") {
			p.sym = &utf8Symbols
		}
	}
	if o.highlight != 0 {
		if term, ok := inv.Env.Lookup("TERM"); ok {
			if ti, err := tinfo.Load(inv, term); err == nil {
				p.bold, p.normal = highlights(ti)
			}
		}
	}
	return p
}

// argLimit returns the most bytes of the arguments of a process to read.
func (p *printer) argLimit() int {
	if p.trunc {
		return p.width
	}
	return longArgs
}

// outputWidth returns the width of the output: COLUMNS when it is a number
// above 0, then the width of a terminal on the standard output, then 132.
func outputWidth(inv *applet.Invocation) int {
	if v, ok := inv.Env.Lookup("COLUMNS"); ok && v != "" {
		if n, rest, ok := strtol(v, 0); ok && rest == "" && n > 0 && n < 0x7fffffff {
			return int(n)
		}
	}
	if inv.IsTerminal(1) {
		if ws, err := inv.TerminalSize(1); err == nil && ws.Cols > 0 {
			return int(ws.Cols)
		}
	}
	return defaultWidth
}

// highlights returns the strings that turn bold on and off, as the
// capabilities md and me of termcap give them through ncurses: me is
// sgr(0) without the end of the alternate character set, or sgr0.
func highlights(ti *terminfo.Terminfo) (string, string) {
	bold := unpad(tinfo.String(ti, terminfo.EnterBoldMode))
	off := tinfo.String(ti, terminfo.ExitAttributeMode)
	if off != "" && len(ti.Strings[terminfo.SetAttributes]) > 0 {
		s := ti.Printf(terminfo.SetAttributes, 0, 0, 0, 0, 0, 0, 0, 0, 0)
		if rmacs := tinfo.String(ti, terminfo.ExitAltCharsetMode); rmacs != "" {
			if i := strings.Index(s, rmacs); i >= 0 {
				s = s[:i] + s[i+len(rmacs):]
			}
		}
		off = s
	}
	return bold, unpad(off)
}

// unpad removes the delays of terminfo, such as $<2>, from s, as tputs
// does on a terminal with no padding.
func unpad(s string) string {
	for {
		i := strings.Index(s, "$<")
		if i < 0 {
			return s
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			return s
		}
		s = s[:i] + s[i+j+1:]
	}
}

// outChar writes the byte c and counts its column. The first byte of a
// character of UTF-8 takes a column, and the bytes after it take none. A
// character in the last column becomes a "+", and the characters after it
// are dropped.
func (p *printer) outChar(c byte) {
	if p.charLen == 0 {
		switch {
		case c&0x80 == 0:
			p.charLen = 1
		case c&0xe0 == 0xc0:
			p.charLen = 2
		case c&0xf0 == 0xe0:
			p.charLen = 3
		case c&0xf8 == 0xf0:
			p.charLen = 4
		default:
			p.charLen = 1
		}
		p.charX = p.x
		p.x++
	}
	p.charLen--
	switch {
	case !p.trunc || p.charX < p.width:
		p.w.WriteByte(c)
	case p.charX == p.width:
		p.w.WriteByte('+')
	}
}

// outString writes each byte of s.
func (p *printer) outString(s string) {
	for i := 0; i < len(s); i++ {
		p.outChar(s[i])
	}
}

// outInt writes n, which is not negative, and returns the count of its
// digits. pstree writes nothing for 0.
func (p *printer) outInt(n int) int {
	if n <= 0 {
		return 0
	}
	s := strconv.Itoa(n)
	p.outString(s)
	return len(s)
}

// outText writes s with a backslash doubled and each byte outside the
// printable characters of ASCII as a backslash and three octal digits. It
// returns the count of the columns that it wrote.
func (p *printer) outText(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			p.outString(`\\`)
			n += 2
		case c >= ' ' && c <= '~':
			p.outChar(c)
			n++
		default:
			p.outString(fmt.Sprintf("\\%03o", c))
			n += 4
		}
	}
	return n
}

// newline ends the line.
func (p *printer) newline() {
	p.w.WriteByte('\n')
	p.x = 1
}

// userName returns the name of the user uid, or its number.
func (p *printer) userName(uid int) string {
	if s, ok := p.names[uid]; ok {
		return s
	}
	s := strconv.Itoa(uid)
	if p.inv.Host.Users != nil {
		if u, err := p.inv.Host.Users.LookupUser("", uid, true); err == nil {
			s = u.Name
		}
	}
	p.names[uid] = s
	return s
}

// dump writes the subtree of n, as dump_tree of pstree does. rep is the
// count of equal subtrees that n stands for, leaf is true when n goes on
// the line of its parent, last is true when n is the last child, prevUID
// is the user of the parent, and closing counts the brackets to close
// after the last process of the line.
func (p *printer) dump(n *node, level, rep int, leaf, last bool, prevUID, closing int) {
	if !leaf {
		for lvl := 0; lvl < level; lvl++ {
			for i := p.widths[lvl] + 1; i > 0; i-- {
				p.outChar(' ')
			}
			switch {
			case lvl == level-1 && last:
				p.outString(p.sym.last2)
			case lvl == level-1:
				p.outString(p.sym.branch2)
			case p.more[lvl+1]:
				p.outString(p.sym.vert2)
			default:
				p.outString(p.sym.empty2)
			}
		}
	}
	add := 0
	if rep >= 2 {
		add = p.outInt(rep) + 2
		p.outString("*[")
	}
	if n.hilite && p.bold != "" {
		p.w.WriteString(p.bold)
	}
	swapped := p.o.args && n.argc < 0
	info := 0
	if p.o.args {
		info = 1
	}
	sep := func() {
		if info > 0 {
			p.outChar(',')
		} else {
			p.outChar('(')
		}
		info++
	}
	if swapped {
		p.outChar('(')
	}
	commLen := p.outText(n.comm)
	offset := p.x
	if p.o.pids {
		sep()
		p.outInt(n.pid)
	}
	if p.o.pgids {
		sep()
		p.outInt(n.pgid)
	}
	if p.o.uids && prevUID != n.uid {
		sep()
		p.outString(p.userName(n.uid))
	}
	if swapped || (!p.o.args && info > 0) {
		p.outChar(')')
	}
	if n.hilite && p.normal != "" {
		p.w.WriteString(p.normal)
	}
	if p.o.args {
		p.dumpArgs(n)
	}
	if p.o.args || len(n.kids) == 0 {
		for ; closing > 0; closing-- {
			p.outChar(']')
		}
		p.newline()
	}
	for len(p.widths) <= level {
		p.widths = append(p.widths, 0)
		p.more = append(p.more, false)
	}
	p.more[level] = !last
	compact := !p.o.noCompact && !p.o.pids
	if p.o.args {
		p.widths[level] = 1
		if commLen <= 1 {
			p.widths[level] = 0
		}
		for i := 0; i < len(n.kids); i++ {
			kid := n.kids[i]
			count := 0
			if compact && kid.thread {
				count = p.merge(n, i)
			}
			p.dump(kid, level+1, count+1, false, i == len(n.kids)-1, n.uid, closing+min(count, 1))
		}
		return
	}
	p.widths[level] = commLen + p.x - offset + add
	if p.x >= p.width && p.trunc {
		p.outString(p.sym.first3)
		p.outString("+")
		p.newline()
		return
	}
	for i := 0; i < len(n.kids); i++ {
		kid := n.kids[i]
		count := 0
		if compact {
			count = p.merge(n, i)
		}
		next := i < len(n.kids)-1
		if i == 0 {
			if next {
				p.outString(p.sym.first3)
			} else {
				p.outString(p.sym.single3)
			}
		}
		p.dump(kid, level+1, count+1, i == 0, !next, n.uid, closing+min(count, 1))
	}
}

// merge removes from the children of n after the child i each subtree
// that equals it, and returns their count.
func (p *printer) merge(n *node, i int) int {
	count := 0
	for j := i + 1; j < len(n.kids); {
		if equal(n.kids[i], n.kids[j], p.o.uids) {
			n.kids = slices.Delete(n.kids, j, j+1)
			count++
			continue
		}
		j++
	}
	return count
}

// dumpArgs writes the arguments of n for -a. With a width, an argument
// that does not fit becomes "...", and the arguments after it are left
// out.
func (p *printer) dumpArgs(n *node) {
	for i := 0; i < n.argc; i++ {
		lastArg := i == n.argc-1
		if !lastArg {
			p.outChar(' ')
		}
		arg := n.argv[i]
		size := 0
		for j := 0; j < len(arg); j++ {
			if arg[j] >= ' ' && arg[j] <= '~' {
				size++
			} else {
				size += 4
			}
		}
		room := p.width
		if !lastArg {
			room -= 4
		}
		if p.trunc && p.x+size > room {
			p.outString("...")
			return
		}
		p.outText(arg)
	}
}

// dumpUser writes the tree of each process of the user uid whose parent
// belongs to another user, from n down, with an empty line between two
// trees. It reports whether it wrote one.
func (p *printer) dumpUser(n *node, uid int) bool {
	if n == nil {
		return false
	}
	if n.uid == uid {
		if p.dumped {
			p.w.WriteByte('\n')
		}
		p.dump(n, 0, 1, true, true, uid, 0)
		p.dumped = true
		return true
	}
	found := false
	for _, kid := range n.kids {
		if p.dumpUser(kid, uid) {
			found = true
		}
	}
	return found
}
