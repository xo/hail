package lsof

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/sockets"
	"github.com/xo/hail/vfs"
)

// process is a process, or a thread of one, with the files to list.
type process struct {
	pid, ppid, pgid int
	// tid is the thread, or 0 for the process itself.
	tid      int
	uid      int
	login    string
	comm     string
	taskComm string
	files    []*file
	// seen says that the process has a file that counts for -K.
	seen bool
}

// file is an open file.
type file struct {
	// fd is the number of the descriptor, and name what the column FD shows
	// for a file without one, such as "cwd". unknownFD says that the system
	// does not give the number.
	fd        int
	fdName    string
	unknownFD bool
	access    byte
	lock      byte
	kind      string

	flags    uint64
	hasFlags bool
	// device is the text of the column DEVICE, and socketDev says that it is
	// not a device but what stands for a socket.
	device    string
	socketDev bool
	// fileDev is the device that holds the file, and rdev the device that the
	// file names. pathDev is the device that the path of a map has.
	fileDev, rdev, pathDev uint64
	hasFileDev, hasRdev    bool

	size, offset       uint64
	hasSize, hasOffset bool
	nlink              uint64
	hasNlink           bool
	inode              uint64
	hasInode           bool
	proto              string

	// path is the name of the file, note a remark after it, and socketPath
	// the path of a socket of the kind unix.
	path, note, socketPath string
	// socket is the socket of a kind with addresses of IP that the tables of
	// TCP and UDP hold.
	socket *applet.Socket
	// state is the state of the socket, or "".
	state string
	// failed says that the system did not give the file.
	failed bool
}

// gatherer reads the open files.
type gatherer struct {
	inv    *applet.Invocation
	o      *options
	procs  applet.Procs
	files  openfiles.Reader
	names  *sockets.Names
	search *index
	mounts []openfiles.Mount
	// devices holds the type of the file system on each device.
	devices map[uint64]string
	uid     int
	logins  map[int]string

	stats map[string]statAnswer
	locks map[lockKey]byte
	table *socketIndex
	// foundNFS says that a file on NFS was there, and foundTasks that a
	// process with threads was.
	foundNFS, foundTasks bool
	noFiles, noFilesSeen bool
	mountSpace           map[int]string
	// err is the error of a search with an expression of -c that did not end.
	err error
}

// statAnswer is the answer to a stat of a path.
type statAnswer struct {
	info fs.FileInfo
	err  error
}

// lockKey names a locked file of a process.
type lockKey struct {
	pid        int
	dev, inode uint64
}

// newGatherer returns the gatherer for the options o.
func newGatherer(inv *applet.Invocation, o *options, names *sockets.Names) (*gatherer, error) {
	procs, err := proc.Procs(inv)
	if err != nil {
		return nil, fmt.Errorf("reading the processes: %w", err)
	}
	g := &gatherer{inv: inv, o: o, procs: procs, files: openfiles.New(procs), names: names, logins: make(map[int]string), uid: -1}
	if inv.Host.Users != nil {
		if ids, err := inv.Host.Users.IDs(); err == nil {
			g.uid = ids.UID
		}
	}
	self, _ := proc.Self(inv)
	g.mounts, _ = g.files.Mounts(self)
	g.devices = make(map[uint64]string)
	for _, m := range g.mounts {
		g.devices[joinDevice(m.Major, m.Minor)] = m.Type
	}
	return g, nil
}

// safe returns s without a control character.
func (g *gatherer) safe(s string) string {
	return escape(s, g.inv.UTF8(), false)
}

