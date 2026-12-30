package ipc

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Lsipc is the applet lsipc.
var Lsipc = &applet.Command{Name: "lsipc", Run: runLsipc}

// resource is a kind of object that lsipc lists.
type resource int

// The kinds of objects, in the order of the help. noResource is a run
// without one, which writes the summary.
const (
	noResource resource = iota
	sharedMemory
	posixSharedMemory
	queues
	posixQueues
	semaphores
	posixSemaphores
)

// resources describes the kinds of objects.
var resources = [...]struct {
	// flag is the long flag, and table the name of the table in JSON.
	flag, table string
	// columns are the columns without a flag. creator are those that
	// --creator adds, and times those of --time.
	columns, creator, times []int
	// title names an object that is not there.
	title string
	// all holds every column that the kind has, in the order of the list of
	// one object.
	all []int
	// limits are the first letters of its limits in the summary.
	limits string
}{
	noResource: {table: "ipclimits", columns: []int{colResource, colDescription, colLimit, colUsed, colUsePercent}},
	sharedMemory: {
		flag: "shmems", table: "sharedmemory", limits: "SHM",
		columns: []int{colKey, colID, colPerms, colOwner, colSize, colAttached, colStatus, colChanged, colCreatorPID, colLastPID, colCommand},
		creator: []int{colCreatorUID, colCreatorGID, colUID, colGID}, times: []int{colAttach, colDetach},
		all: append(systemColumns, colSize, colAttached, colStatus, colAttach, colDetach, colCommand, colCreatorPID, colLastPID),
	},
	posixSharedMemory: {
		flag: "posix-shmems", table: "posix-sharedmemory", title: "shared memory segment",
		columns: []int{colName, colPerms, colOwner, colSize, colModified}, creator: []int{colCreatorUID, colCreatorGID},
		all: append(posixColumns, colSize),
	},
	queues: {
		flag: "queues", table: "messages", limits: "MSG",
		columns: []int{colKey, colID, colPerms, colOwner, colUsedBytes, colMessages, colSender, colReceiver},
		creator: []int{colCreatorUID, colCreatorGID, colUID, colGID}, times: []int{colSend, colReceive, colChanged},
		all: append(systemColumns, colUsedBytes, colMessages, colSend, colReceive, colSender, colReceiver),
	},
	posixQueues: {
		flag: "posix-mqueues", table: "posix-messages", title: "message queue", limits: "MQU",
		columns: []int{colName, colPerms, colOwner, colModified, colUsedBytes, colMessages}, creator: []int{colCreatorUID, colCreatorGID},
		all: append(posixColumns, colUsedBytes, colMessages),
	},
	semaphores: {
		flag: "semaphores", table: "semaphores", limits: "SEM",
		columns: []int{colKey, colID, colPerms, colOwner, colSemaphores},
		creator: []int{colCreatorUID, colCreatorGID, colUID, colGID}, times: []int{colLastOp, colChanged},
		all: append(systemColumns, colSemaphores, colLastOp),
	},
	posixSemaphores: {
		flag: "posix-semaphores", table: "posix-semaphores", title: "semaphore",
		columns: []int{colName, colPerms, colOwner, colModified, colValue}, creator: []int{colCreatorUID, colCreatorGID},
		all: append(posixColumns, colValue),
	},
}

// systemKinds gives the kind of System V IPC of a resource.
var systemKinds = map[resource]applet.IPCKind{
	sharedMemory: applet.IPCShared, queues: applet.IPCQueue, semaphores: applet.IPCSemaphores,
}

// The columns of lsipc.
const (
	colKey = iota
	colID
	colName
	colOwner
	colPerms
	colCreatorUID
	colCreator
	colCreatorGID
	colCreatorGroup
	colUID
	colUser
	colGID
	colGroup
	colChanged
	colModified
	colSize
	colAttached
	colStatus
	colAttach
	colDetach
	colCommand
	colCreatorPID
	colLastPID
	colUsedBytes
	colMessages
	colSend
	colReceive
	colSender
	colReceiver
	colSemaphores
	colLastOp
	colValue
	colResource
	colDescription
	colLimit
	colUsed
	colUsePercent
)

