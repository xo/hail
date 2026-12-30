package ipc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Ipcs is the applet ipcs.
var Ipcs = &applet.Command{Name: "ipcs", Run: runIpcs}

// The forms of the output of ipcs. The last flag of a form wins.
const (
	formDefault = iota
	formTime
	formPID
	formCreator
	formLimits
	formSummary
)

// The units of sizes.
const (
	unitDefault = iota
	unitBytes
	unitHuman
)

// semvmx is the largest value of a semaphore, which Linux fixes.
const semvmx = 32767

// lister holds what ipcs writes, and how.
type lister struct {
	inv      *applet.Invocation
	out      *bufio.Writer
	form     int
	unit     int
	pageSize uint64
	loc      *time.Location
	names    map[int64]string
	groups   map[int64]string
	// signs gives the decimal sign of a size.
	signs func() numeric.Locale
}

// runIpcs runs ipcs.
func runIpcs(ctx context.Context, inv *applet.Invocation) applet.Result {
	return ipcs(ctx, inv, uint64(os.Getpagesize()))
}

// ipcs runs ipcs on a system with pages of pageSize bytes.
func ipcs(ctx context.Context, inv *applet.Invocation, pageSize uint64) applet.Result {
	var msg, shm, sem, hasID bool
	var idArg string
	l := &lister{inv: inv, pageSize: pageSize, signs: sync.OnceValue(inv.Numbers)}
	form := func(f int) func(*ox.Context) error {
		return func(*ox.Context) error {
			l.form = f
			return nil
		}
	}
	unit := func(u int) func(*ox.Context) error {
		return func(*ox.Context) error {
			l.unit = u
			return nil
		}
	}
	_, res, ok := inv.Parse(applet.Spec{
		Usage:        "show the objects of System V IPC",
		HelpShort:    "h",
		VersionShort: "V",
		LongOptions: []string{
			"id", "queues", "shmems", "semaphores", "all", "time", "pid", "creator",
			"limits", "summary", "human", "bytes", "help", "version",
		},
		Flags: ox.Flags().
			Var("id", "show the details of the object ID", ox.HookT, ox.Short("i"), ox.Spec("ID"), ox.Default(func(_ *ox.Context, s string) error {
				idArg, hasID = s, true
				return nil
			})).
			Bool("shmems", "show the segments of shared memory", ox.Short("m"), ox.Bind(&shm)).
			Bool("queues", "show the message queues", ox.Short("q"), ox.Bind(&msg)).
			Bool("semaphores", "show the sets of semaphores", ox.Short("s"), ox.Bind(&sem)).
			Hook("all", "show every kind of object, as without a flag of kind", func(*ox.Context) error {
				msg, shm, sem = true, true, true
				return nil
			}, ox.Short("a")).
			Hook("time", "show the times of the last operations", form(formTime), ox.Short("t")).
			Hook("pid", "show the processes that made and last used each object", form(formPID), ox.Short("p")).
			Hook("creator", "show the users and groups that made and own each object", form(formCreator), ox.Short("c")).
			Hook("limits", "show the limits of the system", form(formLimits), ox.Short("l")).
			Hook("summary", "show how much of each kind is in use", form(formSummary), ox.Short("u")).
			Hook("human", "show sizes with a unit, such as 12K", unit(unitHuman)).
			Hook("bytes", "show sizes in bytes", unit(unitBytes), ox.Short("b")),
	})
	if !ok {
		return res
	}
	l.loc = inv.Zone()
	l.out = bufio.NewWriter(inv.Stdout)
	_, err := readObjects(inv.Host.Procs, applet.IPCQueue)
	unsupported := errors.Is(err, errors.ErrUnsupported)
	if unsupported && !hasID {
		inv.Errorf("%s", errNoObjects("objects of System V IPC"))
		return applet.Exit(1)
	}
	if hasID {
		id, ok := parseID(inv, idArg)
		if !ok {
			return applet.Exit(1)
		}
		n := 0
		kind := applet.IPCQueue
		for _, k := range []struct {
			on   bool
			kind applet.IPCKind
		}{{msg, applet.IPCQueue}, {shm, applet.IPCShared}, {sem, applet.IPCSemaphores}} {
			if k.on {
				n++
				kind = k.kind
			}
		}
		if n != 1 {
			inv.Errorf("when using an ID, a single resource must be specified")
			return applet.Exit(1)
		}
		if unsupported {
			inv.Errorf("%s", errNoObjects("objects of System V IPC"))
			return applet.Exit(1)
		}
		l.details(ctx, kind, id)
		return l.flush()
	}
	if !msg && !shm && !sem {
		msg, shm, sem = true, true, true
	}
	for _, k := range []struct {
		on   bool
		kind applet.IPCKind
	}{{msg, applet.IPCQueue}, {shm, applet.IPCShared}, {sem, applet.IPCSemaphores}} {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if k.on {
			l.section(k.kind)
		}
	}
	l.out.WriteString("\n")
	return l.flush()
}