// gather returns the processes with the files that the options select.
func (g *gatherer) gather(ctx context.Context) ([]*process, error) {
	g.stats, g.locks, g.table, g.mountSpace = make(map[string]statAnswer), nil, nil, make(map[int]string)
	pids, err := g.procs.PIDs()
	if err != nil {
		return nil, fmt.Errorf("listing the processes: %w", err)
	}
	self, _ := proc.Self(g.inv)
	var list []*process
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, ok := g.process(pid)
		if !ok {
			continue
		}
		all, ok := g.selectProcess(p)
		if g.err != nil {
			return nil, g.err
		}
		if !ok {
			continue
		}
		var tids []int
		// Without -K, the threads of hail itself are only noise.
		if g.o.tasks || !g.o.noTasks && !g.o.selects() && pid != self {
			if t := proc.Tasks(g.procs, pid); len(t) > 1 {
				tids = t
			}
		}
		if g.o.tasksOnly && g.o.and && tids == nil {
			continue
		}
		if g.fill(ctx, p, all); len(p.files) > 0 {
			list = append(list, p)
		}
		g.foundTasks = g.foundTasks || tids != nil && p.seen
		// Without -a, -K selects each thread with all its files.
		all = all || g.o.tasksOnly && !g.o.and
		for _, tid := range tids {
			if tid == pid {
				continue
			}
			t, err := proc.ReadTask(g.procs, pid, tid)
			if err != nil {
				continue
			}
			task := *p
			task.tid, task.taskComm, task.files = tid, t.Comm, nil
			if g.fill(ctx, &task, all); len(task.files) > 0 {
				list = append(list, &task)
			}
		}
	}
	return list, nil
}

// process reads the process pid.
func (g *gatherer) process(pid int) (*process, bool) {
	r, err := proc.Read(g.procs, pid)
	if err != nil {
		return nil, false
	}
	uid, ok := g.files.Owner(pid)
	if !ok {
		uid = r.IDs("Uid")[1]
	}
	return &process{
		pid: pid, uid: uid, login: g.login(pid, uid), comm: r.Comm,
		ppid: int(r.Field(proc.FieldPPID)), pgid: int(r.Field(proc.FieldPGRP)),
	}, true
}

// login returns the name of the user uid of the process pid, or its number.
func (g *gatherer) login(pid, uid int) string {
	if uid < 0 {
		// Not every user of Windows has a number.
		return proc.Account(g.procs, pid)
	}
	if s, ok := g.logins[uid]; ok {
		return s
	}
	s := strconv.Itoa(uid)
	if !g.o.noUsers && g.inv.Host.Users != nil {
		if u, err := g.inv.Host.Users.LookupUser("", uid, true); err == nil && u.Name != "" {
			s = u.Name
		}
	}
	g.logins[uid] = s
	return s
}

// selectProcess reports whether the options leave room for the process p, and
// whether they select all its files.
func (g *gatherer) selectProcess(p *process) (all, ok bool) {
	o := g.o
	if o.pgids.excludes(p.pgid) || o.pids.excludes(p.pid) || o.uids.excludes(p.uid) {
		return false, false
	}
	any, every := false, true
	for _, set := range []struct {
		*idSet
		n int
	}{{&o.pgids, p.pgid}, {&o.pids, p.pid}, {&o.uids, p.uid}} {
		if !set.selects() {
			continue
		}
		m := set.match(set.n)
		any, every = any || m, every && m
	}
	if o.and && !every {
		return false, false
	}
	for _, c := range o.commands {
		if c.not && strings.HasPrefix(p.comm, c.text) {
			return false, false
		}
	}
	if slices.ContainsFunc(o.commands, func(c *command) bool { return !c.not }) {
		switch m := g.matchCommand(p.comm); {
		case m:
			any = true
		case o.and:
			return false, false
		}
	}
	return any || !o.selects(), true
}

// matchCommand reports whether a value of -c names the command comm. A simple
// value comes before a regular expression.
func (g *gatherer) matchCommand(comm string) bool {
	for _, re := range []bool{false, true} {
		for _, c := range g.o.commands {
			if c.not || (c.re != nil) != re {
				continue
			}
			match := c.re == nil && strings.HasPrefix(comm, c.text)
			if c.re != nil {
				var err error
				if match, err = c.re.Match(comm); err != nil {
					g.err = fmt.Errorf("-c %s: %w", c.text, err)
				}
			}
			if match {
				c.found = true
				return true
			}
		}
	}
	return false
}