// systemColumns are the columns of every object of System V, and posixColumns
// those of every POSIX object, in the order of the list of one object.
var (
	systemColumns = []int{
		colKey, colID, colOwner, colPerms, colCreatorUID, colCreator, colCreatorGID, colCreatorGroup,
		colUID, colUser, colGID, colGroup, colChanged,
	}
	posixColumns = []int{colOwner, colPerms, colCreatorUID, colCreator, colCreatorGID, colCreatorGroup, colName, colModified}
)

// ipcColumns describes the columns. label is the text of the list of one
// object.
var ipcColumns = [...]struct {
	name  string
	right bool
	label string
}{
	colKey:          {"KEY", false, "Key"},
	colID:           {"ID", false, "ID"},
	colName:         {"NAME", false, "Name"},
	colOwner:        {"OWNER", true, "Owner"},
	colPerms:        {"PERMS", true, "Permissions"},
	colCreatorUID:   {"CUID", true, "Creator UID"},
	colCreator:      {"CUSER", false, "Creator user"},
	colCreatorGID:   {"CGID", true, "Creator GID"},
	colCreatorGroup: {"CGROUP", false, "Creator group"},
	colUID:          {"UID", true, "UID"},
	colUser:         {"USER", false, "User name"},
	colGID:          {"GID", true, "GID"},
	colGroup:        {"GROUP", false, "Group name"},
	colChanged:      {"CTIME", true, "Last change"},
	colModified:     {"MTIME", true, "Last action"},
	colSize:         {"SIZE", true, "Segment size"},
	colAttached:     {"NATTCH", true, "Attached processes"},
	colStatus:       {"STATUS", false, "Status"},
	colAttach:       {"ATTACH", true, "Attach time"},
	colDetach:       {"DETACH", true, "Detach time"},
	colCommand:      {"COMMAND", false, "Creator command"},
	colCreatorPID:   {"CPID", true, "Creator PID"},
	colLastPID:      {"LPID", true, "Last user PID"},
	colUsedBytes:    {"USEDBYTES", true, "Bytes used"},
	colMessages:     {"MSGS", false, "Messages"},
	colSend:         {"SEND", true, "Msg sent"},
	colReceive:      {"RECV", true, "Msg received"},
	colSender:       {"LSPID", true, "Msg sender"},
	colReceiver:     {"LRPID", true, "Msg receiver"},
	colSemaphores:   {"NSEMS", true, "Semaphores"},
	colLastOp:       {"OTIME", true, "Last operation"},
	colValue:        {"SVAL", true, "Value"},
	colResource:     {"RESOURCE", false, "Resource"},
	colDescription:  {"DESCRIPTION", false, "Description"},
	colLimit:        {"LIMIT", true, "Limit"},
	colUsed:         {"USED", true, "Used"},
	colUsePercent:   {"USE%", true, "Use"},
}

// columnID returns the number of the column name, in any case, or -1.
func columnID(name string) int {
	for i := range ipcColumns {
		if strings.EqualFold(ipcColumns[i].name, name) {
			return i
		}
	}
	return -1
}

// The forms of the output of lsipc.
const (
	listForm = iota
	exportForm
	newlineForm
	jsonForm
	rawForm
)

// info is what lsipc knows about an object: the values by their columns. A
// column that is not there has no value.
type info map[int]string

// inspector holds the flags of lsipc and what it read.
type inspector struct {
	*lister
	resource               resource
	global                 bool
	id                     int64
	hasID                  bool
	name                   string
	hasName                bool
	noHeadings, noTruncate bool
	bytes, numericPerms    bool
	creator, times, list   bool
	shell                  bool
	format                 int
	timeForm               string
	output                 string
	hasOutput              bool
	// kindFlag, formFlag, scopeFlag and detailFlag are the first flags of
	// the groups that hold one flag at most.
	kindFlag, formFlag, scopeFlag, detailFlag string
}