// flush writes what l holds, and returns the result of ipcs.
func (l *lister) flush() applet.Result {
	if err := l.out.Flush(); err != nil {
		return l.inv.WriteError(err)
	}
	return applet.Exit(0)
}

// parseID reads the ID of -i as strtol reads it, in base 10.
func parseID(inv *applet.Invocation, s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 32)
	switch {
	case err == nil:
		return n, true
	case errors.Is(err, strconv.ErrRange):
		inv.Errorf("failed to parse id argument: %s: %s", inv.Quote(s), errRange)
	default:
		inv.Errorf("failed to parse id argument: %s", inv.Quote(s))
	}
	return 0, false
}

// errRange is the text of ERANGE in glibc.
const errRange = "Numerical result out of range"

// The headers of the sections, by kind and form.
var titles = [3][6]string{
	applet.IPCQueue: {
		"Message Queues", "Message Queues Send/Recv/Change Times", "Message Queues PIDs",
		"Message Queues Creators/Owners", "Messages Limits", "Messages Status",
	},
	applet.IPCShared: {
		"Shared Memory Segments", "Shared Memory Attach/Detach/Change Times",
		"Shared Memory Creator/Last-op PIDs", "Shared Memory Segment Creators/Owners",
		"Shared Memory Limits", "Shared Memory Status",
	},
	applet.IPCSemaphores: {
		"Semaphore Arrays", "Semaphore Operation/Change Times", "",
		"Semaphore Arrays Creators/Owners", "Semaphore Limits", "Semaphore Status",
	},
}

// section writes the section of the kind kind in the form of l.
func (l *lister) section(kind applet.IPCKind) {
	w := l.out
	w.WriteString("\n")
	if kind == applet.IPCSemaphores && l.form == formPID {
		return
	}
	fmt.Fprintf(w, "------ %s --------\n", titles[kind][l.form])
	switch l.form {
	case formLimits:
		l.limits(kind)
	case formSummary:
		l.summary(kind)
	default:
		l.table(kind)
	}
}

// size returns the size n in the unit of l, with the width width, as the
// tables print it.
func (l *lister) size(n uint64, width int) string {
	if l.unit == unitHuman {
		return fmt.Sprintf("%-*s", width, fmt.Sprintf("%6s", l.human(n)))
	}
	return fmt.Sprintf("%-*d", width, n)
}