// fill reads the files of p, and keeps those that the options select. all
// says that the options select the process.
func (g *gatherer) fill(ctx context.Context, p *process, all bool) {
	keep := func(f *file) {
		ok, near := g.selectFile(f, all)
		if ok {
			p.files = append(p.files, f)
		}
		p.seen = p.seen || near
	}
	other := g.uid > 0 && p.uid >= 0 && p.uid != g.uid
	failure := func(f *file) {
		// The files of the processes of other users are not there to see, and
		// no line says so.
		if f.failed = true; g.o.warn && !other {
			f.kind = "unknown"
			keep(f)
		}
	}
	prefix := "/proc/" + strconv.Itoa(p.pid) + "/" + openfiles.Folder(p.tid)
	var exe *file
	for _, l := range []struct{ name, fd string }{{"cwd", "cwd"}, {"root", "rtd"}, {"exe", "txt"}} {
		target, err := g.files.Link(p.pid, p.tid, l.name)
		f := &file{fd: -1, fdName: l.fd, path: target}
		switch {
		case err == nil:
			g.describe(p, f, l.name)
			keep(f)
		case errors.Is(err, fs.ErrPermission):
			f.path, f.note = prefix+l.name, "(readlink: "+applet.ErrorText(err)+")"
			failure(f)
		}
		if l.name == "exe" && err == nil {
			exe = f
		}
	}
	ms, _ := g.files.Maps(p.pid, p.tid)
	for _, m := range ms {
		if f := g.mapped(p, m); exe == nil || !exe.hasInode || f.inode != exe.inode || f.fileDev != exe.fileDev {
			keep(f)
		}
	}
	ds, err := g.files.Descriptors(p.pid, p.tid)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		g.noFiles = true
	case errors.Is(err, fs.ErrPermission):
		failure(&file{fd: -1, fdName: "NOFD", path: prefix + "fd", note: "(opendir: " + applet.ErrorText(err) + ")"})
	}
	owned := g.ownedSockets(ctx, p)
	for _, d := range ds {
		// The sockets go between the files. The table of sockets tells more
		// about a descriptor than a path does.
		last := -1
		for len(owned) > 0 && !owned[0].unknownFD && owned[0].fd <= d.FD {
			last = owned[0].fd
			keep(owned[0])
			owned = owned[1:]
		}
		if last == d.FD {
			continue
		}
		f := &file{fd: d.FD, path: d.Target}
		if d.Err != nil {
			f.path, f.note = prefix+"fd/"+strconv.Itoa(d.FD), "(readlink: "+applet.ErrorText(d.Err)+")"
			failure(f)
			continue
		}
		g.descriptor(ctx, p, f)
		keep(f)
	}
	for _, f := range owned {
		keep(f)
	}
}

// selectFile reports whether the options select the file f of a process that
// they select when all is true. near is true when the file counts for -K: only
// the kinds of sockets matter for that.
func (g *gatherer) selectFile(f *file, all bool) (ok, near bool) {
	o := g.o
	in := slices.ContainsFunc(o.descriptors, func(r fdRange) bool {
		if r.name != "" {
			return f.fd < 0 && r.name == f.fdName
		}
		return f.fd >= r.low && f.fd <= r.high && !f.unknownFD
	})
	near = true
	if o.and && (o.unix || len(o.inet) > 0) {
		near = o.unix && f.kind == "unix" || len(o.inet) > 0 && f.socket != nil && f.socket.Kind.Inet()
	}
	if !g.stateOK(f) {
		return false, near
	}
	inet := g.matchInet(f)
	// With -a and -i or -U, only a socket counts as found.
	look := !f.failed && (!o.and || len(o.inet) == 0 && !o.unix || inet || f.kind == "unix")
	var item *item
	if look {
		item = g.search.find(f)
	}
	in = in != o.excludeFD
	any, every := all || o.descriptors != nil && in, true
	for _, c := range []struct{ asked, ok bool }{
		{len(o.inet) > 0, inet},
		{o.unix, f.kind == "unix"},
		{o.nfs, g.onNFS(f)},
		{len(o.names)+len(o.folders) > 0, item != nil},
	} {
		any = any || c.asked && c.ok
		every = every && (!c.asked || c.ok)
	}
	few := f.hasNlink && f.nlink < o.maxLinks
	any = any || o.limitLinks && few
	every = every && (o.descriptors == nil || in) && (!o.limitLinks || few)
	if o.and && !every || !o.and && !any {
		return false, near
	}
	if item != nil && !item.whole && !item.socket {
		f.path, f.note = item.name, ""
	}
	return true, near
}