// one keeps the first flag of a group in *first, and stops the parse when
// another flag of the group follows it.
func (l *inspector) one(first *string, flag string) error {
	if *first != "" && *first != flag {
		l.inv.Errorf("options --%s and --%s cannot be combined", *first, flag)
		return &applet.Stop{Status: 1}
	}
	*first = flag
	return nil
}

// flags returns the flags of lsipc, which fill l.
func (l *inspector) flags() *ox.FlagSet {
	kind := func(r resource) (string, string, func(*ox.Context) error) {
		name := resources[r].flag
		return name, "show the " + map[resource]string{
				sharedMemory: "segments of shared memory", posixSharedMemory: "POSIX shared memory",
				queues: "message queues", posixQueues: "POSIX message queues",
				semaphores: "sets of semaphores", posixSemaphores: "POSIX semaphores",
			}[r], func(*ox.Context) error {
				l.resource = r
				return l.one(&l.kindFlag, name)
			}
	}
	form := func(name string, f int) func(*ox.Context) error {
		return func(*ox.Context) error {
			l.format = f
			return l.one(&l.formFlag, name)
		}
	}
	fs := ox.Flags()
	for _, k := range []struct {
		r     resource
		short string
	}{{sharedMemory, "m"}, {posixSharedMemory, "M"}, {queues, "q"}, {posixQueues, "Q"}, {semaphores, "s"}, {posixSemaphores, "S"}} {
		name, help, hook := kind(k.r)
		fs = fs.Hook(name, help, hook, ox.Short(k.short))
	}
	return fs.
		Hook("global", "show the limits of the system and how much of them is in use", func(*ox.Context) error {
			l.global = true
			return l.one(&l.scopeFlag, "global")
		}, ox.Short("g")).
		Var("id", "show the object of System V with the number ID", ox.HookT, ox.Short("i"), ox.Spec("ID"), ox.Default(func(_ *ox.Context, s string) error {
			n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 32)
			switch {
			case errors.Is(err, strconv.ErrRange):
				l.inv.Errorf("failed to parse IPC identifier: '%s': %s", s, errRange)
				return &applet.Stop{Status: 1}
			case err != nil:
				l.inv.Errorf("failed to parse IPC identifier: '%s'", s)
				return &applet.Stop{Status: 1}
			}
			// A number below 0 names no object, and the list has them all.
			l.id, l.hasID = n, n >= 0
			return l.one(&l.scopeFlag, "id")
		})).
		Var("name", "show the POSIX object NAME", ox.HookT, ox.Short("N"), ox.Spec("NAME"), ox.Default(func(_ *ox.Context, s string) error {
			l.name, l.hasName = s, true
			return l.one(&l.scopeFlag, "name")
		})).
		Bool("noheadings", "write no line of headings", ox.Bind(&l.noHeadings)).
		Bool("notruncate", "do not cut the text in the columns", ox.Bind(&l.noTruncate)).
		Var("time-format", "write a time as short, full or iso", ox.HookT, ox.Spec("FORM"), ox.Default(func(_ *ox.Context, s string) error {
			if s != "short" && s != "full" && s != "iso" {
				l.inv.Errorf("unknown time format: %s", s)
				return &applet.Stop{Status: 1}
			}
			l.timeForm = s
			return nil
		})).
		Bool("bytes", "show the sizes in bytes", ox.Short("b"), ox.Bind(&l.bytes)).
		Hook("creator", "show the creator and the owner", func(*ox.Context) error {
			l.creator = true
			return l.one(&l.detailFlag, "creator")
		}, ox.Short("c")).
		Hook("export", "write NAME=\"VALUE\" for each value", form("export", exportForm), ox.Short("e")).
		Hook("json", "write JSON", form("json", jsonForm), ox.Short("J")).
		Hook("newline", "write each value on a line of its own", form("newline", newlineForm), ox.Short("n")).
		Bool("list", "write a table also for one object", ox.Short("l"), ox.Bind(&l.list)).
		String("output", "show the columns in LIST", ox.Short("o"), ox.Spec("LIST"), ox.BindSet(&l.output, &l.hasOutput)).
		Bool("numeric-perms", "write the permissions as a number", ox.Short("P"), ox.Bind(&l.numericPerms)).
		Hook("raw", "write raw lines", form("raw", rawForm), ox.Short("r")).
		Hook("time", "show the times of the last operations", func(*ox.Context) error {
			l.times = true
			return l.one(&l.detailFlag, "time")
		}, ox.Short("t")).
		Bool("shell", "write names of columns that a shell takes for variables", ox.Short("y"), ox.Bind(&l.shell))
}