// table writes the objects of the kind kind as a table.
func (l *lister) table(kind applet.IPCKind) {
	w := l.out
	objs, _ := readObjects(l.inv.Host.Procs, kind)
	idName := kinds[kind].id
	switch l.form {
	case formTime:
		switch kind {
		case applet.IPCQueue:
			w.WriteString("msqid    owner      send                 recv                 change              \n")
		case applet.IPCShared:
			w.WriteString("shmid      owner      attached             detached             changed             \n")
		default:
			w.WriteString("semid    owner      last-op                    last-changed              \n")
		}
	case formPID:
		if kind == applet.IPCQueue {
			w.WriteString("msqid      owner      lspid      lrpid     \n")
		} else {
			w.WriteString("shmid      owner      cpid       lpid      \n")
		}
	case formCreator:
		fmt.Fprintf(w, "%-10s %-10s %-10s %-10s %-10s %-10s\n", idName, "perms", "cuid", "cgid", "uid", "gid")
	default:
		switch kind {
		case applet.IPCQueue:
			used := "used-bytes"
			if l.unit == unitHuman {
				used = "size"
			}
			fmt.Fprintf(w, "%-10s %-10s %-10s %-10s %-12s %-12s\n", "key", idName, "owner", "perms", used, "messages")
		case applet.IPCShared:
			bytes := "bytes"
			if l.unit == unitHuman {
				bytes = "size"
			}
			fmt.Fprintf(w, "%-10s %-10s %-10s %-10s %-10s %-10s %-12s\n", "key", idName, "owner", "perms", bytes, "nattch", "status")
		default:
			fmt.Fprintf(w, "%-10s %-10s %-10s %-10s %-10s\n", "key", idName, "owner", "perms", "nsems")
		}
	}
	for _, o := range objs {
		id := id(o, kind)
		owner := l.user(o.num("uid"))
		switch l.form {
		case formTime:
			switch kind {
			case applet.IPCQueue:
				fmt.Fprintf(w, "%-8d %-10.10s %-20.16s %-20.16s %-20.16s\n", id, owner,
					l.shortTime(o.num("stime")), l.shortTime(o.num("rtime")), l.shortTime(o.num("ctime")))
			case applet.IPCShared:
				fmt.Fprintf(w, "%-10d %-10.10s %-20.16s %-20.16s %-20.16s\n", id, owner,
					l.shortTime(o.num("atime")), l.shortTime(o.num("dtime")), l.shortTime(o.num("ctime")))
			default:
				fmt.Fprintf(w, "%-8d %-10.10s  %-26.24s %-26.24s\n", id, owner,
					l.longTime(o.num("otime")), l.longTime(o.num("ctime")))
			}
		case formPID:
			if kind == applet.IPCQueue {
				fmt.Fprintf(w, "%-8d %-10.10s  %5d     %5d\n", id, owner, o.num("lspid"), o.num("lrpid"))
			} else {
				fmt.Fprintf(w, "%-10d %-10.10s %-10d %-10d\n", id, owner, o.num("cpid"), o.num("lpid"))
			}
		case formCreator:
			fmt.Fprintf(w, "%-10d %-10o %-10.10s %-10.10s %-10.10s %-10.10s\n", id, o.perms()&0o777,
				l.user(o.num("cuid")), l.group(o.num("cgid")), owner, l.group(o.num("gid")))
		default:
			fmt.Fprintf(w, "0x%08x %-10d %-10.10s %-10o ", o.key(), id, owner, o.perms()&0o777)
			switch kind {
			case applet.IPCQueue:
				fmt.Fprintf(w, "%s %-12d\n", l.size(o.unum("cbytes"), 12), o.unum("qnum"))
			case applet.IPCShared:
				dest, locked := "", ""
				if o.perms()&shmDest != 0 {
					dest = "dest"
				}
				if o.perms()&shmLocked != 0 {
					locked = "locked"
				}
				fmt.Fprintf(w, "%s %-10d %-6s %-6s\n", l.size(o.unum("size"), 10), o.unum("nattch"), dest, locked)
			default:
				fmt.Fprintf(w, "%-10d\n", o.unum("nsems"))
			}
		}
	}
}

// The bits of the mode of a segment of shared memory that its status shows.
const (
	shmDest   = 0o1000
	shmLocked = 0o2000
)

// user returns the name of the user uid, or its number.
func (l *lister) user(uid int64) string {
	if name, ok := l.names[uid]; ok {
		return name
	}
	name := strconv.FormatInt(uid, 10)
	if users := l.inv.Host.Users; users != nil {
		if u, err := users.LookupUser("", int(uid), true); err == nil {
			name = u.Name
		}
	}
	if l.names == nil {
		l.names = make(map[int64]string)
	}
	l.names[uid] = name
	return name
}

