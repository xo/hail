package applet

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/vfs"
)

// This file holds the part Procs of the systems without the /proc of
// Linux: FreeBSD, NetBSD, OpenBSD, macOS and Windows. A procSource reads
// the processes and the counters through the calls of its system, and
// hostProcs writes them in the layout of the files of /proc, so that ps, top
// and the other applets read one format on every system.
//
// The files procs_GOOS.go hold the calls. The files procdecode*.go turn the
// structures that the calls return into the types of this file. They build
// on every system, so that their tests run on Linux.

// The units in which /proc of Linux counts.
const (
	// procTick is a clock tick, sysconf(_SC_CLK_TCK) of Linux.
	procTick = 10 * time.Millisecond
	// procPage is the size of a page in stat and in vmstat. A system with
	// larger pages, such as macOS on arm64, is converted to it.
	procPage = 4096
)

// noID is the value of an ID that the system does not have.
const noID = -1

// procInfo is what a system says about one process.
type procInfo struct {
	pid, ppid, pgrp, session int
	// tty is the number of the terminal, as Stat gives it for the device,
	// or 0 for none. tpgid is the group in the foreground of the terminal.
	tty   uint64
	tpgid int
	// uids and gids hold the real, the effective and the saved ID.
	uids, gids [3]int
	groups     []int
	// user is the name of the user when it has no number, as that of a
	// service of Windows, and the system names it.
	user string
	// state is the letter of the state, as proc(5) of Linux gives it.
	state byte
	comm  string
	// forked says that the process did not call execve after its fork.
	// super says that it used the rights of the superuser.
	forked, super  bool
	minflt, majflt uint64
	// The times of the process, and of its children that ended.
	utime, stime, cutime, cstime time.Duration
	nice, threads, cpu           int
	// start is the time at which the process started, or the zero time.
	start time.Time
	// The sizes, in bytes. shared is the part of rss that the process can
	// share.
	vsize, rss, shared, text, data, stack uint64
	// wchan names what the process waits for.
	wchan string
	// The masks of signals. Bit 0 is the signal 1 of the system.
	pending, blocked, ignored, caught uint64
}

// procFile is an open file of a process that has a path.
type procFile struct {
	fd    int
	path  string
	read  bool
	write bool
}

// procMap is a map of the memory of a process.
type procMap struct {
	start, end, offset uint64
	// perms holds "rwxp", as /proc/PID/maps of Linux shows it.
	perms        string
	major, minor uint32
	inode        uint64
	path         string
	// The resident and the dirty bytes.
	rss, dirty uint64
}

// cpuTimes holds the ticks of a processor.
type cpuTimes struct {
	user, nice, system, idle, irq uint64
}

// add returns the sum of c and d.
func (c cpuTimes) add(d cpuTimes) cpuTimes {
	return cpuTimes{c.user + d.user, c.nice + d.nice, c.system + d.system, c.idle + d.idle, c.irq + d.irq}
}

// procSystem is what a system says about itself.
type procSystem struct {
	now, boot time.Time
	load      [3]float64
	lastPID   int
	// pidMax is one more than the largest ID of a process.
	pidMax int
	// cpus holds the times of each processor. total holds their sum when
	// the system does not give each one.
	cpus  []cpuTimes
	total cpuTimes
	// The memory, in bytes.
	mem memSizes
	// The counts since the system started. The sizes of pages in and out
	// are bytes.
	interrupts, switches, forks uint64
	faults, majorFaults         uint64
	pageIn, pageOut             uint64
	swapIn, swapOut             uint64
}

// memSizes holds the use of the memory, in bytes.
type memSizes struct {
	total, free, available     uint64
	buffers, cached, shared    uint64
	active, inactive           uint64
	swapTotal, swapFree        uint64
	commitLimit, commitCharged uint64
}

// procSource reads the processes of a system.
type procSource interface {
	// list returns every process, and one the process pid. one fails with
	// ESRCH when there is no such process.
	list() ([]procInfo, error)
	one(pid int) (procInfo, error)
	// args and environ return the arguments and the environment.
	args(pid int) ([]string, error)
	environ(pid int) ([]string, error)
	// link returns the path of "cwd", "root" or "exe".
	link(pid int, name string) (string, error)
	// files returns the open files, and maps the maps of the memory.
	files(pid int) ([]procFile, error)
	maps(pid int) ([]procMap, error)
	// boot returns the time at which the system started, system the
	// counters of the system, and mounts the folders at which file systems
	// are mounted.
	boot() (time.Time, error)
	system() (procSystem, error)
	mounts() ([]string, error)
	// ttyName names a terminal that is not a device under /dev.
	ttyName(tty uint64) (string, bool)
}

