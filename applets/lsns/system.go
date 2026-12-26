package lsns

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/vfs"
)

// kinds holds the names of the kinds of namespaces, in /proc/PID/ns and in the
// column TYPE.
var kinds = [...]string{
	applet.MountNamespace: "mnt", applet.NetNamespace: "net", applet.PIDNamespace: "pid", applet.UTSNamespace: "uts",
	applet.IPCNamespace: "ipc", applet.UserNamespace: "user", applet.CgroupNamespace: "cgroup", applet.TimeNamespace: "time",
}

// netKind is the kind of a namespace of the network.
const netKind = applet.NetNamespace

// maxCommand bounds a command line, as util-linux does.
const maxCommand = 8191

// process is a process.
type process struct {
	*proc.Proc
	pid, ppid, uid int
}

// namespace is a namespace.
type namespace struct {
	id   uint64
	kind applet.NamespaceKind
	// owner and parent are the numbers of those namespaces, or 0.
	owner, parent uint64
	uid           int
	// netID is the number of a namespace of the network, when described is
	// true.
	netID     int32
	described bool
	// above holds the owner and the parent, for a tree.
	above []*applet.Namespace
	// procs holds the processes in the namespace, in the order of their
	// numbers, and mounts the mounts that keep it.
	procs  []*process
	mounts []string
}

// user returns the user of the process p, or the one of the namespace when p
// is nil.
func (n *namespace) user(p *process) int {
	if p != nil {
		return p.uid
	}
	return n.uid
}

// system holds the namespaces and the processes of the system.
type system struct {
	inv   *applet.Invocation
	o     *options
	byID  map[uint64]*namespace
	list  []*namespace
	names map[int]string
}

// nsPath returns the path of the namespace of the kind kind of a process.
func nsPath(pid int, kind applet.NamespaceKind) string {
	return "/proc/" + strconv.Itoa(pid) + "/ns/" + kinds[kind]
}

// parseLink reads the text of a link such as "net:[4026531840]".
func parseLink(s string) (kind applet.NamespaceKind, id uint64, ok bool) {
	name, rest, ok1 := strings.Cut(s, ":[")
	digits, ok2 := strings.CutSuffix(rest, "]")
	k := slices.Index(kinds[:], name)
	id, err := strconv.ParseUint(digits, 10, 64)
	return applet.NamespaceKind(k), id, ok1 && ok2 && k >= 0 && err == nil
}

// readSystem reads the namespaces of the kinds that o chooses.
func readSystem(ctx context.Context, inv *applet.Invocation, o *options) (*system, error) {
	s := &system{inv: inv, o: o, byID: make(map[uint64]*namespace), names: make(map[int]string)}
	procs := inv.Host.Procs
	pids, err := procs.PIDs()
	if err != nil {
		return nil, fmt.Errorf("cannot open /proc: %s", applet.ErrorText(applet.Unwrap(err)))
	}
	var all []*process
	for _, pid := range pids {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// A process that ended or that the user cannot trace shows nothing.
		p, err := proc.Read(procs, pid)
		if err != nil {
			continue
		}
		q := &process{Proc: p, pid: pid, ppid: int(p.Field(proc.FieldPPID)), uid: owner(inv, p)}
		all = append(all, q)
		for k := range kinds {
			if !o.chosen(applet.NamespaceKind(k)) {
				continue
			}
			link, err := procs.ReadLink(pid, "ns/"+kinds[k])
			if err != nil {
				continue
			}
			kind, id, ok := parseLink(link)
			if !ok {
				continue
			}
			n := s.byID[id]
			if n == nil {
				n = s.add(id, kind)
				d, err := s.describe(nsPath(pid, kind))
				if err != nil {
					return nil, err
				}
				if d != nil {
					n.set(d)
				}
			}
			n.procs = append(n.procs, q)
		}
	}
	if o.chosen(netKind) {
		for _, p := range all {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err := s.readSockets(p); err != nil {
				return nil, err
			}
		}
	}
	if err := s.readMounts(); err != nil {
		return nil, err
	}
	if o.tree == parentTree || o.tree == ownerTree {
		for i := 0; i < len(s.list); i++ {
			for _, d := range s.list[i].above {
				s.addAbove(d, true)
			}
		}
	}
	slices.SortFunc(s.list, func(a, b *namespace) int {
		if a.id < b.id {
			return -1
		}
		return 1
	})
	return s, nil
}

// owner returns the user of the folder of p. It is root for a process that the
// kernel protects, which its Uid does not show.
func owner(inv *applet.Invocation, p *proc.Proc) int {
	if info, err := inv.Stat("/proc/" + strconv.Itoa(p.PID)); err == nil {
		if st, ok := vfs.StatOf(info); ok {
			return st.UID
		}
	}
	return p.IDs("Uid")[1]
}