// group returns the name of the group gid, or its number.
func (l *lister) group(gid int64) string {
	if name, ok := l.groups[gid]; ok {
		return name
	}
	name := strconv.FormatInt(gid, 10)
	if users := l.inv.Host.Users; users != nil {
		if g, err := users.LookupGroup("", int(gid), true); err == nil {
			name = g.Name
		}
	}
	if l.groups == nil {
		l.groups = make(map[int64]string)
	}
	l.groups[gid] = name
	return name
}

// notSet is the text of a time that is 0.
const notSet = "Not set"

// longTime returns the time t as ctime writes it, without its newline.
func (l *lister) longTime(t int64) string {
	if t == 0 {
		return notSet
	}
	return time.Unix(t, 0).In(l.loc).Format("Mon Jan _2 15:04:05 2006")
}

// shortTime returns the time t as ctime writes it, without the day of the
// week.
func (l *lister) shortTime(t int64) string {
	if t == 0 {
		return notSet
	}
	return time.Unix(t, 0).In(l.loc).Format("Jan _2 15:04:05 2006")
}

// readNumbers reads the numbers of the file name of /proc/sys/kernel.
func (l *lister) readNumbers(name string) []uint64 {
	return l.numbers("sys/kernel/" + name)
}

// numbers reads the numbers of the file name of /proc.
func (l *lister) numbers(name string) []uint64 {
	var nums []uint64
	if l.inv.Host.Procs == nil {
		return nil
	}
	buf, err := l.inv.Host.Procs.ReadFile(0, name)
	if err != nil {
		return nil
	}
	for _, f := range strings.Fields(string(buf)) {
		n, _ := strconv.ParseUint(f, 10, 64)
		nums = append(nums, n)
	}
	return nums
}

// kernelNumber reads the first number of the file name of
// /proc/sys/kernel, or 0.
func (l *lister) kernelNumber(name string) uint64 {
	if n := l.readNumbers(name); len(n) > 0 {
		return n[0]
	}
	return 0
}

// limits writes the limits of the kind kind.
func (l *lister) limits(kind applet.IPCKind) {
	w := l.out
	switch kind {
	case applet.IPCQueue:
		fmt.Fprintf(w, "max queues system wide = %d\n", l.kernelNumber("msgmni"))
		if l.unit == unitHuman {
			fmt.Fprintf(w, "max size of message = %s\n", l.human(l.kernelNumber("msgmax")))
			fmt.Fprintf(w, "default max size of queue = %s\n", l.human(l.kernelNumber("msgmnb")))
		} else {
			fmt.Fprintf(w, "max size of message (bytes) = %d\n", l.kernelNumber("msgmax"))
			fmt.Fprintf(w, "default max size of queue (bytes) = %d\n", l.kernelNumber("msgmnb"))
		}
	case applet.IPCShared:
		shmmax, shmall := l.kernelNumber("shmmax"), l.kernelNumber("shmall")
		fmt.Fprintf(w, "max number of segments = %d\n", l.kernelNumber("shmmni"))
		total := min(shmall, math.MaxUint64/l.pageSize) * l.pageSize
		switch l.unit {
		case unitHuman:
			fmt.Fprintf(w, "max seg size = %s\n", l.human(shmmax))
			fmt.Fprintf(w, "max total shared memory = %s\n", l.human(total))
			w.WriteString("min seg size = 1B\n")
		case unitBytes:
			fmt.Fprintf(w, "max seg size (bytes) = %d\n", shmmax)
			fmt.Fprintf(w, "max total shared memory (bytes) = %d\n", total)
			w.WriteString("min seg size (bytes) = 1\n")
		default:
			kpp := max(l.pageSize/1024, 1)
			fmt.Fprintf(w, "max seg size (kbytes) = %d\n", shmmax/1024)
			fmt.Fprintf(w, "max total shared memory (kbytes) = %d\n", min(shmall, math.MaxUint64/kpp)*kpp)
			w.WriteString("min seg size (bytes) = 1\n")
		}
	default:
		sem := l.readNumbers("sem")
		for len(sem) < 4 {
			sem = append(sem, 0)
		}
		fmt.Fprintf(w, "max number of arrays = %d\n", sem[3])
		fmt.Fprintf(w, "max semaphores per array = %d\n", sem[0])
		fmt.Fprintf(w, "max semaphores system wide = %d\n", sem[1])
		fmt.Fprintf(w, "max ops per semop call = %d\n", sem[2])
		fmt.Fprintf(w, "semaphore max value = %d\n", semvmx)
	}
}