// onNFS reports whether f is on a file system of NFS.
func (g *gatherer) onNFS(f *file) bool {
	kind := g.devices[f.fileDev]
	on := f.hasFileDev && (kind == "nfs" || kind == "nfs4")
	g.foundNFS = g.foundNFS || on
	return on
}

// matchInet reports whether a value of -i names the socket f.
func (g *gatherer) matchInet(f *file) bool {
	if f.socket == nil {
		return false
	}
	ok := false
	for _, s := range g.o.inet {
		if s.match(f.socket) {
			s.found, ok = true, true
		}
	}
	return ok
}

// stateOK reports whether the states of -s leave room for f.
func (g *gatherer) stateOK(f *file) bool {
	if f.socket == nil {
		return true
	}
	include, ok := false, false
	for _, s := range g.o.states {
		// Linux gives a connected socket of UDP a state of TCP too.
		same := f.state != "" && s.state == f.socket.State
		if s.not {
			if same {
				return false
			}
			continue
		}
		include = true
		if same {
			s.found, ok = true, true
		}
	}
	return !include || ok
}

// kinds are the types of files.
var kinds = []struct {
	mode fs.FileMode
	name string
}{
	{fs.ModeDir, "DIR"}, {fs.ModeSymlink, "LINK"}, {fs.ModeNamedPipe, "FIFO"}, {fs.ModeSocket, "sock"},
	{fs.ModeCharDevice, "CHR"}, {fs.ModeDevice, "BLK"},
}

// describe sets the details of the file f, which the link name of the process
// p names.
func (g *gatherer) describe(p *process, f *file, name string) {
	info, err := g.files.Stat(p.pid, p.tid, name)
	if errors.Is(err, errors.ErrUnsupported) {
		// Another system than Linux has no links to the open files, and only
		// a path leads to one.
		f.kind = "REG"
		if g.o.avoid {
			return
		}
		a := g.stat(f.path)
		if info, err = a.info, a.err; errors.Is(err, fs.ErrNotExist) {
			return
		}
	}
	if err != nil {
		f.kind, f.note = "unknown", "(stat: "+applet.ErrorText(err)+")"
		return
	}
	g.setInfo(f, info)
}

// setInfo sets what info says about f.
func (g *gatherer) setInfo(f *file, info fs.FileInfo) {
	f.kind = "REG"
	mode := info.Mode()
	for _, k := range kinds {
		if mode&k.mode != 0 {
			f.kind = k.name
			break
		}
	}
	f.hasSize = mode&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice) == 0
	f.size = uint64(max(info.Size(), 0))
	st, ok := vfs.StatOf(info)
	if !ok {
		return
	}
	f.fileDev, f.hasFileDev = st.Dev, true
	f.inode, f.hasInode = st.Ino, st.Ino != 0
	f.nlink, f.hasNlink = st.Nlink, true
	f.device = deviceText(st.Dev)
	if f.kind == "CHR" || f.kind == "BLK" {
		f.rdev, f.hasRdev, f.device = st.Rdev, true, deviceText(st.Rdev)
	}
}

// stat describes the file at the path name, and keeps the answer, because many
// processes map the same files.
func (g *gatherer) stat(name string) statAnswer {
	a, ok := g.stats[name]
	if !ok {
		if g.o.avoid {
			a.err = errors.ErrUnsupported
		} else {
			a.info, a.err = g.inv.Stat(name)
		}
		g.stats[name] = a
	}
	return a
}

