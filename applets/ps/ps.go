// Package ps is the applet ps, which follows ps of procps-ng (D47, D51).
// It reads the processes in /proc through the part Procs of the host. It
// takes the three styles of options of procps: UNIX options after "-", BSD
// options without a dash, and GNU long options.
package ps

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/ox"
)

// Ps is the applet ps.
var Ps = &applet.Command{Name: "ps", Run: run}

// pageKB is the size of a page in kilobytes, which stat counts the
// resident memory in.
const pageKB = 4

// The formats that the options name.
const (
	fmtBSD  = "pid,tty=TTY,stat,bsdtime,args"
	fmtBSDu = "user,pid,pcpu,pmem,vsz,rss,tty=TTY,stat,start_time,bsdtime,args"
	fmtBSDj = "ppid,pid,pgid,sid,tty=TTY,tpgid,stat,uid,bsdtime,args"
	fmtBSDl = "f,uid,pid,ppid,priority,ni,vsz,rss,wchan,stat,tty=TTY,bsdtime,args"
	fmtBSDv = "pid,tty=TTY,stat,bsdtime,maj_flt,trs:5,drs,rss,pmem,args"
	fmtBSDs = "uid,pid,pending,blocked,ignored,caught,stat,tty=TTY,bsdtime,args"
	// fmtOldM is the old format of the memory of Linux, which m names when
	// procps reads options with dashes as options of BSD.
	fmtOldM = "pid,tname,majflt,minflt,m_trs,m_drs,m_size,m_swap,rss,m_share,vm_lib,m_dt,args"
)

// options holds what the command line asks for.
type options struct {
	// The selection. bsdG is the BSD g, which only goes with a or x.
	all, bsdA, bsdX, bsdG, unixA, unixD, running, negate bool
	// selfTTY selects the processes of the terminal of ps, as a list does.
	selfTTY bool
	lists   []selection
	// pidWords says that a bare process ID came, so that every argument
	// after it must be a process ID too.
	pidWords bool
	// The output.
	format string
	// extra is the format of -O, and bsdExtra says that it came in the
	// BSD style. bsdFormats holds the formats that BSD options name.
	extra                       string
	bsdExtra                    bool
	bsdFormats                  []string
	full, extraFull, long, jobs bool
	noFlags, bsdFormat, forest  bool
	hier, noHeader, comName     bool
	// heading says that an option chose whether to show the header.
	heading bool
	// quick holds the processes of -q, which ps reads in their order. -q
	// takes the place of -e, -A, a, x, -a and -d, and goes with no list.
	quick []int64
	// cls, threads, spid and label add the columns of -c, -L, -T and -Z.
	// threads and spid also list each thread.
	cls, threads, spid, label bool
	// psr adds the column of -P.
	psr bool
	// threadsAfter lists the threads of each process after it, as m and
	// -m do. threadsBSD lists each thread as a process, as H does.
	threadsAfter, threadsBSD bool
	// bsdForest says that the BSD option f asked for the tree.
	bsdForest bool
	// dateFormat is the format of -D for the column lstart. dashD says
	// that the short -D gave it, which procps counts as a modifier of
	// the format.
	dateFormat string
	dashD      bool
	// wide counts the options w: one widens the output to 132 columns,
	// and two remove the limit.
	wide  int
	sort  []sortKey
	width int
}

// selector picks the processes that one list of an option names.
type selector func(r *row) bool

// selection is one list of an option. pids holds the process IDs of -p, p
// or --pid, in their order.
type selection struct {
	match selector
	pids  []int64
}

// sortKey is one key of --sort.
type sortKey struct {
	spec spec
	desc bool
}

// The errors of -q, which ps writes without "error: " and without the
// usage.
var (
	errQuick       = errors.New("q/-q/--quick-pid cannot be combined with other selection options.")
	errQuickOnce   = errors.New("q/-q/--quick-pid can only be used once.")
	errQuickForest = errors.New("q/-q/--quick-pid cannot be used together with forest type listings.")
	errQuickSort   = errors.New("q/-q,--quick-pid cannot be used together with sort options.")
	errQuickNegate = errors.New("q/-q/--quick-pid cannot be used together with negation switches.")
)

// errConflict is the error of selections that do not go together, such as
// a with -a, or g without a or x.
var errConflict = &errUsage{"process selection options conflict"}

// errUsage is an error of the command line, which ps writes after
// "error: ".
type errUsage struct {
	msg string
}

func (e *errUsage) Error() string {
	return e.msg
}

// run runs ps.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	ps := &lister{inv: inv, out: bufio.NewWriter(inv.Stdout)}
	o, res, err := ps.parse(inv.Args[1:])
	if res != nil {
		return *res
	}
	var ue *errUsage
	switch {
	case errors.As(err, &ue):
		fmt.Fprintf(inv.Stderr, "error: %s\n\n", ue.msg)
		return inv.Usage(1, "")
	case err != nil:
		// The errors of -q stand alone.
		fmt.Fprintln(inv.Stderr, err.Error())
		return applet.Exit(1)
	}
	return ps.list(ctx, o)
}

// help writes the help of ps, from the flags that ox knows.
func help(inv *applet.Invocation) applet.Result {
	sub := *inv
	sub.Args = []string{inv.Name(), "--help"}
	_, res, _ := sub.Parse(applet.Spec{
		Usage:    "list processes",
		Operands: "[PID]...",
		Flags: ox.Flags().
			Bool("e", "select every process, as -A and the BSD ax do", ox.Short("e"), ox.ShortOnly()).
			String("pid", "select the processes of LIST, as -p and the BSD p do", ox.Spec("LIST")).
			String("ppid", "select the children of the processes of LIST", ox.Spec("LIST")).
			String("user", "select by effective user, as -u and the BSD U do", ox.Spec("LIST")).
			String("User", "select by real user, as -U does", ox.Spec("LIST")).
			String("group", "select by effective group, as -g does", ox.Spec("LIST")).
			String("Group", "select by real group, as -G does", ox.Spec("LIST")).
			String("sid", "select by session, as -s does", ox.Spec("LIST")).
			String("tty", "select by terminal, as -t and the BSD t do", ox.Spec("LIST")).
			String("C", "select by the name of the command", ox.Short("C"), ox.ShortOnly(), ox.Spec("LIST")).
			Bool("deselect", "select the processes that the other options do not, as -N does").
			String("format", "show the columns of FORMAT, as -o and the BSD o do", ox.Spec("FORMAT")).
			Bool("f", "show the full format, or more of it with -F", ox.Short("f"), ox.ShortOnly()).
			Bool("l", "show the long format, with RSS in place of ADDR after -y", ox.Short("l"), ox.ShortOnly()).
			Bool("j", "show the format of jobs", ox.Short("j"), ox.ShortOnly()).
			String("sort", "sort by the columns of SPEC, each after + or -", ox.Spec("SPEC")).
			String("date-format", "show the column lstart in the strftime FORMAT, as -D does", ox.Spec("FORMAT")).
			Bool("L", "show each thread, with the columns LWP and NLWP", ox.Short("L"), ox.ShortOnly()).
			Bool("T", "show each thread, with the column SPID", ox.Short("T"), ox.ShortOnly()).
			Bool("m", "show the threads after each process, as the BSD m does", ox.Short("m"), ox.ShortOnly()).
			Bool("forest", "show the tree of processes, as -H and the BSD f do").
			Bool("no-headers", "show no header").
			String("cols", "set the width of the output to N, as --columns and --width do", ox.Spec("N")),
	})
	return res
}