// ipcSource is a procSource of a system that has System V IPC.
type ipcSource interface {
	// ipcFile returns the file name of ipcFiles.
	ipcFile(name string) ([]byte, error)
}

// snapshotAge is how long a process of the last list answers a read.
const snapshotAge = time.Second

// hostProcs is the part Procs over a procSource.
//
// An applet lists the processes and then reads each one, so hostProcs keeps
// the last list, and takes each process from it instead of a call for each
// one. An entry answers one read of stat. A second read of stat, as of an
// applet that waits for a process to end, asks the system again.
type hostProcs struct {
	src procSource
	// commLen is the most bytes of the name of a command that the system
	// keeps.
	commLen int
	// dev holds /dev, to name the terminals.
	dev vfs.Namespace
	now func() time.Time

	mu    sync.Mutex
	at    time.Time
	last  map[int]*snapshotEntry
	ttys  map[uint64]string
	fdPID int
	fds   []procFile
}

// snapshotEntry is a process of the last list.
type snapshotEntry struct {
	info procInfo
	used bool
}

// newHostProcs returns the part Procs over src, whose names of commands have
// at most commLen bytes.
func newHostProcs(src procSource, commLen int) *hostProcs {
	return &hostProcs{src: src, commLen: commLen, dev: vfs.OS(), now: systemClock{}.Now}
}

// CommLen returns the most bytes that the name of a command in stat has. A
// longer name is cut. It is not a method of Procs, so an applet asserts it.
func (h *hostProcs) CommLen() int {
	return h.commLen
}

// missing returns err, or the error of a file of /proc that is not there
// when err says that there is no such process. The applets read /proc of
// Linux, where a process that ended has no folder.
func missing(pid int, name string, err error) error {
	if errors.Is(err, syscall.ESRCH) {
		return &fs.PathError{Op: "open", Path: procPath(pid, name), Err: syscall.ENOENT}
	}
	return err
}

// PIDs returns the IDs of the processes, in increasing order. The process 0
// of the BSD systems and of Windows is left out, because Linux has none.
func (h *hostProcs) PIDs() ([]int, error) {
	infos, err := h.src.list()
	if err != nil {
		return nil, fmt.Errorf("listing the processes: %w", err)
	}
	last := make(map[int]*snapshotEntry, len(infos))
	pids := make([]int, 0, len(infos))
	for _, p := range infos {
		if p.pid <= 0 || last[p.pid] != nil {
			continue
		}
		last[p.pid] = &snapshotEntry{info: p}
		pids = append(pids, p.pid)
	}
	slices.Sort(pids)
	h.mu.Lock()
	h.last, h.at = last, h.now()
	h.mu.Unlock()
	return pids, nil
}

// info returns the process pid: from the last list when it is new, and from
// the system otherwise. fresh asks for an entry that no earlier read of
// stat used.
func (h *hostProcs) info(pid int, fresh bool) (procInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if e := h.last[pid]; e != nil && now.Sub(h.at) < snapshotAge && (!fresh || !e.used) {
		e.used = e.used || fresh
		return e.info, nil
	}
	p, err := h.src.one(pid)
	if err != nil {
		delete(h.last, pid)
		return procInfo{}, err
	}
	if e := h.last[pid]; e != nil {
		e.info, e.used = p, true
	}
	return p, nil
}

// ReadFile returns the file name of the process pid, or of the system when
// pid is 0, in the layout of /proc of Linux.
func (h *hostProcs) ReadFile(pid int, name string) ([]byte, error) {
	if pid == 0 {
		return h.readSystem(name)
	}
	b, err := h.readProcess(pid, name)
	return b, missing(pid, name, err)
}