// runLsipc runs lsipc.
func runLsipc(ctx context.Context, inv *applet.Invocation) applet.Result {
	l := &inspector{lister: &lister{inv: inv, signs: sync.OnceValue(inv.Numbers)}}
	_, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage: "show the objects of System V IPC and of POSIX, and their limits",
		LongOptions: []string{
			"bytes", "creator", "export", "global", "help", "id", "json", "list", "name", "newline", "noheadings",
			"notruncate", "numeric-perms", "output", "posix-mqueues", "posix-semaphores", "posix-shmems", "queues",
			"raw", "semaphores", "shell", "shmems", "time", "time-format", "version",
		},
		Flags: l.flags(),
	})
	if !ok {
		return res
	}
	l.loc, l.out = inv.Zone(), bufio.NewWriter(inv.Stdout)
	switch err := l.write(ctx); {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	return l.flush()
}

// columns returns the columns to show.
func (l *inspector) columns() ([]int, error) {
	r := resources[l.resource]
	cols := slices.Clone(r.columns)
	if l.resource != noResource && l.global {
		cols = append(cols, resources[noResource].columns...)
	}
	if l.creator {
		cols = append(cols, r.creator...)
	}
	if l.times {
		// The command, which has no fixed width, stays the last column.
		at := len(cols)
		if cols[at-1] == colCommand {
			at--
		}
		cols = slices.Insert(cols, at, r.times...)
	}
	if !l.hasOutput {
		return cols, nil
	}
	list, add := strings.CutPrefix(l.output, "+")
	if !add {
		cols = nil
	}
	ids, unknown, ok := smartcols.ParseList(list, 2*len(ipcColumns)-len(cols), columnID)
	switch {
	case unknown != "":
		return nil, fmt.Errorf("unknown column: %s", unknown)
	case !ok:
		return nil, fmt.Errorf("failed to parse the list of columns '%s'", l.output)
	}
	for i, id := range ids {
		if !slices.Contains(r.all, id) && !(l.global && slices.Contains(resources[noResource].columns, id)) {
			return nil, fmt.Errorf("column %s does not apply to the specified IPC", strings.SplitN(list, ",", i+1)[i])
		}
	}
	return append(cols, ids...), nil
}

// write writes what the flags ask for.
func (l *inspector) write(ctx context.Context) error {
	if l.resource == noResource {
		if l.creator || l.times || l.hasID || l.hasName {
			return errors.New("--global is mutually exclusive with --creator, --id, --name and --time")
		}
		l.global = true
	}
	cols, err := l.columns()
	if err != nil {
		return err
	}
	kind, isSystem := systemKinds[l.resource]
	var objs []info
	switch {
	case l.global:
		objs, err = l.summaries()
	case isSystem:
		objs, err = l.objects(kind)
	default:
		objs, err = l.posixObjects(ctx)
	}
	if err != nil {
		return err
	}
	if l.isOne() {
		if len(objs) > 0 {
			l.details(ctx, objs[0], cols)
		}
		return nil
	}
	l.table(objs, cols)
	return nil
}

// isOne reports whether the output is the list of the values of one object.
func (l *inspector) isOne() bool {
	return (l.hasID || l.hasName) && !l.list && l.format == listForm
}