// lister holds a run of ps.
type lister struct {
	inv      *applet.Invocation
	out      *bufio.Writer
	now      time.Time
	loc      *time.Location
	uptime   float64
	btime    int64
	memTotal int64
	users    map[int]string
	groups   map[int]string
	pidWidth int
	// comName shows the name of the command in place of its arguments.
	comName bool
	// dateFormat is the format of -D for the column lstart, or "".
	dateFormat string
}

// row is one process of the listing.
type row struct {
	ps *lister
	p  *proc.Proc
	// kind says whether r is the row of a process or of a thread, in a
	// listing of m or -m.
	kind   rowKind
	indent string
	depth  int
	// tgid is the ID of the process of a thread that a list of -p or -q
	// names, or 0.
	tgid int
	// bar is what the tree of --forest draws below r for the children of
	// r: a bar when r has a sibling after it.
	bar string
}

// rowKind says what a row stands for in a listing of m or -m, which
// leaves some columns out of each row.
type rowKind uint8

const (
	// rowWhole is a process, or a thread of -L, -T or H, with every
	// column.
	rowWhole rowKind = iota
	// rowProcess is a process in a listing of m or -m. The columns of a
	// thread show "-".
	rowProcess
	// rowThread is a thread in a listing of m or -m. The columns of its
	// process show "-".
	rowThread
)

// parse reads the arguments of ps.
func (ps *lister) parse(args []string) (options, *applet.Result, error) {
	o, res, bsd, err := ps.parseArgs(args, false)
	switch {
	case err == nil && res == nil:
		// The checks of -q come after the parse, and do not lead to a
		// second reading.
		return o, nil, o.checkQuick()
	case err == nil || res != nil || bsd:
		return o, res, err
	}
	// procps reads a command line that fails, and that has no option of
	// BSD, once more as options of BSD with dashes, as in ps -aux. Then m
	// asks for the old format of the memory, and not for the threads. If
	// that fails too, the first error stands.
	if o2, res2, _, err2 := ps.parseArgs(args, true); err2 == nil || res2 != nil {
		if err2 == nil && res2 == nil {
			err2 = o2.checkQuick()
		}
		return o2, res2, err2
	}
	return o, nil, err
}

