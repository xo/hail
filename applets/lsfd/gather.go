package lsfd

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/vfs"
)

// task is a process, or a thread of one.
type task struct {
	*proc.Proc
	pid, tid int
	uid      int
	kernel   bool
	// waits holds the descriptors that the task waits for.
	waits map[int]bool
}

// folder returns the thread for the names in the folder of the process, which
// is 0 for the first one.
func (t *task) folder() int {
	if t.tid == t.pid {
		return 0
	}
	return t.tid
}

// failure says which call did not describe a file.
type failure struct {
	call string
	err  error
}

// errnoNames holds the errors of the calls that describe a file of a process.
var errnoNames = [...]struct {
	err  error
	name string
}{
	{syscall.EACCES, "EACCES"},
	{syscall.EPERM, "EPERM"},
	{syscall.ENOENT, "ENOENT"},
	{syscall.ESRCH, "ESRCH"},
	{syscall.EIO, "EIO"},
	{syscall.ENOTCONN, "ENOTCONN"},
	{syscall.ENAMETOOLONG, "ENAMETOOLONG"},
	{syscall.ENOTDIR, "ENOTDIR"},
	{syscall.ELOOP, "ELOOP"},
	{syscall.EINVAL, "EINVAL"},
}

// String returns f as the source of a file.
func (f *failure) String() string {
	for _, e := range errnoNames {
		if errors.Is(f.err, e.err) {
			return f.call + ":" + e.name
		}
	}
	return f.call + ":error"
}

// file is a file that a task has.
type file struct {
	*task
	// assoc names the use of the file. It is empty for the descriptor fd.
	assoc string
	fd    int
	// target is the name that the kernel gives.
	target string
	failed *failure
	size   int64
	mode   fs.FileMode
	stat   vfs.FileStat
	class  class
	// info is what fdinfo says about a descriptor.
	info openfiles.Info
	// region is the map of a file in the memory.
	region *openfiles.Region
	// protocol is the name of the protocol of a socket.
	protocol string
}

// class is the type of a file, with a class for each type that lsfd knows
// more about.
type class int

const (
	classUnknown class = iota
	classRegular
	classFolder
	classChar
	classBlock
	classFIFO
	classLink
	classSocket
	// classAnon is an inode without a type and a name.
	classAnon
)

// gatherer reads the files of the processes.
type gatherer struct {
	inv     *applet.Invocation
	procs   applet.Procs
	reader  openfiles.Reader
	probe   applet.FileProber
	devices *devices
	threads bool
	files   []*file
	// spaces holds the mount namespaces whose mounts are known, and nets a
	// task in each network namespace.
	spaces map[string]bool
	nets   map[string]*task
	names  map[int]string
	// sockets holds the sockets by inode, and ends the files by what they
	// share. Each is nil until a column needs it.
	sockets map[uint64]*socket
	ends    map[endKey][]*file
	netns   map[*file]uint64
}

// newGatherer returns a gatherer for the system of inv.
func newGatherer(inv *applet.Invocation, threads bool) *gatherer {
	procs := inv.Host.Procs
	return &gatherer{
		inv: inv, procs: procs, reader: openfiles.New(procs), probe: inv.Host.FileProbe, devices: readDevices(procs), threads: threads,
		spaces: make(map[string]bool), nets: make(map[string]*task), names: make(map[int]string), netns: make(map[*file]uint64),
	}
}

// kernelThread is the flag PF_KTHREAD of a process, and fieldFlags the field of
// stat with the flags.
const (
	kernelThread = 0x200000
	fieldFlags   = 9
)

// gather reads the files of the processes pids, or of every process when pids
// is nil. A process that ends is left out.
func (g *gatherer) gather(ctx context.Context, pids []int) error {
	if pids == nil {
		var err error
		if pids, err = g.procs.PIDs(); err != nil {
			return err
		}
		slices.Sort(pids)
	}
	if self, ok := proc.Self(g.inv); ok {
		if list, err := g.reader.Mounts(self); err == nil {
			g.addMounts(list)
		}
	}
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := g.task(pid, pid)
		if t == nil || t.kernel && !g.threads {
			continue
		}
		g.gatherTask(t, nil)
		if !g.threads {
			continue
		}
		tids := proc.Tasks(g.procs, pid)
		slices.Sort(tids)
		for _, tid := range tids {
			if tid == pid {
				continue
			}
			if other := g.task(pid, tid); other != nil {
				g.gatherTask(other, t)
			}
		}
	}
	return ctx.Err()
}