// table writes the objects as a table.
func (l *inspector) table(objs []info, cols []int) {
	name := resources[l.resource].table
	if l.global {
		name = resources[noResource].table
	}
	t := &smartcols.Table{
		Name: name, NoHeadings: l.noHeadings, Shell: l.shell,
		UTF8: l.inv.LocaleUTF8(applet.LCCtype),
	}
	if ws, err := l.inv.TerminalSize(1); err == nil {
		t.Width = int(ws.Cols)
	}
	for _, id := range cols {
		c := &ipcColumns[id]
		t.Columns = append(t.Columns, smartcols.Column{Name: c.name, Right: c.right, Cut: id == colCommand && !l.noTruncate})
	}
	for _, o := range objs {
		cells := make([]string, len(cols))
		for i, id := range cols {
			cells[i] = o[id]
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: cells})
	}
	switch l.format {
	case jsonForm:
		t.WriteJSON(l.out, smartcols.FormOf(l.inv.Env.Get("LIBSMARTCOLS_JSON")))
	case rawForm:
		t.WriteRaw(l.out)
	case exportForm:
		t.WritePairs(l.out)
	case newlineForm:
		for _, r := range t.Rows {
			for j, c := range t.Columns {
				name := c.Name
				if l.shell {
					name = smartcols.ShellName(name)
				}
				fmt.Fprintf(l.out, "%s=\"%s\"\n", name, smartcols.Pair(r.Cells[j]))
			}
		}
	default:
		t.WriteTable(l.out)
	}
}

// details writes the values of the object o on lines of their own.
func (l *inspector) details(ctx context.Context, o info, cols []int) {
	r := resources[l.resource]
	switch {
	case l.creator || l.times:
	case !l.hasOutput:
		cols = r.all
	case strings.HasPrefix(l.output, "+"):
		cols = slices.Concat(r.all, cols[len(r.columns):])
	}
	isUTF8 := l.inv.LocaleUTF8(applet.LCCtype)
	for _, id := range cols {
		v, ok := o[id]
		if !ok {
			continue
		}
		v, w := smartcols.Encode(v, isUTF8)
		fmt.Fprintf(l.out, "%-36s%s%s\n", ipcColumns[id].label+":", v, strings.Repeat(" ", max(36-w, 0)))
	}
	if l.resource == semaphores {
		l.elements(ctx, o)
	}
}

// elements writes the semaphores of the set o.
func (l *inspector) elements(ctx context.Context, o info) {
	id, _ := strconv.Atoi(o[colID])
	n, _ := strconv.Atoi(o[colSemaphores])
	t := &smartcols.Table{Columns: []smartcols.Column{
		{Name: "SEMNUM", Right: true}, {Name: "VALUE", Right: true}, {Name: "NCOUNT", Right: true},
		{Name: "ZCOUNT", Right: true}, {Name: "PID", Right: true}, {Name: "COMMAND", Right: true},
	}}
	for i := 0; i < n && ctx.Err() == nil; i++ {
		if l.inv.Host.IPC == nil {
			break
		}
		s, err := l.inv.Host.IPC.Semaphore(id, i)
		if err != nil {
			break
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{
			strconv.Itoa(i), strconv.Itoa(s.Value), strconv.Itoa(s.NCount), strconv.Itoa(s.ZCount), strconv.Itoa(s.PID), l.command(s.PID),
		}})
	}
	l.out.WriteString("Elements:\n\n")
	t.WriteTable(l.out)
}

// command returns the command line of the process pid.
func (l *inspector) command(pid int) string {
	if pid <= 0 || l.inv.Host.Procs == nil {
		return ""
	}
	b, err := l.inv.Host.Procs.ReadFile(pid, "cmdline")
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.ReplaceAll(string(b), "\x00", " "), " ")
}

// bytesOf returns the size n in the form of the flags.
func (l *inspector) bytesOf(n uint64) string {
	if l.bytes {
		return strconv.FormatUint(n, 10)
	}
	if l.format == jsonForm {
		// JSON keeps the point (D132).
		return human(n)
	}
	return l.human(n)
}