// parseArgs reads the command line args. With dashBSD, it reads an option
// with one dash as letters of BSD. It reports whether it read an option of
// BSD without a dash.
func (ps *lister) parseArgs(args []string, dashBSD bool) (options, *applet.Result, bool, error) {
	var o options
	sawBSD := false
	next := func(i *int, rest, what string) (string, error) {
		if rest != "" {
			return rest, nil
		}
		if *i+1 >= len(args) {
			return "", &errUsage{what}
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case o.pidWords:
			// After a bare process ID, procps reads every argument as one
			// more.
			if err := ps.addPIDWord(&o, a); err != nil {
				return o, nil, sawBSD, err
			}
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			value := func(what string) (string, error) {
				if hasVal {
					return val, nil
				}
				return next(&i, "", what)
			}
			var err error
			switch name {
			case "help":
				r := help(ps.inv)
				return o, &r, sawBSD, nil
			case "version":
				if len(args) > 1 {
					return o, nil, sawBSD, &errUsage{"the option is exclusive: --version"}
				}
				ps.inv.WriteVersion()
				r := applet.Exit(0)
				return o, &r, sawBSD, nil
			case "pid", "ppid", "sid", "tty", "user", "User", "group", "Group", "quick-pid":
				var v string
				if v, err = value(missingList("--" + name)); err == nil {
					err = ps.addList(&o, name, "--"+name, v)
				}
			case "format":
				var v string
				if v, err = value("format specification must follow --format"); err == nil {
					o.format = joinFormat(o.format, v)
				}
			case "sort":
				var v string
				if v, err = value("long sort specification must follow --sort"); err == nil {
					if v == "" {
						err = &errUsage{"long sort specification must follow --sort"}
					} else {
						err = ps.addSort(&o, v)
					}
				}
			case "cols", "columns", "width":
				var v string
				v, err = value("number of columns must follow --cols, --width, or --columns")
				n, perr := strconv.Atoi(v)
				if err == nil && (perr != nil || n < 1) {
					err = &errUsage{"number of columns must follow --cols, --width, or --columns"}
				}
				o.width = n
			case "date-format":
				var v string
				if v, err = value("date format must follow --date-format"); err == nil && v == "" {
					err = &errUsage{"date format must follow --date-format"}
				}
				o.dateFormat = v
			case "deselect":
				o.negate = true
			case "forest":
				o.forest = true
			case "no-headers", "no-heading", "headers":
				if o.heading {
					err = &errUsage{"only one heading option may be specified"}
				}
				o.heading, o.noHeader = true, name != "headers"
			default:
				err = &errUsage{"unknown gnu long option"}
			}
			if err != nil {
				return o, nil, sawBSD, err
			}
		case strings.HasPrefix(a, "-") && len(a) > 1 && !dashBSD && isDigit(a[1]):
			// -N selects the process group N, as a bare process ID
			// selects its process.
			if err := ps.addPIDWord(&o, a); err != nil {
				return o, nil, sawBSD, err
			}
		case strings.HasPrefix(a, "-") && len(a) > 1 && !dashBSD && !isAlnum(a[1]):
			return o, nil, sawBSD, errGarbage
		case strings.HasPrefix(a, "-") && len(a) > 1 && !dashBSD:
			for j := 1; j < len(a); j++ {
				c, rest := a[j], a[j+1:]
				var err error
				switch c {
				case 'A', 'e':
					o.all = true
				case 'a':
					o.unixA = true
				case 'd':
					o.unixD = true
				case 'N':
					o.negate = true
				case 'f':
					o.full = true
				case 'F':
					o.extraFull = true
				case 'l':
					o.long = true
				case 'j':
					o.jobs = true
				case 'y':
					o.noFlags = true
				case 'H':
					o.hier = true
				case 'w':
					o.wide++
				case 'c':
					o.cls = true
				case 'L':
					o.threads = true
				case 'T':
					o.spid = true
				case 'M', 'Z':
					o.label = true
				case 'm':
					o.threadsAfter = true
				case 'D':
					// -D takes the rest of its argument, whose letters
					// are then read as options too, or else the next
					// argument.
					v := rest
					if v == "" {
						if v, err = next(&i, "", "date format must follow -D"); err == nil && v == "" {
							err = &errUsage{"date format must follow -D"}
						}
					}
					o.dateFormat, o.dashD = v, true
				case 'P':
					o.psr = true
				case 'o':
					var v string
					if v, err = next(&i, rest, "format specification must follow -o"); err == nil {
						o.format = joinFormat(o.format, v)
					}
					j = len(a)
				case 'O':
					var v string
					if v, err = o.extraFormat(next(&i, rest, "format or sort specification must follow -O")); err == nil {
						o.extra = v
					}
					j = len(a)
				case 'p', 'q', 'u', 'U', 'g', 'G', 's', 't', 'C':
					names := map[byte]string{'p': "pid", 'q': "quick-pid", 'u': "user", 'U': "User", 'g': "group", 'G': "Group", 's': "sid", 't': "tty", 'C': "comm"}
					flag := "-" + string(c)
					if rest == "" && i+1 >= len(args) {
						// -u, -s and -t at the end act as the BSD
						// options u, s and t, as procps does.
						switch c {
						case 'u', 's':
							o.bsdFormat = true
							o.bsdFormats = append(o.bsdFormats, map[byte]string{'u': fmtBSDu, 's': fmtBSDs}[c])
							continue
						case 't':
							o.bsdFormat = true
							if err := o.addSelfTTY(); err != nil {
								return o, nil, sawBSD, err
							}
							continue
						}
					}
					var v string
					if v, err = next(&i, rest, missingList(flag)); err == nil {
						err = ps.addList(&o, names[c], flag, v)
					}
					j = len(a)
				case 'V':
					if len(args) > 1 || len(a) > 2 {
						return o, nil, sawBSD, &errUsage{"the option is exclusive: -V"}
					}
					ps.inv.WriteVersion()
					r := applet.Exit(0)
					return o, &r, sawBSD, nil
				case 'x':
					// procps reads -x again as the BSD x, if the rest
					// of the command line allows it.
					err = &errUsage{"must set personality to get -x option"}
				default:
					err = &errUsage{"unsupported SysV option"}
				}
				if err != nil {
					return o, nil, sawBSD, err
				}
			}
		default:
			if dashBSD && strings.HasPrefix(a, "-") && len(a) > 1 {
				a = a[1:]
			} else {
				sawBSD = true
			}
			o.bsdFormat = true
			if a == "" || !isAlnum(a[0]) && a[0] != '+' {
				return o, nil, sawBSD, errGarbage
			}
			if isDigit(a[0]) || a[0] == '+' {
				if err := ps.addPIDWord(&o, a); err != nil {
					return o, nil, sawBSD, err
				}
				continue
			}
			for j := 0; j < len(a); j++ {
				c, rest := a[j], a[j+1:]
				var err error
				switch c {
				case 'a':
					o.bsdA = true
				case 'x':
					o.bsdX = true
				case 'g':
					o.bsdG = true
				case 'r':
					o.running = true
				case 'u':
					o.bsdFormats = append(o.bsdFormats, fmtBSDu)
				case 'j':
					o.bsdFormats = append(o.bsdFormats, fmtBSDj)
				case 'l':
					o.bsdFormats = append(o.bsdFormats, fmtBSDl)
				case 'v':
					o.bsdFormats = append(o.bsdFormats, fmtBSDv)
				case 's':
					o.bsdFormats = append(o.bsdFormats, fmtBSDs)
				case 'f':
					o.forest, o.bsdForest = true, true
				case 'h':
					o.noHeader = true
				case 'w':
					o.wide++
				case 'c':
					o.comName = true
				case 'm', 'M':
					if dashBSD && c == 'm' {
						o.bsdFormats = append(o.bsdFormats, fmtOldM)
					} else {
						o.threadsAfter = true
					}
				case 'H':
					o.threadsBSD = true
				case 'L':
					// procps lists the names of the columns for L, which
					// takes no other option.
					if len(args) > 1 || len(a) > 1 {
						return o, nil, sawBSD, &errUsage{"the option is exclusive: L"}
					}
					r := ps.listNames()
					return o, &r, sawBSD, nil
				case 'T':
					err = o.addSelfTTY()
				case 'Z':
					o.label = true
				case 'W':
					err = &errUsage{"obsolete W option not supported (you have a /dev/drum?)"}
				case 'e', 'n', 'S', 'X':
				case 'o', 'O':
					var v string
					if c == 'o' {
						if v, err = next(&i, rest, "format specification must follow o"); err == nil {
							o.format = joinFormat(o.format, v)
						}
					} else if len(o.bsdFormats) > 0 {
						err = &errUsage{"conflicting format options"}
					} else if o.format != "" || o.extra != "" {
						err = &errUsage{"option O is neither first format nor sort order"}
					} else if v, err = next(&i, rest, "format or sort specification must follow O"); err == nil {
						// O is a format, or else the old letters of a
						// sort.
						switch _, ferr := ps.specs(v); {
						case v == "":
							err = &errUsage{"format or sort specification must follow O"}
						case ferr == nil:
							o.extra, o.bsdExtra = v, true
						default:
							err = addOldSort(&o, v)
						}
					}
					j = len(a)
				case 'p', 'U', 't', 'q':
					names := map[byte]string{'p': "pid", 'q': "quick-pid", 'U': "user", 't': "tty"}
					if c == 't' && rest == "" && i+1 >= len(args) {
						if err := o.addSelfTTY(); err != nil {
							return o, nil, sawBSD, err
						}
						continue
					}
					var v string
					if v, err = next(&i, rest, missingList(string(c))); err == nil {
						err = ps.addList(&o, names[c], string(c), v)
					}
					j = len(a)
				case 'V':
					if len(args) > 1 || len(a) > 1 {
						return o, nil, sawBSD, &errUsage{"the option is exclusive: V"}
					}
					ps.inv.WriteVersion()
					r := applet.Exit(0)
					return o, &r, sawBSD, nil
				case 'k':
					var v string
					if v, err = next(&i, rest, "long sort specification must follow 'k'"); err == nil {
						err = ps.addSort(&o, v)
					}
					j = len(a)
				default:
					if isDigit(c) {
						// Digits after letters are a list that does not
						// count as one of p.
						if err = ps.addList(&o, "pid", "p", a[j:]); err == nil {
							o.lists[len(o.lists)-1].pids = nil
						}
						j = len(a)
					} else {
						err = &errUsage{"unsupported option (BSD syntax)"}
					}
				}
				if err != nil {
					return o, nil, sawBSD, err
				}
			}
		}
	}
	if err := o.checkThreads(); err != nil {
		return o, nil, sawBSD, err
	}
	sysv := o.long || o.jobs || o.extraFull
	user := o.format != "" || o.extra != ""
	// -j, -y, -P, -M and -Z modify a format of SysV. With a format of the
	// user, they conflict with -f, and are refused alone. The short -D
	// counts as one beside -f, and -c beside it.
	mods := o.jobs || o.noFlags || o.psr || o.label
	if o.noFlags && !o.long && !user && len(o.bsdFormats) == 0 {
		return o, nil, sawBSD, &errUsage{"modifier -y without format -l makes no sense"}
	}
	if _, err := ps.specs(o.formatText()); err != nil {
		return o, nil, sawBSD, err
	}
	if len(o.bsdFormats) > 1 || len(o.bsdFormats) == 1 && (sysv || o.full || user) ||
		user && (o.long || o.extraFull || o.full && (mods || o.dashD)) {
		return o, nil, sawBSD, errConflictFormat
	}
	if user && (mods || o.dashD && o.cls) {
		return o, nil, sawBSD, &errUsage{"can not use output modifiers with user-defined output"}
	}
	if o.conflict() {
		return o, nil, sawBSD, errConflict
	}
	return o, nil, sawBSD, nil
}