// readProcess returns the file name of the process pid.
func (h *hostProcs) readProcess(pid int, name string) ([]byte, error) {
	if pid < 0 {
		return nil, syscall.ESRCH
	}
	switch name {
	case "stat":
		p, err := h.info(pid, true)
		if err != nil {
			return nil, err
		}
		boot := time.Time{}
		if !p.start.IsZero() {
			if boot, err = h.src.boot(); err != nil {
				return nil, fmt.Errorf("reading the time of the start: %w", err)
			}
		}
		return p.stat(boot), nil
	case "status":
		p, err := h.info(pid, false)
		if err != nil {
			return nil, err
		}
		return p.status(), nil
	case "comm", "wchan":
		p, err := h.info(pid, false)
		if err != nil {
			return nil, err
		}
		if name == "wchan" {
			return []byte(p.wchan), nil
		}
		return []byte(p.comm + "\n"), nil
	case "cmdline":
		return nulList(h.src.args(pid))
	case "environ":
		return nulList(h.src.environ(pid))
	case "maps", "smaps":
		maps, err := h.src.maps(pid)
		if err != nil {
			return nil, err
		}
		return formatMaps(maps, name == "smaps"), nil
	case "mountinfo":
		points, err := h.src.mounts()
		if err != nil {
			return nil, err
		}
		return formatMounts(points), nil
	}
	if fd, ok := strings.CutPrefix(name, "fdinfo/"); ok {
		f, err := h.file(pid, fd)
		if err != nil {
			return nil, err
		}
		return f.fdinfo(), nil
	}
	return nil, &fs.PathError{Op: "open", Path: procPath(pid, name), Err: unsupported}
}

// fileMapper is a procSource that reads the maps of files alone, faster than
// all maps.
type fileMapper interface {
	fileMaps(pid int) ([]procMap, error)
}

// FileMaps returns the maps of the process pid that have a file, in the form
// of the file maps. It is not a method of Procs, so an applet asserts it.
func (h *hostProcs) FileMaps(pid int) ([]byte, error) {
	read := h.src.maps
	if fm, ok := h.src.(fileMapper); ok {
		read = fm.fileMaps
	}
	maps, err := read(pid)
	if err != nil {
		return nil, missing(pid, "maps", err)
	}
	var files []procMap
	for _, m := range maps {
		if strings.HasPrefix(m.path, "/") {
			files = append(files, m)
		}
	}
	return formatMaps(files, false), nil
}

// ReadLink returns the target of the link name of the process pid.
func (h *hostProcs) ReadLink(pid int, name string) (string, error) {
	if pid <= 0 {
		return "", missing(pid, name, syscall.ESRCH)
	}
	if fd, ok := strings.CutPrefix(name, "fd/"); ok {
		f, err := h.file(pid, fd)
		return f.path, missing(pid, name, err)
	}
	switch name {
	case "cwd", "root", "exe":
		s, err := h.src.link(pid, name)
		return s, missing(pid, name, err)
	}
	return "", &fs.PathError{Op: "readlink", Path: procPath(pid, name), Err: unsupported}
}

// ReadDir returns the names in the folder "fd" of the process pid: the open
// files that have a path. No system here gives the threads in "task".
func (h *hostProcs) ReadDir(pid int, name string) ([]string, error) {
	if name != "fd" || pid <= 0 {
		return nil, &fs.PathError{Op: "readdir", Path: procPath(pid, name), Err: unsupported}
	}
	files, err := h.src.files(pid)
	if err != nil {
		return nil, missing(pid, name, err)
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = strconv.Itoa(f.fd)
	}
	h.mu.Lock()
	h.fdPID, h.fds = pid, files
	h.mu.Unlock()
	return names, nil
}

// file returns the open file fd of the process pid, from the files that the
// last ReadDir listed when it listed those of pid.
func (h *hostProcs) file(pid int, fd string) (procFile, error) {
	h.mu.Lock()
	files, listed := h.fds, h.fdPID == pid
	h.mu.Unlock()
	if !listed {
		var err error
		if files, err = h.src.files(pid); err != nil {
			return procFile{}, err
		}
	}
	for _, f := range files {
		if strconv.Itoa(f.fd) == fd {
			return f, nil
		}
	}
	return procFile{}, &fs.PathError{Op: "readlink", Path: procPath(pid, "fd/"+fd), Err: fs.ErrNotExist}
}

// UserName returns the name of the user of the process pid, when the system
// has no number for that user but names it. It is not a method of Procs, so
// an applet asserts it.
func (h *hostProcs) UserName(pid int) (string, bool) {
	p, err := h.info(pid, false)
	return p.user, err == nil && p.user != ""
}