// task reads the thread tid of the process pid, or returns nil when it ended.
func (g *gatherer) task(pid, tid int) *task {
	t := &task{pid: pid, tid: tid}
	var err error
	if t.folder() == 0 {
		t.Proc, err = proc.Read(g.procs, pid)
	} else {
		t.Proc, err = proc.ReadTask(g.procs, pid, tid)
	}
	if err != nil {
		return nil
	}
	t.kernel = t.Field(fieldFlags)&kernelThread != 0
	// The effective user is the second one.
	t.uid = t.IDs("Uid")[1]
	return t
}

// links holds the files of a task that a link names, in their order, before
// and after the pidfd. The name of the namespace of new children is short.
var links = [...]struct{ name, assoc string }{
	{"exe", "exe"},
	{"cwd", "cwd"},
	{"root", "rtd"},
	{"", "pidfs"},
	{"ns/cgroup", "cgroup"},
	{"ns/ipc", "ipc"},
	{"ns/mnt", "mnt"},
	{"ns/net", "net"},
	{"ns/pid", "pid"},
	{"ns/pid_for_children", "pid4c"},
	{"ns/time", "time"},
	{"ns/time_for_children", "time4c"},
	{"ns/user", "user"},
	{"ns/uts", "uts"},
}

// gatherTask reads the files of t. first is the process of a thread, whose
// files the thread does not show again.
func (g *gatherer) gatherTask(t, first *task) {
	shares := func(p applet.TaskPart) bool {
		if first == nil || g.probe == nil {
			return first != nil
		}
		// A thread that cannot be compared can have files of its own.
		same, _ := g.probe.Shares(t.pid, t.tid, p)
		return same
	}
	folders := !shares(applet.TaskFolders)
	for _, l := range links {
		switch {
		case l.name == "":
			if first == nil {
				g.pidfd(t)
			}
		case l.assoc != "cwd" && l.assoc != "rtd" || folders:
			g.link(t, l.name, l.assoc)
		}
	}
	if first == nil {
		g.mounts(t)
	}
	if !shares(applet.TaskMemory) {
		g.maps(t)
	}
	if !shares(applet.TaskFiles) {
		g.descriptors(t)
	}
}

// add adds f to the files.
func (g *gatherer) add(f *file) {
	g.files = append(g.files, f)
}

// link adds the file that the link name of t names.
func (g *gatherer) link(t *task, name, assoc string) {
	f := &file{task: t, assoc: assoc, fd: -1}
	target, err := g.reader.Link(t.pid, t.folder(), name)
	switch {
	case errors.Is(err, fs.ErrNotExist) && strings.HasPrefix(name, "ns/"):
		// The kernel has no such namespace.
		return
	case err != nil:
		f.failed = &failure{"readlink", err}
	default:
		f.target = target
		info, err := g.reader.Stat(t.pid, t.folder(), name)
		f.describe(info, err)
	}
	if assoc == "net" && f.failed == nil && g.nets[target] == nil {
		g.nets[target] = t
	}
	g.add(f)
}

// describe fills f from info, or from the error of stat.
func (f *file) describe(info fs.FileInfo, err error) {
	var st *vfs.FileStat
	if err == nil {
		var ok bool
		if st, ok = vfs.StatOf(info); !ok {
			err = errors.ErrUnsupported
		}
	}
	if err != nil {
		f.failed = &failure{"stat", err}
		return
	}
	f.stat, f.size, f.mode = *st, info.Size(), info.Mode()
	switch f.mode.Type() {
	case fs.ModeDir:
		f.class = classFolder
	case fs.ModeDevice:
		f.class = classBlock
	case fs.ModeDevice | fs.ModeCharDevice:
		f.class = classChar
	case fs.ModeNamedPipe:
		f.class = classFIFO
	case fs.ModeSymlink:
		f.class = classLink
	case fs.ModeSocket:
		f.class = classSocket
	case 0:
		f.class = classRegular
		// Go does not tell an inode without a type from a regular file. The
		// kernel gives such an inode only to a file without a path.
		if strings.HasPrefix(f.target, anonPrefix) {
			f.class = classAnon
		}
	}
}