// setTime puts the time t in the column id of o, unless it is 0.
func (l *inspector) setTime(o info, id int, t int64) {
	if t == 0 {
		return
	}
	form := l.timeForm
	if form == "" {
		form = "short"
		if l.isOne() {
			form = "full"
		}
	}
	at := time.Unix(t, 0).In(l.loc)
	switch form {
	case "full":
		o[id] = at.Format("Mon Jan _2 15:04:05 2006")
	case "iso":
		o[id] = at.Format("2006-01-02T15:04:05-07:00")
	default:
		now := l.inv.Now().In(l.loc)
		switch {
		case at.Year() != now.Year():
			o[id] = at.Format("2006-Jan02")
		case at.YearDay() != now.YearDay():
			o[id] = at.Format("Jan02")
		default:
			o[id] = at.Format("15:04")
		}
	}
}

// setName puts name in the column id of o, unless it is the number of a user
// or a group without a name.
func (l *inspector) setName(o info, id int, name, number string) {
	if name != number {
		o[id] = name
	}
}

// permissions returns the mode in the form of the flags.
func (l *inspector) permissions(mode uint32) string {
	if l.numericPerms {
		return fmt.Sprintf("%04o", mode&0o777)
	}
	return fs.FileMode(mode & 0o777).String()[1:]
}

// errNoObjects is the error of a system without a kind of object.
func errNoObjects(what string) error {
	return fmt.Errorf("%s has no %s that hail can list", runtime.GOOS, what)
}

// read returns the objects of System V of the kind kind.
func (l *inspector) read(kind applet.IPCKind) ([]object, error) {
	objs, err := readObjects(l.inv.Host.Procs, kind)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, errNoObjects("objects of System V IPC")
	}
	return objs, nil
}

// objects returns the objects of System V of the kind kind that the flags ask
// for.
func (l *inspector) objects(kind applet.IPCKind) ([]info, error) {
	objs, err := l.read(kind)
	if err != nil {
		return nil, err
	}
	var list []info
	for _, obj := range objs {
		if l.hasID && id(obj, kind) != l.id {
			continue
		}
		list = append(list, l.object(kind, obj))
	}
	if len(list) == 0 && l.hasID {
		l.inv.Errorf("id %d not found", l.id)
	}
	return list, nil
}

// object returns the values of the object obj.
func (l *inspector) object(kind applet.IPCKind, obj object) info {
	num := func(name string) string { return strconv.FormatInt(obj.num(name), 10) }
	o := info{
		colKey: fmt.Sprintf("0x%08x", obj.key()), colID: strconv.FormatInt(id(obj, kind), 10),
		colOwner: l.user(obj.num("uid")), colPerms: l.permissions(obj.perms()),
		colCreatorUID: num("cuid"), colCreatorGID: num("cgid"), colUID: num("uid"), colGID: num("gid"),
	}
	l.setName(o, colCreator, l.user(obj.num("cuid")), num("cuid"))
	l.setName(o, colCreatorGroup, l.group(obj.num("cgid")), num("cgid"))
	l.setName(o, colUser, l.user(obj.num("uid")), num("uid"))
	l.setName(o, colGroup, l.group(obj.num("gid")), num("gid"))
	l.setTime(o, colChanged, obj.num("ctime"))
	switch kind {
	case applet.IPCShared:
		o[colSize], o[colAttached] = l.bytesOf(obj.unum("size")), num("nattch")
		var status []string
		if obj.perms()&shmDest != 0 {
			status = append(status, "dest")
		}
		if obj.perms()&shmLocked != 0 {
			status = append(status, "locked")
		}
		o[colStatus] = strings.Join(status, ",")
		l.setTime(o, colAttach, obj.num("atime"))
		l.setTime(o, colDetach, obj.num("dtime"))
		o[colCreatorPID], o[colLastPID] = num("cpid"), num("lpid")
		if c := l.command(int(obj.num("cpid"))); c != "" {
			o[colCommand] = c
		}
	case applet.IPCQueue:
		o[colUsedBytes], o[colMessages] = l.bytesOf(obj.unum("cbytes")), num("qnum")
		l.setTime(o, colSend, obj.num("stime"))
		l.setTime(o, colReceive, obj.num("rtime"))
		o[colSender], o[colReceiver] = num("lspid"), num("lrpid")
	default:
		o[colSemaphores] = num("nsems")
		l.setTime(o, colLastOp, obj.num("otime"))
	}
	return o
}

