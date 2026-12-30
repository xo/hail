package tapes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Recorder is a part Procs that keeps each answer of the system.
type Recorder struct {
	Tape Tape
	// Processes are the processes that the recorder shows. It leaves out what
	// the system says about others, and about the disks of the host.
	Processes []int
	// Mounts are the folders whose mounts the recorder keeps.
	Mounts []string

	procs applet.FileProcs
}

// NewRecorder returns a recorder of the system for the processes pids, which
// adds to the tape t.
func NewRecorder(t Tape, pids []int, mounts ...string) *Recorder {
	return &Recorder{Tape: t, Processes: pids, Mounts: mounts, procs: applet.FileProcs{FS: vfs.OS()}}
}

// Attach makes the recorder answer for the system in inv.
func (r *Recorder) Attach(inv *applet.Invocation) {
	inv.FS = recordFS{r}
	inv.Host.Procs = r
	inv.Host.SocketTable = recordSockets{r, inv.Host.SocketTable}
	inv.Host.Users = RootUsers{}
	inv.Host.FileProbe = recordProbe{r, inv.Host.FileProbe}
	inv.Host.Namespaces = recordNamespaces{r, inv.Host.Namespaces}
}

// recordProbe keeps the answers of the part FileProbe of the system.
type recordProbe struct {
	r     *Recorder
	probe applet.FileProber
}

func (p recordProbe) PIDFD(pid int) (fs.FileInfo, []byte, error) {
	info, text, err := p.probe.PIDFD(pid)
	s, bad := encodeInfo(info, err)
	p.r.Tape.Add(procKey("pidfd", pid, "stat"), s, bad)
	p.r.Tape.Add(procKey("pidfd", pid, "fdinfo"), string(text), err)
	return info, text, err
}

func (p recordProbe) Shares(pid, tid int, part applet.TaskPart) (bool, error) {
	same, err := p.probe.Shares(pid, tid, part)
	p.r.Tape.Add(fmt.Sprintf("shares %d %d %d", pid, tid, part), strconv.FormatBool(same), err)
	return same, err
}

func (p recordProbe) ReadMemory(pid int, addr uint64, b []byte) (int, error) {
	n, err := p.probe.ReadMemory(pid, addr, b)
	p.r.Tape.Add(fmt.Sprintf("memory %d %#x %d", pid, addr, len(b)), string(b[:n]), err)
	return n, err
}

func (p recordProbe) TunNamespace(pid, fd int) (uint64, error) {
	id, err := p.probe.TunNamespace(pid, fd)
	p.r.Tape.Add(fmt.Sprintf("tun %d %d", pid, fd), strconv.FormatUint(id, 10), err)
	return id, err
}

func (p recordProbe) PageSize() int { return p.probe.PageSize() }
func (p recordProbe) Arch() string  { return p.probe.Arch() }

// recordNamespaces keeps the answers of the part Namespaces of the system.
type recordNamespaces struct {
	r *Recorder
	applet.Namespaces
}

func (n recordNamespaces) SocketNamespace(pid, fd int) (*applet.Namespace, error) {
	ns, err := n.Namespaces.SocketNamespace(pid, fd)
	text := ""
	if err == nil {
		text = strconv.FormatUint(ns.ID, 10)
	}
	n.r.Tape.Add(fmt.Sprintf("socketns %d %d", pid, fd), text, err)
	return ns, err
}

func (r *Recorder) PIDs() ([]int, error) {
	r.Tape.Add("pids", strings.Trim(fmt.Sprint(r.Processes), "[]"), nil)
	return r.Processes, nil
}

func (r *Recorder) ReadFile(pid int, name string) ([]byte, error) {
	b, err := r.procs.ReadFile(pid, name)
	switch name {
	case "mountinfo":
		b = r.mounts(b)
	case "locks":
		b = r.locks(b)
	case "devices":
		b = keepLines(b, func(line string) bool {
			f := strings.Fields(line)
			return len(f) == 2 && slices.Contains([]string{"mem", "/dev/tty", "misc", "pts", "Block"}, f[1])
		})
	case "misc":
		b = keepLines(b, func(line string) bool { return strings.HasSuffix(line, " tun\n") })
	case "tty/drivers":
		b = keepLines(b, func(line string) bool {
			return strings.HasPrefix(line, "/dev/tty ") || strings.HasPrefix(line, "/dev/ptmx ") || strings.HasPrefix(line, "pty_slave ")
		})
	case "partitions":
		b = nil
	}
	r.Tape.Add(procKey("file", pid, name), string(b), err)
	return b, err
}

// mounts keeps the mounts of the tape, and nothing about the disks of
// the host.
func (r *Recorder) mounts(b []byte) []byte {
	var out strings.Builder
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		i := slices.Index(f, "-")
		if i > 5 && len(f) > i+2 && slices.Contains(r.Mounts, f[4]) {
			fmt.Fprintf(&out, "%s %s %s / %s rw - %s none rw\n", f[0], f[1], f[2], f[4], f[i+1])
		}
	}
	return []byte(out.String())
}