// anonPrefix is the start of the name of a file without an inode of its own.
const anonPrefix = "anon_inode:"

// pidfd adds the descriptor that the applet opens for the process of t.
func (g *gatherer) pidfd(t *task) {
	if g.probe == nil {
		return
	}
	info, text, err := g.probe.PIDFD(t.pid)
	if err != nil {
		return
	}
	f := &file{task: t, assoc: "pidfs", fd: -1, target: anonPrefix + "[pidfd]"}
	f.describe(info, nil)
	f.info, _ = openfiles.ParseInfo(text)
	f.info.Pos, f.info.Flags = 0, 0
	g.add(f)
}

// mounts reads the mounts of the namespace of t, one time for each namespace.
func (g *gatherer) mounts(t *task) {
	space, err := g.reader.Link(t.pid, 0, "ns/mnt")
	if err != nil || g.spaces[space] {
		return
	}
	g.spaces[space] = true
	if list, err := g.reader.Mounts(t.pid); err == nil {
		g.addMounts(list)
	}
}

// maps adds the files that t maps.
func (g *gatherer) maps(t *task) {
	regions, err := g.reader.Regions(t.pid, t.folder())
	if err != nil {
		return
	}
	known := make(map[string]fs.FileInfo)
	for i := range regions {
		r := &regions[i]
		f := &file{task: t, assoc: "mem", fd: -1, region: r, target: r.Path}
		if r.Deleted {
			f.target += deletedMark
		}
		if strings.HasSuffix(r.Mode, "s") {
			f.assoc = "shm"
		}
		info, ok := known[f.target]
		if !ok && strings.HasPrefix(f.target, "/") {
			info, _ = g.inv.Stat(f.target)
			known[f.target] = info
		}
		// The name can be that of another file now, and a process can have
		// other mounts.
		if st, ok := vfs.StatOf(info); !ok || newDevice(st.Dev) != (device{r.Major, r.Minor}) || st.Ino != r.Inode {
			name := "map_files/" + strconv.FormatUint(r.Start, 16) + "-" + strconv.FormatUint(r.End, 16)
			info, err := g.reader.Stat(t.pid, t.folder(), name)
			f.describe(info, err)
		} else {
			f.describe(info, nil)
		}
		g.add(f)
	}
}

// descriptors adds the open files of t.
func (g *gatherer) descriptors(t *task) {
	list, err := g.reader.Descriptors(t.pid, t.folder())
	if err != nil {
		return
	}
	first := len(g.files)
	for _, d := range list {
		f := &file{task: t, fd: d.FD, target: d.Target}
		name := "fd/" + strconv.Itoa(d.FD)
		if d.Err != nil {
			f.failed = &failure{"readlink", d.Err}
		} else {
			info, err := g.reader.Stat(t.pid, t.folder(), name)
			if errors.Is(err, fs.ErrNotExist) {
				// It closed since the list was read.
				continue
			}
			f.describe(info, err)
		}
		f.info, err = g.reader.Info(t.pid, t.folder(), d.FD)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if f.class == classSocket {
			f.protocol = g.reader.SocketProtocol(t.pid, t.folder(), d.FD)
		}
		g.add(f)
	}
	t.waits = make(map[int]bool)
	for _, f := range g.files[first:] {
		if f.anon() == "eventpoll" {
			for _, s := range f.info.Values("tfd") {
				if fd, err := strconv.Atoi(s); err == nil {
					t.waits[fd] = true
				}
			}
		}
	}
	g.polls(t)
}

// anon returns the class of an inode without a type, such as "eventfd", or "".
func (f *file) anon() string {
	if f.class != classAnon {
		return ""
	}
	name := strings.TrimPrefix(f.target, anonPrefix)
	return strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
}