// ttyDirs are the folders that hold the terminals, and the prefix that a
// name in each has.
var ttyDirs = [...]string{"/dev", "/dev/pts"}

// TTYName returns the name of the terminal of the number tty, without
// /dev/, as the field 7 of stat gives the number. It reports false when it
// finds no such terminal. It is not a method of Procs, so an applet asserts
// it.
func (h *hostProcs) TTYName(tty int64) (string, bool) {
	if s, ok := h.src.ttyName(uint64(tty)); ok {
		return s, true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.ttys[uint64(tty)]; ok {
		return s, s != ""
	}
	// A terminal that is not there keeps an empty name until another
	// number comes that is not known.
	h.ttys = map[uint64]string{uint64(tty): ""}
	for _, dir := range ttyDirs {
		h.readTTYs(dir)
	}
	s := h.ttys[uint64(tty)]
	return s, s != ""
}

// readTTYs adds the terminals in the folder dir to h.ttys. In /dev itself,
// it looks only at the names of terminals, because the folder holds many
// other devices.
func (h *hostProcs) readTTYs(dir string) {
	fsys, rel, err := h.dev.Resolve(dir)
	if err != nil {
		return
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if dir == "/dev" && (!strings.HasPrefix(name, "tty") && name != "console" || name == "tty") {
			continue
		}
		fi, err := fs.Stat(fsys, path.Join(rel, name))
		if err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
			continue
		}
		if st, ok := vfs.StatOf(fi); ok && h.ttys[st.Rdev] == "" {
			h.ttys[st.Rdev] = strings.TrimPrefix(path.Join(dir, name), "/dev/")
		}
	}
}

// readSystem returns the file name of /proc itself.
func (h *hostProcs) readSystem(name string) ([]byte, error) {
	if _, ok := ipcFiles[name]; ok {
		if src, ok := h.src.(ipcSource); ok {
			return src.ipcFile(name)
		}
		return nil, &fs.PathError{Op: "open", Path: procPath(0, name), Err: unsupported}
	}
	switch name {
	case "uptime", "loadavg", "meminfo", "stat", "vmstat", "sys/kernel/pid_max":
	default:
		err := error(fs.ErrNotExist)
		if strings.HasPrefix(name, "net/") {
			err = unsupported
		}
		return nil, &fs.PathError{Op: "open", Path: procPath(0, name), Err: err}
	}
	s, err := h.src.system()
	if err != nil {
		return nil, fmt.Errorf("reading the counters of the system: %w", err)
	}
	switch name {
	case "uptime":
		return s.uptime(), nil
	case "meminfo":
		return s.meminfo()
	case "vmstat":
		return s.vmstat(), nil
	case "sys/kernel/pid_max":
		return fmt.Appendf(nil, "%d\n", s.pidMax), nil
	}
	// The counts of the processes come from the list of the processes. A
	// list that fails gives counts of 0.
	infos, _ := h.src.list()
	if name == "loadavg" {
		return s.loadavg(infos), nil
	}
	return s.stat(infos), nil
}

// ticks returns d in clock ticks.
func ticks(d time.Duration) int64 {
	return int64(max(d, 0) / procTick)
}

// flag returns bit when b is true.
func flag(b bool, bit int) int {
	if b {
		return bit
	}
	return 0
}

// The bits of the flags of stat that ps shows.
const (
	pfForkNoExec = 0x40
	pfSuperPriv  = 0x100
)