// summary writes how much of the kind kind is in use.
func (l *lister) summary(kind applet.IPCKind) {
	w := l.out
	objs, _ := readObjects(l.inv.Host.Procs, kind)
	switch kind {
	case applet.IPCQueue:
		var headers, space uint64
		for _, o := range objs {
			headers += o.unum("qnum")
			space += o.unum("cbytes")
		}
		fmt.Fprintf(w, "allocated queues = %d\n", len(objs))
		fmt.Fprintf(w, "used headers = %d\n", headers)
		switch l.unit {
		case unitHuman:
			fmt.Fprintf(w, "used space = %s\n", l.human(space))
		case unitBytes:
			fmt.Fprintf(w, "used space (bytes) = %d\n", space)
		default:
			fmt.Fprintf(w, "used space = %d bytes\n", space)
		}
	case applet.IPCShared:
		var pages, rss, swap uint64
		counted := true
		for _, o := range objs {
			if _, ok := o["rss"]; !ok {
				counted = false
			}
			pages += (o.unum("size") + l.pageSize - 1) / l.pageSize
			rss += o.unum("rss") / l.pageSize
			swap += o.unum("swap") / l.pageSize
		}
		fmt.Fprintf(w, "segments allocated %d\n", len(objs))
		fmt.Fprintf(w, "pages allocated %d\n", pages)
		if counted {
			// macOS and the BSD systems do not count these pages.
			fmt.Fprintf(w, "pages resident  %d\n", rss)
			fmt.Fprintf(w, "pages swapped   %d\n", swap)
		}
		w.WriteString("Swap performance: 0 attempts\t 0 successes\n")
	default:
		var sems uint64
		for _, o := range objs {
			sems += o.unum("nsems")
		}
		fmt.Fprintf(w, "used arrays = %d\n", len(objs))
		fmt.Fprintf(w, "allocated semaphores = %d\n", sems)
	}
}