// keepLines returns the lines of b that keep takes, for a file that describes
// the hardware of the host.
func keepLines(b []byte, keep func(line string) bool) []byte {
	var out strings.Builder
	for line := range strings.Lines(string(b)) {
		if keep(line) {
			out.WriteString(line)
		}
	}
	return []byte(out.String())
}

// locks keeps the locks of the processes of the tape.
func (r *Recorder) locks(b []byte) []byte {
	var out strings.Builder
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 4 {
			if pid, err := strconv.Atoi(f[4]); err == nil && slices.Contains(r.Processes, pid) {
				out.WriteString(line)
			}
		}
	}
	return []byte(out.String())
}

func (r *Recorder) ReadLink(pid int, name string) (string, error) {
	s, err := r.procs.ReadLink(pid, name)
	r.Tape.Add(procKey("link", pid, name), s, err)
	return s, err
}

func (r *Recorder) ReadDir(pid int, name string) ([]string, error) {
	names, err := r.procs.ReadDir(pid, name)
	r.Tape.Add(procKey("dir", pid, name), strings.Join(names, " "), err)
	return names, err
}

func (r *Recorder) Stat(pid int, name string, follow bool) (fs.FileInfo, error) {
	info, err := r.procs.Stat(pid, name, follow)
	s, bad := encodeInfo(info, err)
	r.Tape.Add(procKey("stat", pid, name), s, bad)
	return info, err
}

func (r *Recorder) Getxattr(pid int, name, attr string) ([]byte, error) {
	b, err := r.procs.Getxattr(pid, name, attr)
	r.Tape.Add(procKey("xattr", pid, name+" "+attr), string(b), err)
	return b, err
}

// unixShutdown is UNIX_DIAG_SHUTDOWN, the attribute with the directions that a
// socket closed.
const unixShutdown = 6

// recordSockets keeps the answers of the part SocketTable of the system.
type recordSockets struct {
	r     *Recorder
	table applet.SocketTable
}

func (s recordSockets) ListSockets(ctx context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	list, err := s.table.ListSockets(ctx, q)
	var b []byte
	if err == nil {
		kept := make([]map[string]any, len(list.Sockets))
		for i := range list.Sockets {
			x := list.Sockets[i]
			// The applets do not read these, and they are long.
			x.Raw, x.Cookie, x.RefCount, x.Flags = nil, 0, 0, 0
			x.Attrs = slices.DeleteFunc(slices.Clone(x.Attrs), func(a applet.SocketAttr) bool {
				return x.Kind != applet.SocketUnix || a.Type != unixShutdown
			})
			text, err := json.Marshal(x)
			if err == nil {
				d := json.NewDecoder(bytes.NewReader(text))
				d.UseNumber()
				err = d.Decode(&kept[i])
			}
			if err != nil {
				return nil, err
			}
			for k, v := range kept[i] {
				if list, ok := v.([]any); v == nil || v == "" || ok && len(list) == 0 || v == json.Number("0") {
					delete(kept[i], k)
				}
			}
		}
		if b, err = json.Marshal(map[string]any{"Sockets": kept, "Has": list.Has}); err != nil {
			return nil, err
		}
	}
	s.r.Tape.Add(socketKey(q), string(b), err)
	return list, err
}

// recordFS keeps the answers of the file system of the system.
type recordFS struct{ r *Recorder }

func (f recordFS) Resolve(p string) (fs.FS, string, error) {
	fsys, name, err := vfs.OS().Resolve(p)
	return recordDir{fsys, f.r}, name, err
}

// recordDir is a file system of recordFS.
type recordDir struct {
	fs.FS
	r *Recorder
}

func (d recordDir) Stat(name string) (fs.FileInfo, error) {
	info, err := fs.Stat(d.FS, name)
	s, bad := encodeInfo(info, err)
	d.r.Tape.Add(FileKey("stat", name), s, bad)
	return info, err
}

func (d recordDir) Lstat(name string) (fs.FileInfo, error) {
	info, err := fs.Lstat(d.FS, name)
	s, bad := encodeInfo(info, err)
	d.r.Tape.Add(FileKey("lstat", name), s, bad)
	return info, err
}

func (d recordDir) ReadLink(name string) (string, error) {
	s, err := fs.ReadLink(d.FS, name)
	d.r.Tape.Add(FileKey("link", name), s, err)
	return s, err
}

func (d recordDir) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(d.FS, name)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = strconv.QuoteToASCII(e.Name())
	}
	b, bad := json.Marshal(names)
	d.r.Tape.Add(FileKey("dir", name), string(b), errors.Join(err, bad))
	return entries, err
}