// posixObjects returns the POSIX objects that the flags ask for.
func (l *inspector) posixObjects(ctx context.Context) ([]info, error) {
	host, ok := l.inv.Host.IPC.(applet.PosixIPC)
	if !ok {
		return nil, errNoObjects("POSIX objects")
	}
	dir, prefix := shmDir, ""
	switch l.resource {
	case posixQueues:
		dir, prefix = queueDir, "/"
		if l.hasName && !strings.HasPrefix(l.name, "/") {
			l.inv.Errorf("message queue name must start with '/': %s", applet.SafeText(l.name))
			return nil, nil
		}
	case posixSemaphores:
		prefix = "sem."
	}
	fsys, rel, err := l.inv.Resolve(dir)
	if err != nil {
		return nil, err
	}
	names, err := readNames(fsys, rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("cannot open %s: %s", dir, applet.ErrorText(err))
	case err != nil:
		return nil, fmt.Errorf("cannot read %s: %s", dir, applet.ErrorText(err))
	}
	var list []info
	for _, file := range names {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		isSem := strings.HasPrefix(file, "sem.")
		name := file
		switch l.resource {
		case posixQueues:
			name = prefix + file
		case posixSemaphores:
			if name = strings.TrimPrefix(file, prefix); !isSem || name == "" {
				continue
			}
		default:
			if isSem {
				continue
			}
		}
		if l.hasName && name != l.name {
			continue
		}
		st, err := l.inv.Stat(dir + "/" + file)
		if err != nil {
			continue
		}
		list = append(list, l.posixObject(host, dir+"/"+file, name, st))
	}
	if l.hasName && len(list) == 0 {
		l.inv.Errorf("%s %s not found", resources[l.resource].title, applet.SafeText(l.name))
	}
	return list, nil
}

// maxObjects is the most names of POSIX objects that lsipc reads.
const maxObjects = 1 << 20

// readNames returns the names in the folder name, in the order of the system.
func readNames(fsys fs.FS, name string) ([]string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	entries, err := d.ReadDir(maxObjects)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// posixObject returns the values of the object name, whose file is path.
func (l *inspector) posixObject(host applet.PosixIPC, path, name string, st fs.FileInfo) info {
	o := info{colName: name, colPerms: l.permissions(uint32(st.Mode().Perm()))}
	if s, ok := vfs.StatOf(st); ok {
		o[colOwner], o[colCreatorUID], o[colCreatorGID] = l.user(int64(s.UID)), strconv.Itoa(s.UID), strconv.Itoa(s.GID)
		l.setName(o, colCreator, o[colOwner], o[colCreatorUID])
		l.setName(o, colCreatorGroup, l.group(int64(s.GID)), o[colCreatorGID])
	}
	l.setTime(o, colModified, st.ModTime().Unix())
	switch l.resource {
	case posixSharedMemory:
		o[colSize] = l.bytesOf(uint64(max(st.Size(), 0)))
	case posixQueues:
		// The file starts with "QSIZE:" and the number of bytes.
		text, _ := l.head(path, 256)
		if rest, ok := strings.CutPrefix(string(text), "QSIZE:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				n, _ := strconv.ParseUint(f[0], 10, 64)
				o[colUsedBytes] = l.bytesOf(n)
			}
		}
		if n, err := host.QueueMessages(name); err == nil {
			o[colMessages] = strconv.FormatInt(n, 10)
		}
	case posixSemaphores:
		if b, err := l.head(path, 4); err == nil && len(b) == 4 {
			o[colValue] = strconv.FormatInt(int64(int32(binary.NativeEndian.Uint32(b))), 10)
		}
	}
	return o
}

// head returns the first bytes of the file path, at most n.
func (l *inspector) head(path string, n int64) ([]byte, error) {
	f, err := l.inv.OpenFile(path, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}