// mapped returns the file of the map m of the process p.
func (g *gatherer) mapped(p *process, m openfiles.Map) *file {
	f := &file{
		fd: -1, fdName: "mem", kind: "REG", path: m.Path, inode: m.Inode, hasInode: true,
		device: fmt.Sprintf("%d,%d", m.Major, m.Minor), fileDev: joinDevice(m.Major, m.Minor), hasFileDev: true,
	}
	if m.Deleted {
		f.fdName = "DEL"
		return f
	}
	if g.o.avoid {
		return f
	}
	a := g.stat(m.Path)
	if !g.files.Links() {
		// The maps of the other systems hold a path, and not always a device
		// and an inode.
		f.hasFileDev, f.hasInode = f.fileDev != 0, f.inode != 0
		if !f.hasFileDev {
			f.device = ""
		}
		if st, ok := vfs.StatOf(a.info); a.err == nil && (!ok || !f.hasInode || st.Ino == f.inode) {
			g.setInfo(f, a.info)
		}
		return f
	}
	if !g.sameFile(f, a) {
		// The process can see another tree of folders.
		if b, ok := g.statInside(p, m.Path); ok && g.sameFile(f, b) {
			a = b
		}
	}
	if a.err != nil {
		f.note = "(stat: " + applet.ErrorText(a.err) + ")"
		return f
	}
	st, ok := vfs.StatOf(a.info)
	if !ok {
		return f
	}
	switch {
	case st.Dev != f.fileDev && st.Ino == f.inode:
		// A subvolume of btrfs has a device of its own in a map.
		f.note, f.pathDev = "(path dev="+deviceText(st.Dev)+")", st.Dev
	case st.Dev != f.fileDev:
		f.note = fmt.Sprintf("(path dev=%s, inode=%d)", deviceText(st.Dev), st.Ino)
	case st.Ino != f.inode:
		f.note = fmt.Sprintf("(path inode=%d)", st.Ino)
	default:
		device := f.device
		g.setInfo(f, a.info)
		f.device = device
	}
	if !g.o.warn {
		f.note = ""
	}
	return f
}

// sameFile reports whether a describes the mapped file f.
func (g *gatherer) sameFile(f *file, a statAnswer) bool {
	st, ok := vfs.StatOf(a.info)
	return a.err == nil && ok && st.Dev == f.fileDev && st.Ino == f.inode
}

// statInside describes the path name as the process p sees it, when p is in
// another namespace of mounts.
func (g *gatherer) statInside(p *process, name string) (statAnswer, bool) {
	space := func(pid int) string {
		s, ok := g.mountSpace[pid]
		if !ok {
			s, _ = g.files.Link(pid, 0, "ns/mnt")
			g.mountSpace[pid] = s
		}
		return s
	}
	self, _ := proc.Self(g.inv)
	if own, other := space(self), space(p.pid); own == other || other == "" {
		return statAnswer{}, false
	}
	info, err := g.files.Stat(p.pid, p.tid, "root"+name)
	return statAnswer{info, err}, true
}

// descriptor sets the details of the open file f of the process p.
func (g *gatherer) descriptor(ctx context.Context, p *process, f *file) {
	name := "fd/" + strconv.Itoa(f.fd)
	target := f.path
	g.describe(p, f, name)
	in, err := g.files.Info(p.pid, p.tid, f.fd)
	if err == nil {
		if g.files.Links() {
			// Another system than Linux gives only the access.
			f.offset, f.hasOffset = uint64(max(in.Pos, 0)), true
			f.flags, f.hasFlags = in.Flags, true
		}
		f.access = "rwuu"[in.Flags&3]
		if in.Flags&openfiles.OpenPath != 0 {
			f.access = 'u'
		}
	}
	if inode, ok := openfiles.SocketInode(target); ok {
		f.inode, f.hasInode = inode, true
		g.setSocket(ctx, p, f)
		return
	}
	if kind, _, ok := strings.Cut(target, ":["); ok && (kind == "pipe" || f.kind == "REG" && !strings.HasPrefix(target, "/")) {
		// A namespace is a file such as net:[4026531840].
		f.path = kind
	}
	if anon, ok := strings.CutPrefix(target, "anon_inode:"); ok {
		f.kind, f.path = "a_inode", anonName(anon, in)
		f.hasSize = true
	}
	if f.kind == "REG" && g.devices[f.fileDev] == "mqueue" {
		f.kind = "PSXMQ"
	}
	if f.hasInode {
		f.lock = g.lock(p.pid, f)
	}
}

// maxPolled is the most descriptors that the name of an epoll shows.
const maxPolled = 32

// anonName returns the name of an anonymous inode, with what the file fdinfo
// says about it.
func anonName(name string, in openfiles.Info) string {
	switch name {
	case "[eventfd]":
		if v, ok := in.Value("eventfd-id"); ok {
			return "[eventfd:" + v + "]"
		}
	case "[eventpoll]":
		// The kernel keeps them in the order of their addresses. lsof takes
		// the first ones, and then sorts them.
		fds, more := in.Values("tfd"), ""
		if len(fds) > maxPolled {
			fds, more = fds[:maxPolled], "..."
		}
		slices.SortFunc(fds, func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) })
		if len(fds) > 0 {
			return "[eventpoll:" + strings.Join(fds, ",") + more + "]"
		}
	case "[pidfd]":
		if v, ok := in.Value("Pid"); ok {
			return "[pidfd:" + v + "]"
		}
	}
	return name
}