// chosen reports whether lsns shows the kind k.
func (o *options) chosen(k applet.NamespaceKind) bool {
	return !o.hasKinds || o.kinds[k]
}

// add adds the namespace id, which s does not have.
func (s *system) add(id uint64, kind applet.NamespaceKind) *namespace {
	n := &namespace{id: id, kind: kind, netID: -1}
	s.byID[id] = n
	s.list = append(s.list, n)
	return n
}

// set sets what d says about n.
func (n *namespace) set(d *applet.Namespace) {
	n.described, n.netID, n.uid = true, d.NetID, d.UID
	if d.Owner != nil {
		n.owner = d.Owner.ID
		n.above = append(n.above, d.Owner)
	}
	if d.Parent != nil {
		n.parent = d.Parent.ID
		n.above = append(n.above, d.Parent)
	}
}

// addAbove adds the namespace d and those above it, when s does not have them.
// It stops at a namespace that s has, unless through is true.
func (s *system) addAbove(d *applet.Namespace, through bool) {
	seen := make(map[uint64]bool)
	var add func(d *applet.Namespace)
	add = func(d *applet.Namespace) {
		if d == nil || seen[d.ID] {
			return
		}
		seen[d.ID] = true
		if s.byID[d.ID] == nil {
			s.add(d.ID, d.Kind).set(d)
		} else if !through {
			return
		}
		add(d.Owner)
		add(d.Parent)
	}
	add(d)
}

// describe describes the namespace of the file name. It returns nil when lsns
// cannot open it.
func (s *system) describe(name string) (*applet.Namespace, error) {
	f, err := s.inv.Open(name)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	return found(s.inv.Host.Namespaces.Namespace(f))
}

// found returns the error err only when the kernel lacks a call. Any other
// error says that the namespace is not there or that the user cannot see it.
func found(d *applet.Namespace, err error) (*applet.Namespace, error) {
	var call *applet.NamespaceCallError
	switch {
	case errors.As(err, &call):
		return nil, err
	case err != nil:
		return nil, nil
	}
	return d, nil
}

// readSockets adds the namespaces of the sockets of p.
func (s *system) readSockets(p *process) error {
	dir, ok := s.inv.Host.Procs.(interface {
		ReadDir(pid int, name string) ([]string, error)
	})
	if !ok {
		return nil
	}
	fds, err := dir.ReadDir(p.pid, "fd")
	if err != nil {
		// Only the user of a process and root see its descriptors.
		return nil
	}
	for _, name := range fds {
		fd, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		link, err := s.inv.Host.Procs.ReadLink(p.pid, "fd/"+name)
		if err != nil || !strings.HasPrefix(link, "socket:") {
			continue
		}
		d, err := found(s.inv.Host.Namespaces.SocketNamespace(p.pid, fd))
		if err != nil {
			return err
		}
		s.addAbove(d, true)
	}
	return nil
}

// readMounts adds the namespaces that a mount keeps, and the paths of the
// mounts.
func (s *system) readMounts() error {
	b, err := s.inv.Host.Procs.ReadFile(0, "self/mountinfo")
	if err != nil {
		return nil
	}
	for line := range strings.Lines(string(b)) {
		// The fields after the options end with a "-", and the type of the
		// file system follows it.
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		sep := slices.Index(f[6:], "-") + 6
		if sep < 6 || sep+1 >= len(f) || f[sep+1] != "nsfs" {
			continue
		}
		kind, id, ok := parseLink(unescape(f[3]))
		if !ok || !s.o.chosen(kind) {
			continue
		}
		target := unescape(f[4])
		n := s.byID[id]
		if n == nil {
			// The mount can be under another one, and then its path names
			// another file. The reference warns of it or shows a wrong
			// type, and lsns leaves the namespace out.
			d, err := s.describe(target)
			if err != nil {
				return err
			}
			if d == nil || d.ID != id {
				continue
			}
			s.addAbove(d, false)
			n = s.byID[id]
		}
		if !slices.Contains(n.mounts, target) {
			n.mounts = append(n.mounts, target)
		}
	}
	return nil
}

// unescape reads the octal escapes of a field of mountinfo, such as \040 for a
// space.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// userName returns the name of the user uid, or its number.
func (s *system) userName(uid int) string {
	name, ok := s.names[uid]
	if !ok {
		name = strconv.Itoa(uid)
		if users := s.inv.Host.Users; users != nil {
			if u, err := users.LookupUser("", uid, true); err == nil {
				name = u.Name
			}
		}
		s.names[uid] = name
	}
	return name
}

// command returns the command line of p, or the name of a process without one.
func (s *system) command(p *process) string {
	c := strings.Join(p.Cmdline(), " ")
	if c == "" {
		return p.Comm
	}
	return c[:min(len(c), maxCommand)]
}