// checkQuick checks -q against the tree, the sort and -N, after the
// parse.
func (o *options) checkQuick() error {
	switch {
	case o.quick == nil:
	case o.forest || o.hier:
		return errQuickForest
	case len(o.sort) > 0:
		return errQuickSort
	case o.negate:
		return errQuickNegate
	}
	return nil
}

// checkThreads checks the options that list threads against each other
// and against the tree, in the order in which procps checks them.
func (o *options) checkThreads() error {
	switch {
	case (o.threads || o.spid || o.threadsBSD || o.threadsAfter) && (o.forest || o.hier):
		return &errUsage{"thread display conflicts with forest display"}
	case o.threads && o.spid:
		return &errUsage{"thread flags conflict; can't use both -L and -T"}
	case o.threadsBSD && o.threadsAfter:
		return &errUsage{"thread flags conflict; can't use H with m or -m"}
	case (o.threads || o.spid) && (o.threadsBSD || o.threadsAfter) && (o.format != "" || o.extra != ""):
		return &errUsage{"-L/-T with H/m/-m and -o/-O/o/O is nonsense"}
	}
	return nil
}

// extraFormat checks the format v of -O, which comes before every other
// option of format.
func (o *options) extraFormat(v string, err error) (string, error) {
	if err == nil && (o.format != "" || o.extra != "") {
		err = &errUsage{"option -O can not follow other format options"}
	}
	return v, err
}

// missingList returns the message of the option flag without its list.
func missingList(flag string) string {
	switch flag {
	case "-q", "q", "--quick-pid":
		return "List of process IDs must follow " + flag + "."
	case "--user":
		return "list of effective users must follow --user"
	case "-U", "--User":
		return "list of real users must follow " + flag
	case "-g":
		return "list of session leaders OR effective group names must follow -g"
	case "--group":
		return "list of effective groups must follow --group"
	case "-G", "--Group":
		return "list of real groups must follow " + flag
	case "--sid":
		return "some sid thing(s) must follow --sid"
	case "-s":
		return "list of session IDs must follow -s"
	case "-t", "--tty":
		return "list of ttys must follow " + flag
	case "t":
		return "list of terminals must follow t"
	case "-u", "U":
		return "list of users must follow " + flag
	case "-C":
		return "list of command names must follow -C"
	}
	return "list of process IDs must follow " + flag
}

// joinFormat adds the format f to the format so far.
func joinFormat(so, f string) string {
	if so == "" {
		return f
	}
	return so + "," + f
}

// splitList splits a list of an option at commas and blanks.
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

// addList adds the list s of the option name, given as flag, to the
// selection.
func (ps *lister) addList(o *options, name, flag, s string) error {
	if s == "" {
		return &errUsage{missingList(flag)}
	}
	items := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	if len(items) == 0 || strings.Contains(s, ",,") || s[0] == ',' || s[len(s)-1] == ',' {
		return &errUsage{"improper list"}
	}
	switch {
	case name == "quick-pid" && o.quick != nil:
		return errQuickOnce
	case name == "quick-pid" && (len(o.lists) > 0 || o.selfTTY), name != "quick-pid" && o.quick != nil:
		return errQuick
	}
	switch name {
	case "pid", "ppid", "sid", "quick-pid":
		var ids []int64
		for _, it := range items {
			n, err := parsePID(it, name == "ppid")
			if err != nil {
				return err
			}
			ids = append(ids, n)
		}
		switch name {
		case "quick-pid":
			o.quick = ids
		case "pid":
			// The list matches the thread group of a row, which differs
			// from its ID only for a thread that the list names.
			o.lists = append(o.lists, selection{func(r *row) bool { return slices.Contains(ids, r.pid()) }, ids})
		default:
			f := field(proc.FieldPPID)
			if name == "sid" {
				f = field(proc.FieldSession)
			}
			o.lists = append(o.lists, selection{match: func(r *row) bool { return slices.Contains(ids, f(r)) }})
		}
	case "user", "User", "group", "Group":
		group := strings.EqualFold(name, "group")
		var ids []int
		var sids []int64
		for _, it := range items {
			if flag == "-g" {
				// -g takes a session, which is a process ID, or else a
				// group, by name or by number.
				if n, err := parsePID(it, false); err == nil {
					sids = append(sids, n)
					continue
				}
			}
			n, err := ps.lookupID(it, group)
			if err != nil && flag == "-g" {
				return &errUsage{"list of session leaders OR effective group IDs was invalid"}
			}
			if err != nil {
				return err
			}
			ids = append(ids, n)
		}
		line, i := "Uid", 1
		if group {
			line = "Gid"
		}
		if name == "User" || name == "Group" {
			i = 0
		}
		o.lists = append(o.lists, selection{match: func(r *row) bool {
			return slices.Contains(ids, r.p.IDs(line)[i]) || slices.Contains(sids, r.p.Field(proc.FieldSession))
		}})
	case "tty":
		for _, it := range items {
			if !ps.ttyExists(it) {
				return &errUsage{"TTY could not be found"}
			}
		}
		o.lists = append(o.lists, selection{match: func(r *row) bool {
			t := proc.TTYName(r.p.Field(proc.FieldTTY))
			for _, it := range items {
				it = strings.TrimPrefix(it, "/dev/")
				if it == t || (it == "-" || it == "?") && t == "?" || "tty"+it == t || "pts/"+it == t {
					return true
				}
			}
			return false
		}})
	case "comm":
		o.lists = append(o.lists, selection{match: func(r *row) bool { return slices.Contains(items, r.p.Comm) }})
	}
	return nil
}