// stat returns the file stat of p on a system that started at boot. The
// fields that no system here gives are 0.
func (p *procInfo) stat(boot time.Time) []byte {
	start := int64(0)
	if !p.start.IsZero() {
		start = ticks(p.start.Sub(boot))
	}
	state := p.state
	if state == 0 {
		state = 'S'
	}
	flags := flag(p.forked, pfForkNoExec) | flag(p.super, pfSuperPriv)
	var b bytes.Buffer
	fmt.Fprintf(&b, "%d (%s) %c %d %d %d %d %d %d", p.pid, p.comm, state, p.ppid, p.pgrp, p.session, p.tty, p.tpgid, flags)
	fmt.Fprintf(&b, " %d 0 %d 0 %d %d %d %d", p.minflt, p.majflt, ticks(p.utime), ticks(p.stime), ticks(p.cutime), ticks(p.cstime))
	// The priority of Linux for the policy SCHED_OTHER is 20 and the nice
	// value.
	fmt.Fprintf(&b, " %d %d %d 0 %d %d %d %d", 20+p.nice, p.nice, max(p.threads, 1), start, p.vsize, p.rss/procPage, uint64(math.MaxUint64))
	// ps takes the size of the text from the two addresses of the code.
	fmt.Fprintf(&b, " 0 %d 0 0 0", p.text)
	const low = 1<<31 - 1
	fmt.Fprintf(&b, " %d %d %d %d", p.pending&low, p.blocked&low, p.ignored&low, p.caught&low)
	fmt.Fprintf(&b, " %d 0 0 17 %d 0 0 0 0 0 0 0 0 0 0 0 0 0\n", flag(p.wchan != "", 1), max(p.cpu, 0))
	return b.Bytes()
}

// status returns the file status of p. A line that the system does not
// give is left out.
func (p *procInfo) status() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "Name:\t%s\n", strings.ReplaceAll(p.comm, "\n", `\n`))
	fmt.Fprintf(&b, "Tgid:\t%d\nPid:\t%d\nPPid:\t%d\n", p.pid, p.pid, p.ppid)
	for _, l := range []struct {
		name string
		ids  [3]int
	}{{"Uid", p.uids}, {"Gid", p.gids}} {
		if l.ids[0] != noID {
			// The ID of the file system is the effective one.
			fmt.Fprintf(&b, "%s:\t%d\t%d\t%d\t%d\n", l.name, l.ids[0], l.ids[1], l.ids[2], l.ids[1])
		}
	}
	if len(p.groups) > 0 {
		b.WriteString("Groups:\t")
		for _, g := range p.groups {
			fmt.Fprintf(&b, "%d ", g)
		}
		b.WriteString("\n")
	}
	for _, l := range []struct {
		name string
		n    uint64
	}{
		{"VmSize", p.vsize}, {"VmRSS", p.rss}, {"RssAnon", p.rss - min(p.shared, p.rss)}, {"RssFile", p.shared},
		{"VmData", p.data}, {"VmStk", p.stack}, {"VmExe", p.text},
	} {
		if p.vsize != 0 {
			fmt.Fprintf(&b, "%s:\t%8d kB\n", l.name, l.n/1024)
		}
	}
	fmt.Fprintf(&b, "Threads:\t%d\n", max(p.threads, 1))
	fmt.Fprintf(&b, "SigPnd:\t%016x\nShdPnd:\t%016x\n", 0, p.pending)
	fmt.Fprintf(&b, "SigBlk:\t%016x\nSigIgn:\t%016x\nSigCgt:\t%016x\n", p.blocked, p.ignored, p.caught)
	return b.Bytes()
}

// nulList returns the strings of list, each followed by a NUL, as cmdline
// and environ hold them.
func nulList(list []string, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	for _, s := range list {
		b.WriteString(s)
		b.WriteByte(0)
	}
	return b.Bytes(), nil
}