// details writes the object id of the kind kind.
func (l *lister) details(ctx context.Context, kind applet.IPCKind, id int64) {
	w := l.out
	objs, _ := readObjects(l.inv.Host.Procs, kind)
	var o object
	for _, obj := range objs {
		if obj.num(kinds[kind].id) == id {
			o = obj
			break
		}
	}
	if o == nil {
		l.inv.Errorf("id %d not found", id)
		return
	}
	mode := o.perms()
	switch kind {
	case applet.IPCQueue:
		fmt.Fprintf(w, "\nMessage Queue msqid=%d\n", id)
		fmt.Fprintf(w, "uid=%d\tgid=%d\tcuid=%d\tcgid=%d\tmode=%#o\n", o.num("uid"), o.num("gid"), o.num("cuid"), o.num("cgid"), mode&0o777)
		// ipcs takes qbytes from IPC_STAT, and shows 0 when that fails,
		// as it does for a queue that the user cannot read.
		// macOS and the BSD systems list qbytes with the queue.
		qbytes := o.unum("qbytes")
		if q, ok := l.inv.Host.IPC.(applet.QueueBytesReader); ok {
			if n, err := q.QueueBytes(int(id)); err == nil {
				qbytes = n
			}
		}
		if l.unit == unitHuman {
			fmt.Fprintf(w, "csize=%s\tqsize=%s", l.human(o.unum("cbytes")), l.human(qbytes))
		} else {
			fmt.Fprintf(w, "cbytes=%d\tqbytes=%d", o.unum("cbytes"), qbytes)
		}
		fmt.Fprintf(w, "\tqnum=%d\tlspid=%d\tlrpid=%d\n", o.unum("qnum"), o.num("lspid"), o.num("lrpid"))
		fmt.Fprintf(w, "send_time=%-26.24s\n", l.longTime(o.num("stime")))
		fmt.Fprintf(w, "rcv_time=%-26.24s\n", l.longTime(o.num("rtime")))
		fmt.Fprintf(w, "change_time=%-26.24s\n", l.longTime(o.num("ctime")))
	case applet.IPCShared:
		fmt.Fprintf(w, "\nShared memory Segment shmid=%d\n", id)
		fmt.Fprintf(w, "uid=%d\tgid=%d\tcuid=%d\tcgid=%d\n", o.num("uid"), o.num("gid"), o.num("cuid"), o.num("cgid"))
		fmt.Fprintf(w, "mode=%#o\taccess_perms=%#o\n", mode, mode&0o777)
		if l.unit == unitHuman {
			fmt.Fprintf(w, "size=%s", l.human(o.unum("size")))
		} else {
			fmt.Fprintf(w, "bytes=%d", o.unum("size"))
		}
		fmt.Fprintf(w, "\tlpid=%d\tcpid=%d\tnattch=%d\n", o.num("lpid"), o.num("cpid"), o.unum("nattch"))
		fmt.Fprintf(w, "att_time=%-26.24s\n", l.longTime(o.num("atime")))
		fmt.Fprintf(w, "det_time=%-26.24s\n", l.longTime(o.num("dtime")))
		fmt.Fprintf(w, "change_time=%-26.24s\n", l.longTime(o.num("ctime")))
	default:
		fmt.Fprintf(w, "\nSemaphore Array semid=%d\n", id)
		fmt.Fprintf(w, "uid=%d\t gid=%d\t cuid=%d\t cgid=%d\n", o.num("uid"), o.num("gid"), o.num("cuid"), o.num("cgid"))
		fmt.Fprintf(w, "mode=%#o, access_perms=%#o\n", mode, mode&0o777)
		nsems := o.unum("nsems")
		fmt.Fprintf(w, "nsems = %d\n", nsems)
		fmt.Fprintf(w, "otime = %-26.24s\n", l.longTime(o.num("otime")))
		fmt.Fprintf(w, "ctime = %-26.24s\n", l.longTime(o.num("ctime")))
		fmt.Fprintf(w, "%-10s %-10s %-10s %-10s %-10s\n", "semnum", "value", "ncount", "zcount", "pid")
		for i := uint64(0); i < nsems && ctx.Err() == nil; i++ {
			var s applet.Semaphore
			if ipc := l.inv.Host.IPC; ipc != nil {
				s, _ = ipc.Semaphore(int(id), int(i))
			}
			fmt.Fprintf(w, "%-10d %-10d %-10d %-10d %-10d\n", i, s.Value, s.NCount, s.ZCount, s.PID)
		}
	}
	w.WriteString("\n")
}

// human returns the size n with a unit and with the decimal sign of the locale.
func (l *lister) human(n uint64) string { return l.signs().Swap(human(n)) }

// human returns the size n with a unit of one letter, as util-linux writes
// it: 1000B, 12K, 1.5M.
func human(n uint64) string {
	const letters = "BKMGTPE"
	exp := 0
	for exp < len(letters)-1 && n >= 1<<(10*(exp+1)) {
		exp++
	}
	if exp == 0 {
		return strconv.FormatUint(n, 10) + "B"
	}
	shift := uint(10 * exp)
	whole := n >> shift
	frac := n & (1<<shift - 1)
	// The fraction in thousandths of a unit of 1024, rounded to tenths.
	dec := (frac>>(shift-10) + 50) / 100
	if dec == 10 {
		whole, dec = whole+1, 0
	}
	if dec == 0 {
		return fmt.Sprintf("%d%c", whole, letters[exp])
	}
	return fmt.Sprintf("%d.%d%c", whole, dec, letters[exp])
}