// addPIDWord adds the bare process ID s, which is one number. With a dash,
// s selects a process group. It does not count as a list of -p, p or
// --pid, and it asks for the BSD format.
func (ps *lister) addPIDWord(o *options, s string) error {
	o.pidWords, o.bsdFormat = true, true
	num, group := s, false
	switch {
	case strings.HasPrefix(s, "+"):
		// A plus is a sign, and a plus alone is 0.
		num = s[1:]
		if num == "" {
			num = "0"
		}
	case strings.HasPrefix(s, "-"):
		num, group = s[1:], true
	}
	n, err := parsePID(num, false)
	if err != nil {
		return err
	}
	if group {
		pgrp := field(proc.FieldPGRP)
		o.lists = append(o.lists, selection{match: func(r *row) bool { return pgrp(r) == n }})
		return nil
	}
	if err := ps.addList(o, "pid", "p", strconv.FormatInt(n, 10)); err != nil {
		return err
	}
	o.lists[len(o.lists)-1].pids = nil
	return nil
}

// addSelfTTY selects the processes of the terminal of ps, for T and for t
// without a list.
func (o *options) addSelfTTY() error {
	if o.quick != nil {
		return errQuick
	}
	o.selfTTY = true
	return nil
}

// parsePID reads the process ID s of a list, in the bases of strtol. With
// zero, s can be 0, as in a list of --ppid.
func parsePID(s string, zero bool) (int64, error) {
	n, ok := strtol(s)
	switch {
	case !ok:
		return 0, &errUsage{"process ID list syntax error"}
	case n < 0 || n > 0x7fffffff || n == 0 && !zero:
		return 0, &errUsage{"process ID out of range"}
	}
	return n, nil
}

// errConflictFormat is the error of two options of format that do not go
// together.
var errConflictFormat = &errUsage{"conflicting format options"}

// errGarbage is the error of an argument that starts with no letter, digit
// or sign.
var errGarbage = &errUsage{"garbage option"}

// isAlnum reports whether c is an ASCII letter or digit.
func isAlnum(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isDigit reports whether c is a decimal digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// strtol reads s as strtol of C reads it in base 0: a sign, then a number
// in hexadecimal after "0x", in octal after "0", or else in decimal. It
// reports false when s holds anything else. A number out of range gives
// the largest number of its sign, as strtol does.
func strtol(s string) (int64, bool) {
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg, s = s[0] == '-', s[1:]
	}
	base := uint64(10)
	switch {
	case len(s) > 2 && (s[1] == 'x' || s[1] == 'X') && s[0] == '0' && hexDigit(s[2]) >= 0:
		base, s = 16, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, s = 8, s[1:]
	}
	if s == "" {
		return 0, false
	}
	var v uint64
	over := false
	for i := 0; i < len(s); i++ {
		d := hexDigit(s[i])
		if d < 0 || uint64(d) >= base {
			return 0, false
		}
		if v > (math.MaxInt64-uint64(d))/base {
			over = true
			continue
		}
		v = v*base + uint64(d)
	}
	switch {
	case over && neg:
		return math.MinInt64, true
	case over:
		return math.MaxInt64, true
	case neg:
		return -int64(v), true
	}
	return int64(v), true
}

