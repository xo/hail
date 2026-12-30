// Package openfiles reads the open files of the processes through the part
// Procs of the host: the descriptors, the folders, the program and the maps.
// The applets fuser, lsof, ss and netstat share it. Linux gives everything
// under /proc. The other systems give the parts that they know, in the same
// form.
package openfiles

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Reader reads the open files of the processes.
type Reader struct {
	procs applet.Procs
}

// New returns a reader over procs.
func New(procs applet.Procs) Reader {
	return Reader{procs: procs}
}

// dirReader is a part Procs that lists a folder of a process, as
// [applet.FileProcs] does.
type dirReader interface {
	ReadDir(pid int, name string) ([]string, error)
}

// statReader is a part Procs that describes the file that a link of a process
// names.
type statReader interface {
	Stat(pid int, name string, follow bool) (fs.FileInfo, error)
}

// xattrReader is a part Procs that reads the attributes of an open file.
type xattrReader interface {
	Getxattr(pid int, name, attr string) ([]byte, error)
}

// fileMapper is a part Procs that gives the maps of files alone, faster than
// all maps.
type fileMapper interface {
	FileMaps(pid int) ([]byte, error)
}

// Folder returns the folder of the thread tid of a process, or of the process
// itself when tid is 0, to put before a name.
func Folder(tid int) string {
	if tid == 0 {
		return ""
	}
	return "task/" + strconv.Itoa(tid) + "/"
}

// Descriptor is an open file of a process.
type Descriptor struct {
	// FD is the number of the descriptor.
	FD int
	// Target is what the link of the descriptor names, such as "/etc/passwd"
	// or "pipe:[123]".
	Target string
	// Err says why Target is not known.
	Err error
}