// splitNUL returns the strings of b that a NUL ends. Bytes after the last
// NUL are a string too.
func splitNUL(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

// fdinfo returns the file fdinfo of f.
func (f *procFile) fdinfo() []byte {
	mode := 0
	switch {
	case f.read && f.write:
		mode = 2
	case f.write:
		mode = 1
	}
	return fmt.Appendf(nil, "pos:\t0\nflags:\t0%o\n", mode)
}

// formatMaps returns the maps ms as the file maps, or as the file smaps
// with the sizes of each.
func formatMaps(ms []procMap, sizes bool) []byte {
	var b bytes.Buffer
	for _, m := range ms {
		line := fmt.Sprintf("%08x-%08x %s %08x %02x:%02x %d", m.start, m.end, m.perms, m.offset, m.major, m.minor, m.inode)
		if m.path != "" {
			line = fmt.Sprintf("%-72s %s", line, strings.ReplaceAll(m.path, "\n", `\012`))
		}
		b.WriteString(line + "\n")
		if sizes {
			fmt.Fprintf(&b, "Size: %d kB\nRss: %d kB\nShared_Dirty: 0 kB\nPrivate_Dirty: %d kB\n", (m.end-m.start)/1024, m.rss/1024, m.dirty/1024)
		}
	}
	return b.Bytes()
}

// mountEscapes turns the bytes that mountinfo cannot hold into octal
// escapes.
var mountEscapes = strings.NewReplacer(" ", `\040`, "\t", `\011`, "\n", `\012`, `\`, `\134`)

// formatMounts returns the mount points as the file mountinfo. Only the
// fifth field holds a value.
func formatMounts(points []string) []byte {
	var b bytes.Buffer
	for i, p := range points {
		fmt.Fprintf(&b, "%d 0 0:%d / %s rw - none none rw\n", i+1, i+1, mountEscapes.Replace(p))
	}
	return b.Bytes()
}

// sum returns the times of all processors.
func (s *procSystem) sum() cpuTimes {
	if len(s.cpus) == 0 {
		return s.total
	}
	var c cpuTimes
	for _, d := range s.cpus {
		c = c.add(d)
	}
	return c
}

// uptime returns the file uptime: the time since the start, and the time
// that the processors were idle.
func (s *procSystem) uptime() []byte {
	up := max(s.now.Sub(s.boot), 0)
	idle := s.sum().idle
	return fmt.Appendf(nil, "%d.%02d %d.%02d\n", up/time.Second, up%time.Second/procTick, idle/100, idle%100)
}

// count returns the number of the processes of infos in the state state.
func count(infos []procInfo, state byte) int {
	n := 0
	for _, p := range infos {
		if p.pid > 0 && p.state == state {
			n++
		}
	}
	return n
}

// loadavg returns the file loadavg.
func (s *procSystem) loadavg(infos []procInfo) []byte {
	return fmt.Appendf(nil, "%.2f %.2f %.2f %d/%d %d\n", s.load[0], s.load[1], s.load[2], count(infos, 'R'), len(infos), s.lastPID)
}

// meminfo returns the file meminfo. It fails when the system did not give
// the size of the memory.
func (s *procSystem) meminfo() ([]byte, error) {
	m := s.mem
	if m.total == 0 {
		return nil, fmt.Errorf("the size of the memory: %w", unsupported)
	}
	var b bytes.Buffer
	for _, l := range []struct {
		name string
		n    uint64
	}{
		{"MemTotal", m.total}, {"MemFree", m.free}, {"MemAvailable", min(m.available, m.total)},
		{"Buffers", m.buffers}, {"Cached", m.cached}, {"SwapCached", 0},
		{"Active", m.active}, {"Inactive", m.inactive},
		{"SwapTotal", m.swapTotal}, {"SwapFree", min(m.swapFree, m.swapTotal)},
		{"Shmem", m.shared}, {"SReclaimable", 0},
		{"CommitLimit", m.commitLimit}, {"Committed_AS", m.commitCharged},
	} {
		fmt.Fprintf(&b, "%-15s %8d kB\n", l.name+":", l.n/1024)
	}
	return b.Bytes(), nil
}

// stat returns the file stat of the system.
func (s *procSystem) stat(infos []procInfo) []byte {
	var b bytes.Buffer
	line := func(name string, c cpuTimes) {
		fmt.Fprintf(&b, "%s %d %d %d %d 0 %d 0 0 0 0\n", name, c.user, c.nice, c.system, c.idle, c.irq)
	}
	line("cpu ", s.sum())
	for i, c := range s.cpus {
		line("cpu"+strconv.Itoa(i), c)
	}
	// Linux rounds the time of the start down.
	fmt.Fprintf(&b, "intr %d\nctxt %d\nbtime %d\nprocesses %d\n", s.interrupts, s.switches, s.boot.Unix(), s.forks)
	fmt.Fprintf(&b, "procs_running %d\nprocs_blocked %d\n", count(infos, 'R'), count(infos, 'D'))
	return b.Bytes()
}

// vmstat returns the file vmstat. pgpgin and pgpgout count kilobytes, and
// the swaps count pages.
func (s *procSystem) vmstat() []byte {
	return fmt.Appendf(nil, "pgpgin %d\npgpgout %d\npswpin %d\npswpout %d\npgfault %d\npgmajfault %d\n",
		s.pageIn/1024, s.pageOut/1024, s.swapIn/procPage, s.swapOut/procPage, s.faults, s.majorFaults)
}