// hexDigit returns the value of the hexadecimal digit c, or -1.
func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// ttyExists reports whether the terminal s exists: "-" or "?" for no
// terminal, or a device under /dev, by its whole name or by the part after
// "tty" or "pts/".
func (ps *lister) ttyExists(s string) bool {
	if s == "-" || s == "?" {
		return true
	}
	s = strings.TrimPrefix(s, "/dev/")
	for _, p := range []string{"/dev/" + s, "/dev/tty" + s, "/dev/pts/" + s} {
		if _, err := ps.inv.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// lookupID returns the user or group s, by name or by number.
func (ps *lister) lookupID(s string, group bool) (int, error) {
	users := ps.inv.Host.Users
	if group {
		if users != nil {
			if g, err := users.LookupGroup(s, 0, false); err == nil {
				return g.GID, nil
			}
		}
		if n, ok := strtol(s); ok {
			if n < 0 || n > 4294967294 {
				return 0, &errUsage{"group ID out of range"}
			}
			return int(n), nil
		}
		return 0, &errUsage{"group name does not exist"}
	}
	if users != nil {
		if u, err := users.LookupUser(s, 0, false); err == nil {
			return u.UID, nil
		}
	}
	if n, ok := strtol(s); ok {
		if n < 0 || n > 4294967294 {
			return 0, &errUsage{"user ID out of range"}
		}
		return int(n), nil
	}
	return 0, &errUsage{"user name does not exist"}
}

// addSort adds the keys of --sort.
func (ps *lister) addSort(o *options, s string) error {
	for _, k := range splitList(s) {
		desc := false
		switch k[0] {
		case '-':
			desc, k = true, k[1:]
		case '+':
			k = k[1:]
		}
		c := sortColumn(k)
		if c == nil {
			return &errUsage{"unknown sort specifier"}
		}
		o.sort = append(o.sort, sortKey{spec{name: k, col: c}, desc})
	}
	return nil
}

// oldSortKeys are the keys of the letters of the sort of the BSD O.
var oldSortKeys = map[byte]string{
	'c': "cmd", 'C': "pcpu", 'f': "flags", 'g': "pgrp", 'G': "tpgid", 'j': "cutime", 'J': "cstime",
	'k': "utime", 'K': "stime", 'm': "min_flt", 'M': "maj_flt", 'n': "cmin_flt", 'N': "cmaj_flt",
	'o': "session", 'p': "pid", 'P': "ppid", 'r': "rss", 'R': "resident", 's': "size", 'S': "share",
	't': "tty", 'T': "start_time", 'U': "uid", 'u': "user", 'v': "vsize", 'y': "priority",
}

// addOldSort adds the sort s of the BSD O: letters, each with an optional
// sign before it, and no letter twice.
func addOldSort(o *options, s string) error {
	bad := &errUsage{"bad sorting code"}
	var keys []sortKey
	seen := map[byte]bool{}
	for i := 0; i < len(s); i++ {
		desc := false
		if s[i] == '+' || s[i] == '-' {
			desc = s[i] == '-'
			i++
			if i == len(s) {
				return bad
			}
		}
		name, ok := oldSortKeys[s[i]]
		if !ok || seen[s[i]] {
			return bad
		}
		seen[s[i]] = true
		keys = append(keys, sortKey{spec{name: name, col: sortColumn(name)}, desc})
	}
	o.sort = append(o.sort, keys...)
	return nil
}

// specs returns the columns of the format f.
func (ps *lister) specs(f string) ([]spec, error) {
	var specs []spec
	items := splitList(f)
	if len(items) == 0 {
		return nil, &errUsage{"improper format list"}
	}
	for _, item := range items {
		name, header, hasHeader := strings.Cut(item, "=")
		name, width, hasWidth := strings.Cut(name, ":")
		c := findColumn(name)
		if c == nil {
			return nil, &errUsage{fmt.Sprintf("unknown user-defined format specifier \"%s\"", name)}
		}
		s := spec{name: name, col: c, header: c.header, width: c.width}
		if c.key != nil && isPID(name) {
			s.width = ps.pidWidth
		}
		if hasHeader {
			s.header = header
		}
		if hasWidth {
			n, err := strconv.Atoi(width)
			if err != nil || n < 1 {
				return nil, &errUsage{"column widths must be unsigned decimal numbers"}
			}
			s.width = n
		}
		specs = append(specs, s)
	}
	return specs, nil
}

// isPID reports whether the column name holds a process ID, whose width
// follows the largest ID of the system.
func isPID(name string) bool {
	switch name {
	case "pid", "tgid", "lwp", "tid", "spid", "ppid", "pgid", "pgrp", "sid", "sess", "session", "tpgid":
		return true
	}
	return false
}

// formatText returns the format of the options o. Without -o, the options
// of the SysV style build it column by column, as procps does.
func (o *options) formatText() string {
	switch {
	case o.extra != "":
		// With -f, or in the BSD style, -O shows the name of the command
		// in place of its arguments.
		cmd := "command"
		if o.full || o.bsdExtra {
			cmd = "comm"
		}
		return joinFormat("pid,"+o.extra+",state,tname,time,"+cmd, o.format)
	case o.format != "":
		return o.format
	case len(o.bsdFormats) > 0:
		return o.labelColumn(o.threadColumns(o.bsdFormats[0]))
	case o.bsdFormat && !o.long && !o.full && !o.jobs && !o.extraFull && !o.cls && !o.psr:
		return o.labelColumn(o.threadColumns(fmtBSD))
	}
	// In the BSD style, which a BSD option asks for, the format has STAT
	// after TTY, the time of BSD and the arguments of the command.
	bsd := o.bsdFormat
	full := o.full || o.extraFull
	var f []string
	add := func(cols ...string) {
		f = append(f, cols...)
	}
	if o.long && !o.noFlags {
		add("f")
	}
	if o.long {
		add("state")
	}
	switch {
	case full:
		add("user=UID")
	case o.long:
		add("uid")
	}
	if o.label {
		f = append([]string{"label"}, f...)
	}
	add("pid")
	if o.spid {
		add("spid")
	}
	if full || o.long {
		add("ppid")
	}
	if o.jobs {
		add("pgid", "sid")
	}
	if o.threads {
		add("lwp")
	}
	if o.psr {
		add("psr")
	}
	switch {
	case o.cls:
		add("class", "pri")
	case full || o.long:
		add("c")
	}
	if o.threads && full {
		add("nlwp")
	}
	if o.long && !o.cls {
		add("opri", "ni")
	}
	switch {
	case o.long && o.noFlags:
		add("rss", "sz", "wchan")
	case o.long:
		add("addr_1", "sz", "wchan")
	case o.extraFull:
		add("sz")
	}
	if o.extraFull {
		add("rss")
		if !o.psr {
			add("psr")
		}
	}
	if full {
		add("stime")
	}
	add("tname")
	switch {
	case bsd && o.long:
		add("bsdtime", "args=CMD")
	case bsd:
		add("stat", "bsdtime", "args")
		if full {
			f[len(f)-1] = "args=CMD"
		}
	case full:
		add("time", "args=CMD")
	default:
		add("time", "ucmd")
	}
	return strings.Join(f, ",")
}

// labelColumn adds the column of -Z, -M and Z before the format f.
func (o *options) labelColumn(f string) string {
	if o.label {
		return "label," + f
	}
	return f
}

// threadColumns adds to the BSD format f the columns of threads that -L
// and -T add. -T adds SPID after PID. -L adds LWP after PID, or after PPID
// in the format of l, or after SID in the format of j. In the format of u
// it also adds NLWP after %CPU.
func (o *options) threadColumns(f string) string {
	insert := func(f, after, col string) string {
		items := strings.Split(f, ",")
		for i, it := range items {
			if name, _, _ := strings.Cut(it, "="); name == after {
				return strings.Join(slices.Insert(items, i+1, col), ",")
			}
		}
		return f
	}
	switch {
	case o.spid:
		return insert(f, "pid", "spid")
	case !o.threads:
		return f
	case f == fmtBSDl:
		return insert(f, "ppid", "lwp")
	case f == fmtBSDj:
		return insert(f, "sid", "lwp")
	case f == fmtBSDu:
		f = insert(f, "pcpu", "nlwp")
	}
	return insert(f, "pid", "lwp")
}

// setup reads what every row needs: the clock, the time zone, the uptime,
// the boot time, the memory and the largest process ID.
func (ps *lister) setup() {
	inv := ps.inv
	ps.loc = inv.Zone()
	ps.now = inv.Now().In(ps.loc)
	read := func(name string) string {
		if inv.Host.Procs == nil {
			return ""
		}
		buf, _ := inv.Host.Procs.ReadFile(0, name)
		return string(buf)
	}
	if f := strings.Fields(read("uptime")); len(f) > 0 {
		ps.uptime, _ = strconv.ParseFloat(f[0], 64)
	}
	for _, l := range strings.Split(read("stat"), "\n") {
		if v, ok := strings.CutPrefix(l, "btime "); ok {
			ps.btime, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		}
	}
	for _, l := range strings.Split(read("meminfo"), "\n") {
		if v, ok := strings.CutPrefix(l, "MemTotal:"); ok {
			ps.memTotal, _ = strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		}
	}
	ps.pidWidth = 5
	if n, err := strconv.ParseInt(strings.TrimSpace(read("sys/kernel/pid_max")), 10, 64); err == nil && n > 0 {
		ps.pidWidth = max(len(strconv.FormatInt(n-1, 10)), 5)
	}
}

// list selects, sorts and writes the processes.
func (ps *lister) list(ctx context.Context, o options) applet.Result {
	inv := ps.inv
	ps.setup()
	ps.comName, ps.dateFormat = o.comName, o.dateFormat
	specs, err := ps.specs(o.formatText())
	if err != nil {
		fmt.Fprintf(inv.Stderr, "error: %s\n\n", err.Error())
		return inv.Usage(1, "")
	}
	for i := range o.sort {
		if isPID(o.sort[i].spec.name) {
			o.sort[i].spec.width = ps.pidWidth
		}
	}
	procs, err := proc.Procs(inv)
	var all []*row
	if pids := o.fetched(); pids != nil && err == nil {
		all = ps.fetch(procs, pids)
	} else if err == nil {
		var ps2 []*proc.Proc
		ps2, err = proc.All(procs)
		for _, p := range ps2 {
			all = append(all, &row{ps: ps, p: p})
		}
	}
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	selfTTY := int64(0)
	if self := ps.self(procs); self != nil {
		selfTTY = self.Field(proc.FieldTTY)
	}
	var rows []*row
	for _, r := range all {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if ps.selected(&o, r, selfTTY) {
			rows = append(rows, r)
		}
	}
	for i := len(o.sort) - 1; i >= 0; i-- {
		k := o.sort[i]
		slices.SortStableFunc(rows, func(a, b *row) int {
			c := k.spec.compare(a, b)
			if k.desc {
				return -c
			}
			return c
		})
	}
	switch {
	case o.threadsAfter:
		rows = ps.threadsAfter(rows, len(o.sort) > 0)
	case (o.threads || o.spid || o.threadsBSD) && len(o.sort) == 0:
		rows = ps.threadRows(rows)
	case o.forest || o.hier:
		forestSort(rows, o.sort)
		rows = tree(rows, o.forest)
	}
	width := o.width
	if width == 0 {
		width = ps.termWidth()
	}
	switch {
	case o.wide > 1:
		width = 0
	case o.wide == 1 && width > 0:
		width = max(width, 132)
	}
	if !o.noHeader {
		headers := make([]string, len(specs))
		empty := true
		for i, s := range specs {
			headers[i] = s.header
			if s.header != "" {
				empty = false
			}
		}
		if !empty {
			ps.line(specs, headers, width, true)
		}
	}
	for _, r := range rows {
		vals := make([]string, len(specs))
		for i, s := range specs {
			vals[i] = s.value(r)
		}
		ps.line(specs, vals, width, false)
	}
	if err := ps.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if len(rows) == 0 {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// threadRows returns the threads of the processes of rows, each as a row
// of its own, as -L, -T and H list them. A process whose threads cannot be
// read stays a row of its own.
func (ps *lister) threadRows(rows []*row) []*row {
	var out []*row
	for _, r := range rows {
		tasks := ps.tasks(r)
		if len(tasks) == 0 {
			out = append(out, r)
		}
		out = append(out, tasks...)
	}
	return out
}

// threadsAfter returns each process of rows followed by its threads, as m
// and -m list them. The row of a process leaves out the columns of a
// thread, and the row of a thread leaves out the columns of its process.
// The row of a process shows the counts of its first thread, such as
// MINFLT, as procps shows them. With a sort, procps lists the processes
// without their threads.
func (ps *lister) threadsAfter(rows []*row, sorted bool) []*row {
	var out []*row
	for _, r := range rows {
		r.kind = rowProcess
		out = append(out, r)
		if sorted {
			continue
		}
		for _, t := range ps.tasks(r) {
			if t.p.TID == r.p.PID {
				r.p = t.p
			}
			t.kind = rowThread
			out = append(out, t)
		}
	}
	return out
}

// tasks returns a row for each thread of the process of r.
func (ps *lister) tasks(r *row) []*row {
	var out []*row
	procs := ps.inv.Host.Procs
	for _, tid := range proc.Tasks(procs, r.p.PID) {
		if t, err := proc.ReadTask(procs, r.p.PID, tid); err == nil {
			out = append(out, &row{ps: ps, p: t})
		}
	}
	return out
}

// compare orders two rows by the column of s.
func (s spec) compare(a, b *row) int {
	if s.col.key != nil {
		return cmp.Compare(s.col.key(a), s.col.key(b))
	}
	return strings.Compare(s.col.value(a), s.col.value(b))
}

// self returns the process of ps: the process that runs the applet.
func (ps *lister) self(procs applet.Procs) *proc.Proc {
	pid, _ := proc.Self(ps.inv)
	p, err := proc.Read(procs, pid)
	if err != nil {
		return nil
	}
	return p
}

// euid returns the effective user of ps.
func (ps *lister) euid() int {
	if users := ps.inv.Host.Users; users != nil {
		if ids, err := users.IDs(); err == nil {
			return ids.EUID
		}
	}
	return -1
}

// selected reports whether the options o select the row r.
func (ps *lister) selected(o *options, r *row, selfTTY int64) bool {
	ok := ps.accepted(o, r, selfTTY)
	if o.running && r.p.State() != 'R' {
		ok = false
	}
	return ok != o.negate
}

// accepted reports whether the options o take the row r, before r and -N.
// -e and -A take every row. The simple selections, -a, -d, a and x, and
// the default, apply when a simple selection came or when no list came.
// Each list adds the rows that it names.
func (ps *lister) accepted(o *options, r *row, selfTTY int64) bool {
	if o.quick != nil {
		return slices.Contains(o.quick, r.pid())
	}
	if o.all {
		return true
	}
	tty := r.p.Field(proc.FieldTTY)
	simple := o.unixA || o.unixD || o.bsdA || o.bsdX
	if simple || len(o.lists) == 0 && !o.selfTTY {
		leader := r.p.Field(proc.FieldSession) == int64(r.p.PID)
		euid := r.p.IDs("Uid")[1] == ps.euid()
		switch {
		case o.bsdA && o.bsdX:
			return true
		case o.unixD && !leader, o.unixA && tty != 0 && !leader, o.bsdA && tty != 0, o.bsdX && euid:
			return true
		case simple:
		case o.bsdFormat:
			// Without a selection, ps lists the processes of its user on
			// any terminal in the BSD style, and on its own terminal in
			// the other styles.
			return euid && tty != 0
		default:
			return euid && tty == selfTTY
		}
	}
	for _, l := range o.lists {
		if l.match(r) {
			return true
		}
	}
	return o.selfTTY && tty == selfTTY
}

// conflict reports whether the simple selections of o do not go together:
// a UNIX one with a BSD one, or g without a or x.
func (o *options) conflict() bool {
	unix, bsd := o.unixA || o.unixD, o.bsdA || o.bsdX || o.bsdG
	return unix && bsd || o.bsdG && !o.bsdA && !o.bsdX
}

// fetched reports whether ps reads only the processes of a list, in the
// order of the list and with each repeat: those of -q, or those of -p
// when it is the only list, with no -N, no tree and no sort. Then -e, -A,
// a, x, -a and -d add nothing.
func (o *options) fetched() []int64 {
	switch {
	case o.quick != nil:
		return o.quick
	case len(o.lists) == 1 && o.lists[0].pids != nil && !o.selfTTY && !o.negate && !o.forest && !o.hier && len(o.sort) == 0:
		return o.lists[0].pids
	}
	return nil
}

// fetch returns the processes of pids, in their order. An ID that names a
// thread and not a process gives the thread, which shows the ID of its
// process.
func (ps *lister) fetch(procs applet.Procs, pids []int64) []*row {
	var rows []*row
	for _, pid := range pids {
		p, err := proc.Read(procs, int(pid))
		if err != nil {
			continue
		}
		r := &row{ps: ps, p: p}
		if v, ok := p.Status("Tgid"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n != p.PID {
				r.tgid = n
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// pid returns the ID of the process of r: the ID of its thread group.
func (r *row) pid() int64 {
	if r.tgid != 0 {
		return int64(r.tgid)
	}
	return int64(r.p.PID)
}

// forestSort orders rows for a tree, as procps does: by parent, and then
// by the keys of --sort, or by the start time without them. The order of
// rows breaks a tie.
func forestSort(rows []*row, keys []sortKey) {
	if len(keys) == 0 {
		slices.SortStableFunc(rows, func(a, b *row) int {
			return cmp.Compare(a.p.Field(proc.FieldStart), b.p.Field(proc.FieldStart))
		})
	}
	slices.SortStableFunc(rows, func(a, b *row) int {
		return cmp.Compare(a.p.Field(proc.FieldPPID), b.p.Field(proc.FieldPPID))
	})
}

// tree orders the rows as a tree of parents and children, each child after
// its parent, and sets the indent of each command: "  " for each level
// with -H, and " \_ " with --forest.
func tree(rows []*row, forest bool) []*row {
	byPID := make(map[int64]*row, len(rows))
	for _, r := range rows {
		byPID[int64(r.p.PID)] = r
	}
	children := make(map[int64][]*row)
	var roots []*row
	for _, r := range rows {
		pp := r.p.Field(proc.FieldPPID)
		if _, ok := byPID[pp]; ok && pp != int64(r.p.PID) {
			children[pp] = append(children[pp], r)
		} else {
			roots = append(roots, r)
		}
	}
	var out []*row
	var walk func(r *row, depth int, bars string)
	walk = func(r *row, depth int, bars string) {
		r.depth = depth
		switch {
		case depth == 0:
		case forest:
			r.indent = bars + " \\_ "
		default:
			r.indent = strings.Repeat("  ", depth)
		}
		out = append(out, r)
		kids := children[int64(r.p.PID)]
		for i, c := range kids {
			next := bars
			if depth > 0 {
				// A bar goes down past the children of r to the next
				// child of the parent of r.
				next += r.bar
			}
			c.bar = "    "
			if i < len(kids)-1 {
				c.bar = " |  "
			}
			walk(c, depth+1, next)
		}
	}
	// procps lists the roots in the reverse of their order, and the
	// children of each in their order.
	for _, r := range slices.Backward(roots) {
		walk(r, 0, "")
	}
	return out
}

// termWidth returns the width of the output: COLUMNS, or the columns of
// the terminal of the standard output, or no limit. procps asks only the
// standard output, and not the standard error or input. LINES, or the rows
// of the terminal, go only into the message about a bogus size.
func (ps *lister) termWidth() int {
	cols, rows := 0, 24
	if ws, err := ps.inv.TerminalSize(1); err == nil && ws.Cols > 0 && ws.Rows > 0 {
		cols, rows = int(ws.Cols), int(ws.Rows)
	}
	if v, ok := ps.inv.Env.Lookup("COLUMNS"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cols = n
		}
	}
	if v, ok := ps.inv.Env.Lookup("LINES"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			rows = n
		}
	}
	if cols > 0 && cols < 9 {
		fmt.Fprintf(ps.inv.Stderr, "your %dx%d screen size is bogus. expect trouble\n", cols, rows)
	}
	return cols
}

// line writes one line of the columns specs, with the values vals. A value
// wider than its column pushes the next columns right, and they shrink to
// take the push back. The last column of text has no padding, and is cut
// at the width of the output, if any.
func (ps *lister) line(specs []spec, vals []string, width int, header bool) {
	var b strings.Builder
	debt := 0
	for i, s := range specs {
		v := vals[i]
		last := i == len(specs)-1
		if i > 0 {
			b.WriteByte(' ')
		}
		w := s.width
		a := s.col.align
		if header && a == cut {
			a = left
		}
		switch {
		case a == cut && !last && len(v) > w:
			v = v[:w]
		case a == left && !header && s.col.value != nil && len(v) > 8 && w == 8 && isUserColumn(s.name):
			v = v[:7] + "+"
		}
		eff := max(w-debt, 0)
		pad := max(eff-len(v), 0)
		switch {
		case a == right:
			b.WriteString(strings.Repeat(" ", pad))
			b.WriteString(v)
		case last:
			b.WriteString(v)
		default:
			b.WriteString(v)
			b.WriteString(strings.Repeat(" ", pad))
		}
		// The debt is how far the line runs past where the columns
		// would end. A column pays it from its padding, and a column
		// that overflows adds to it, as procps does.
		debt = max(debt+len(v)+pad-w, 0)
	}
	s := b.String()
	if !header && width > 0 && unlimited(specs[len(specs)-1].name) {
		// The last column ends at the width of the output. When the
		// columns before it leave it less than 3 places, the width grows
		// by its own size until they leave it 3.
		start := len(s) - len(vals[len(vals)-1])
		w := width
		for w-start < 3 {
			w += width
		}
		if len(s) > w {
			s = s[:w]
		}
	}
	ps.out.WriteString(s)
	ps.out.WriteString("\n")
}

// unlimited reports whether the column name holds a text without a limit,
// which ps cuts at the width of the output when it is the last column.
func unlimited(name string) bool {
	switch name {
	case "args", "cmd", "command", "comm", "ucmd", "ucomm":
		return true
	}
	return false
}

// isUserColumn reports whether the column name holds the name of a user or
// a group, which ps cuts with a "+" past 8 characters.
func isUserColumn(name string) bool {
	switch name {
	case "user", "euser", "uname", "ruser", "suser", "fuser", "group", "egroup", "rgroup", "sgroup", "fgroup":
		return true
	}
	return false
}

// listNames writes the name and the header of each column, for the BSD L.
func (ps *lister) listNames() applet.Result {
	for _, n := range formatNames {
		fmt.Fprintf(ps.out, "%-12s %-8s\n", n[0], n[1])
	}
	if err := ps.out.Flush(); err != nil {
		return ps.inv.WriteError(err)
	}
	return applet.Exit(0)
}