// Descriptors returns the descriptors of the process pid, or of its thread
// tid, in increasing order. A descriptor that closed since the list was read
// is left out. The error wraps errors.ErrUnsupported on a system that does
// not list the descriptors.
func (r Reader) Descriptors(pid, tid int) ([]Descriptor, error) {
	dir, ok := r.procs.(dirReader)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	folder := Folder(tid) + "fd"
	names, err := dir.ReadDir(pid, folder)
	if err != nil {
		return nil, err
	}
	ds := make([]Descriptor, 0, len(names))
	for _, name := range names {
		fd, err := strconv.Atoi(name)
		if err != nil || fd < 0 {
			continue
		}
		target, err := r.procs.ReadLink(pid, path.Join(folder, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		ds = append(ds, Descriptor{FD: fd, Target: target, Err: err})
	}
	slices.SortFunc(ds, func(a, b Descriptor) int { return a.FD - b.FD })
	return ds, nil
}

// Link returns the target of the link name of the process pid or of its
// thread tid, such as "cwd", "root" or "exe".
func (r Reader) Link(pid, tid int, name string) (string, error) {
	return r.procs.ReadLink(pid, Folder(tid)+name)
}

// Stat describes the open file that the link name of the process pid or of
// its thread tid names. The error wraps errors.ErrUnsupported on a system that
// has no such links.
func (r Reader) Stat(pid, tid int, name string) (fs.FileInfo, error) {
	s, ok := r.procs.(statReader)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return s.Stat(pid, Folder(tid)+name, true)
}

// Owner returns the user that has the folder of the process pid, which is the
// effective user of the process, unless the process hides from its user. ok
// is false where a system does not say it.
func (r Reader) Owner(pid int) (uid int, ok bool) {
	s, ok := r.procs.(statReader)
	if !ok {
		return 0, false
	}
	info, err := s.Stat(pid, ".", true)
	if err != nil {
		return 0, false
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		return 0, false
	}
	return st.UID, true
}

// SocketProtocol returns the name that the kernel gives to the protocol of
// the socket fd, such as "TCP", or "".
func (r Reader) SocketProtocol(pid, tid, fd int) string {
	x, ok := r.procs.(xattrReader)
	if !ok {
		return ""
	}
	b, err := x.Getxattr(pid, Folder(tid)+"fd/"+strconv.Itoa(fd), "system.sockprotoname")
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(b), "\x00")
}

// SocketInode returns the inode in the target of a link, such as
// "socket:[1234]".
func SocketInode(target string) (uint64, bool) {
	s, ok := strings.CutPrefix(target, "socket:[")
	if !ok {
		return 0, false
	}
	inode, err := strconv.ParseUint(strings.TrimSuffix(s, "]"), 10, 64)
	return inode, err == nil
}

// The bits of the flags of an open file, with the numbers of Linux.
const (
	WriteOnly = 1
	ReadWrite = 2
	OpenPath  = 0o10000000
)

// Info is what the file fdinfo says about a descriptor.
type Info struct {
	// Pos is the position in the file, and Flags the flags of the open file.
	Pos   int64
	Flags uint64
	lines []string
}

// Info returns what is known about the descriptor fd.
func (r Reader) Info(pid, tid, fd int) (Info, error) {
	b, err := r.procs.ReadFile(pid, Folder(tid)+"fdinfo/"+strconv.Itoa(fd))
	if err != nil {
		return Info{}, err
	}
	return ParseInfo(b)
}

// ParseInfo reads b, the text of a file in fdinfo.
func ParseInfo(b []byte) (Info, error) {
	in := Info{lines: strings.Split(string(b), "\n")}
	pos, _ := in.Value("pos")
	in.Pos, _ = strconv.ParseInt(pos, 10, 64)
	flags, ok := in.Value("flags")
	var err error
	if in.Flags, err = strconv.ParseUint(flags, 8, 64); err != nil || !ok {
		return in, errors.New("the flags of the open file are not a number")
	}
	return in, nil
}

// Value returns the value of the first line name of the file.
func (in Info) Value(name string) (string, bool) {
	for _, l := range in.lines {
		if v, ok := strings.CutPrefix(l, name+":"); ok {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// Values returns the first word after the name of each line name.
func (in Info) Values(name string) []string {
	vs := in.Lines(name + ":")
	n := 0
	for _, v := range vs {
		if f := strings.Fields(v); len(f) > 0 {
			vs[n] = f[0]
			n++
		}
	}
	return vs[:n]
}

// Lines returns what follows prefix in each line that starts with it.
func (in Info) Lines(prefix string) []string {
	var vs []string
	for _, l := range in.lines {
		if v, ok := strings.CutPrefix(l, prefix); ok {
			vs = append(vs, v)
		}
	}
	return vs
}

// Map is a file that a process maps.
type Map struct {
	Major, Minor uint32
	Inode        uint64
	// Path is the name of the file. Deleted says that no folder has it.
	Path    string
	Deleted bool
}

// Region is a part of the memory of a process that holds a part of a file.
type Region struct {
	Map
	// Start and End are the addresses, and Offset is the place in the file.
	Start, End, Offset uint64
	// Mode is the access, such as "r-xp" or "rw-s".
	Mode string
}

// deleted is what Linux writes after the name of a file that is gone.
const deleted = " (deleted)"

// Maps returns the files that the process pid or its thread tid maps, each
// one time, in the order of the memory.
func (r Reader) Maps(pid, tid int) ([]Map, error) {
	var b []byte
	var err error
	if fm, ok := r.procs.(fileMapper); ok && tid == 0 {
		b, err = fm.FileMaps(pid)
	} else {
		b, err = r.procs.ReadFile(pid, Folder(tid)+"maps")
	}
	if err != nil {
		return nil, err
	}
	var ms []Map
	seen := make(map[Map]bool)
	for line := range strings.Lines(string(b)) {
		region, ok := parseRegion(strings.TrimSuffix(line, "\n"))
		m := region.Map
		key := Map{Major: m.Major, Minor: m.Minor, Inode: m.Inode}
		if m.Inode == 0 {
			key.Path = m.Path
		}
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		ms = append(ms, m)
	}
	return ms, nil
}

// Regions returns the parts of the memory of the process pid, or of its thread
// tid, that hold a file, in their order.
func (r Reader) Regions(pid, tid int) ([]Region, error) {
	b, err := r.procs.ReadFile(pid, Folder(tid)+"maps")
	if err != nil {
		return nil, err
	}
	var list []Region
	for line := range strings.Lines(string(b)) {
		if m, ok := parseRegion(strings.TrimSuffix(line, "\n")); ok {
			list = append(list, m)
		}
	}
	return list, nil
}

// parseRegion reads a line of the file maps. ok is false for a region without
// a file.
func parseRegion(line string) (m Region, ok bool) {
	rest := line
	var field [5]string
	for i := range field {
		field[i], rest, _ = strings.Cut(strings.TrimLeft(rest, " "), " ")
	}
	m.Path = strings.TrimLeft(rest, " ")
	if m.Path == "" || m.Path[0] == '[' {
		return Region{}, false
	}
	major, minor, _ := strings.Cut(field[3], ":")
	a, err1 := strconv.ParseUint(major, 16, 32)
	b, err2 := strconv.ParseUint(minor, 16, 32)
	inode, err3 := strconv.ParseUint(field[4], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return Region{}, false
	}
	// Only Regions needs these. A system without them leaves them out.
	start, end, _ := strings.Cut(field[0], "-")
	m.Start, _ = strconv.ParseUint(start, 16, 64)
	m.End, _ = strconv.ParseUint(end, 16, 64)
	m.Mode = field[1]
	m.Offset, _ = strconv.ParseUint(field[2], 16, 64)
	m.Major, m.Minor, m.Inode = uint32(a), uint32(b), inode
	m.Path, m.Deleted = strings.CutSuffix(m.Path, deleted)
	// The kernel escapes a newline here, and nothing else.
	m.Path = strings.ReplaceAll(m.Path, `\012`, "\n")
	return m, true
}

// MappedFiles returns the paths of the files that the process pid maps, or nil
// when they cannot be read.
func (r Reader) MappedFiles(pid int) []string {
	ms, _ := r.Maps(pid, 0)
	paths := make([]string, len(ms))
	for i, m := range ms {
		paths[i] = m.Path
	}
	return paths
}

// Mount is a mounted file system.
type Mount struct {
	ID int
	// Major and Minor are the device.
	Major, Minor uint32
	// Point is the folder at which it is mounted, Type its type and Source
	// the device or the server.
	Point, Type, Source string
}

// Mounts returns the mounted file systems that the process pid sees.
func (r Reader) Mounts(pid int) ([]Mount, error) {
	b, err := r.procs.ReadFile(pid, "mountinfo")
	if err != nil {
		return nil, err
	}
	var ms []Mount
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		m := Mount{Point: unescape(f[4])}
		m.ID, _ = strconv.Atoi(f[0])
		major, minor, _ := strings.Cut(f[2], ":")
		a, _ := strconv.ParseUint(major, 10, 32)
		b, _ := strconv.ParseUint(minor, 10, 32)
		m.Major, m.Minor = uint32(a), uint32(b)
		if i := slices.Index(f, "-"); i > 0 && i+2 < len(f) {
			m.Type, m.Source = f[i+1], unescape(f[i+2])
		}
		ms = append(ms, m)
	}
	return ms, nil
}

// unescape turns the octal escapes of mountinfo, such as \040, into bytes.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Links reports whether the system gives each descriptor as a link, also of a
// file without a path, as Linux does. On another system, a socket comes only
// from the part SocketTable.
func (r Reader) Links() bool {
	_, ok := r.procs.(statReader)
	return ok
}