// lock returns the letter for the locks that the process pid holds on the
// file f, from /proc/locks.
func (g *gatherer) lock(pid int, f *file) byte {
	if g.locks == nil {
		g.locks = make(map[lockKey]byte)
		b, _ := g.procs.ReadFile(0, "locks")
		for line := range strings.Lines(string(b)) {
			g.addLock(strings.Fields(line))
		}
	}
	if c := g.locks[lockKey{pid, f.fileDev, f.inode}]; c != 0 {
		return c
	}
	// A file on btrfs has the device of its subvolume, and the lock that of
	// the mount.
	if _, ok := g.devices[f.fileDev]; ok {
		return 0
	}
	for dev, kind := range g.devices {
		if c := g.locks[lockKey{pid, dev, f.inode}]; c != 0 && kind == "btrfs" {
			return c
		}
	}
	return 0
}

// addLock adds a line of /proc/locks: the number, the class, whether it is
// advisory, the type, the process, the file, the start and the end. A line
// with -> is of a process that waits.
func (g *gatherer) addLock(f []string) {
	if len(f) != 8 {
		return
	}
	pid, err1 := strconv.Atoi(f[4])
	major, rest, _ := strings.Cut(f[5], ":")
	minor, number, _ := strings.Cut(rest, ":")
	a, err2 := strconv.ParseUint(major, 16, 32)
	b, err3 := strconv.ParseUint(minor, 16, 32)
	inode, err4 := strconv.ParseUint(number, 10, 64)
	if errors.Join(err1, err2, err3, err4) != nil || pid <= 0 {
		return
	}
	c := byte('w')
	if f[3] == "READ" {
		c = 'r'
	}
	if f[6] == "0" && f[7] == "EOF" {
		c -= 'a' - 'A'
	}
	key := lockKey{pid, joinDevice(uint32(a), uint32(b)), inode}
	switch old := g.locks[key]; {
	case old == 0 || old == c:
	case old|0x20 == c|0x20:
		// Both are of one type, and one is of the whole file.
		c &^= 0x20
	default:
		c = 'u'
	}
	g.locks[key] = c
}

// deviceParts returns the major and the minor number of dev, as the system
// packs them.
func deviceParts(dev uint64) (major, minor uint64) {
	switch runtime.GOOS {
	case "darwin":
		return dev >> 24 & 0xff, dev & 0xffffff
	case "freebsd":
		return dev>>32&0xffffff00 | dev>>8&0xff, dev>>24&0xff00 | dev&0xffff00ff
	case "netbsd":
		return dev >> 8 & 0xfff, dev>>12&0xfff00 | dev&0xff
	case "openbsd":
		return dev >> 8 & 0xff, dev>>8&0xffff00 | dev&0xff
	}
	return dev>>32&0xfffff000 | dev>>8&0xfff, dev>>12&0xffffff00 | dev&0xff
}

// joinDevice returns the number of the device major and minor.
func joinDevice(major, minor uint32) uint64 {
	a, b := uint64(major), uint64(minor)
	switch runtime.GOOS {
	case "darwin":
		return a<<24 | b
	case "freebsd":
		return (a&0xffffff00)<<32 | (a&0xff)<<8 | (b&0xff00)<<24 | b&0xffff00ff
	case "netbsd":
		return a<<8&0xfff00 | b<<12&0xfff00000 | b&0xff
	case "openbsd":
		return a<<8&0xff00 | b<<8&0xffff0000 | b&0xff
	}
	return (a&0xfffff000)<<32 | (a&0xfff)<<8 | (b&0xffffff00)<<12 | b&0xff
}

// deviceText returns the numbers of dev as the column DEVICE shows them.
func deviceText(dev uint64) string {
	major, minor := deviceParts(dev)
	return strconv.FormatUint(major, 10) + "," + strconv.FormatUint(minor, 10)
}
