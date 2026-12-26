package btop

import (
	"bytes"
	"io/fs"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// disk is a file system that the box mem shows.
type disk struct {
	// target is the folder, name its last part, and source the device.
	target, name, source string
	kind                 string
	total, used, free    float64
	// counted says that the system gives counters of the disk.
	counted             bool
	last                applet.DiskCounter
	readRate, writeRate float64
	busy, reads, writes history
	seen                bool
}

// diskState is what btop knows about the disks.
type diskState struct {
	list map[string]*disk
	// order holds the folders in the order of the system.
	order []string
	// devices holds the name of the device of each source, as the counters
	// name it.
	devices map[string]string
}

// maxDisks bounds the file systems that btop asks for their size.
const maxDisks = 256

// remotes holds the kinds of file systems on another host or in another
// program. btop leaves them out, because such a system can keep the call that
// asks for its size waiting for ever.
var remotes = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "afs": true, "9p": true, "ceph": true,
	"glusterfs": true, "coda": true, "ncpfs": true, "davfs": true, "afpfs": true, "webdav": true, "autofs": true,
	"fuse": true, "lustre": true, "ocfs2": true, "gfs2": true,
}

// localFuse holds the kinds of FUSE that keep their files on a disk.
var localFuse = map[string]bool{"fuseblk": true, "fuse.ntfs-3g": true, "fuse.exfat": true}

// inKernel holds the kinds of file systems that only the kernel fills. NetBSD
// names some of them in /etc/fstab.
var inKernel = map[string]bool{
	"proc": true, "procfs": true, "sysfs": true, "devpts": true, "devfs": true, "ptyfs": true, "kernfs": true,
	"fdesc": true, "fdescfs": true, "linprocfs": true, "linsysfs": true,
}

// physical holds the kinds of file systems that a disk holds although
// /proc/filesystems marks them, or that a system without that file has.
var physical = map[string]bool{
	"zfs": true, "ufs": true, "ffs": true, "apfs": true, "hfs": true, "ntfs": true, "msdos": true, "msdosfs": true,
	"exfat": true, "ext2fs": true, "wapbl": true, "refs": true, "fat32": true, "cd9660": true, "udf": true, "hammer2": true, "lfs": true,
}

// mounts returns the file systems of the system.
func (c *collector) mounts() []applet.MountPoint {
	if m := c.inv.Host.Mounts; m != nil {
		list, _ := m.Mounts()
		return list
	}
	var list []applet.MountPoint
	for line := range bytes.Lines(c.read("self/mounts")) {
		if f := strings.Fields(string(line)); len(f) >= 3 {
			list = append(list, applet.MountPoint{Source: unescape(f[0]), Target: unescape(f[1]), Type: f[2]})
		}
	}
	return list
}

// unescape turns the escapes of /proc/mounts, such as \040, into characters.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1]) && isOctal(s[i+2]) && isOctal(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool {
	return c >= '0' && c <= '7'
}

// fstab returns the folders that /etc/fstab lists, or nil.
func (c *collector) fstab() map[string]bool {
	b, err := readFile(c.inv, "/etc/fstab")
	if err != nil {
		return nil
	}
	dirs := make(map[string]bool)
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0][0] != '#' && f[1] != "none" && f[1] != "swap" && f[2] != "swap" {
			dirs[unescape(f[1])] = true
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	return dirs
}

// kinds returns the kinds of file systems that need a disk.
func (c *collector) kinds() map[string]bool {
	kinds := make(map[string]bool)
	for k := range physical {
		kinds[k] = true
	}
	for line := range strings.Lines(string(c.read("filesystems"))) {
		// The line of a kind without a disk starts with nodev.
		if f := strings.Fields(line); len(f) == 1 {
			kinds[f[0]] = true
		}
	}
	for k := range localFuse {
		kinds[k] = true
	}
	return kinds
}

// wanted returns the file systems that the options ask for.
func (c *collector) wanted() []applet.MountPoint {
	var tab, kinds map[string]bool
	if c.cfg.on("use_fstab") {
		tab = c.fstab()
	}
	if tab == nil && (c.cfg.on("only_physical") || c.cfg.on("use_fstab")) {
		kinds = c.kinds()
	}
	filter, exclude := strings.CutPrefix(strings.TrimSpace(c.cfg.text("disks_filter")), "exclude=")
	names := make(map[string]bool)
	for _, f := range strings.Fields(filter) {
		names[f] = true
	}
	var list []applet.MountPoint
	seen := make(map[string]bool)
	for _, m := range c.mounts() {
		kind := strings.ToLower(m.Type)
		switch {
		case m.Remote || remotes[kind] || strings.HasPrefix(kind, "fuse.") && !localFuse[kind]:
			continue
		case seen[m.Target] || len(list) == maxDisks:
			continue
		case len(names) > 0 && names[m.Target] == exclude:
			continue
		case tab != nil && (!tab[m.Target] || inKernel[kind]):
			continue
		case kinds != nil && !kinds[kind]:
			continue
		case strings.HasPrefix(m.Target, "/System/") || m.Target == "/private/var/vm":
			// The parts of the system volume of macOS share their space
			// with the root.
			continue
		case kind == "zfs" && c.cfg.on("zfs_hide_datasets") && strings.Contains(m.Source, "/"):
			continue
		}
		seen[m.Target] = true
		list = append(list, m)
	}
	return list
}

// device returns the name of the device source in the counters all, or "".
func (c *collector) device(source string, all map[string]applet.DiskCounter) string {
	if n, ok := c.disks.devices[source]; ok {
		return n
	}
	n := strings.TrimPrefix(source, "/dev/")
	if _, ok := all[n]; !ok && strings.HasPrefix(source, "/") {
		// A name of the device mapper is a link to dm-N.
		if fsys, rel, err := c.inv.Resolve(source); err == nil {
			if to, err := fs.ReadLink(fsys, rel); err == nil {
				n = path.Base(to)
			}
		}
	}
	for {
		if _, ok := all[n]; ok || n == "" {
			break
		}
		// The BSD systems count the whole disk: ada0p2, wd0a and sd0a.
		n = trimPartition(n)
	}
	if c.disks.devices == nil {
		c.disks.devices = make(map[string]string)
	}
	c.disks.devices[source] = n
	return n
}

// trimPartition removes the last part of the name of a partition, or returns
// "" for a name without one.
func trimPartition(n string) string {
	digits := strings.TrimRight(n, "0123456789")
	if digits == "" {
		return ""
	}
	// What is left ends with the letter of the slice or of the partition.
	rest := digits[:len(digits)-1]
	if digits == n || strings.HasSuffix(digits, "p") || strings.HasSuffix(digits, "s") {
		if rest != "" && rest[len(rest)-1] >= '0' && rest[len(rest)-1] <= '9' {
			return rest
		}
	}
	return ""
}

// readDisks reads the size and the counters of the disks.
func (c *collector) readDisks() {
	all := make(map[string]applet.DiskCounter)
	if h := c.inv.Host.Counters; h != nil && !c.noCounters {
		list, err := h.Disks()
		if err != nil && c.n == 0 {
			c.noCounters = true
		}
		for _, d := range list {
			all[d.Name] = d
		}
	}
	s := &c.disks
	s.order = s.order[:0]
	for _, d := range s.list {
		d.seen = false
	}
	for _, m := range c.wanted() {
		fsys, rel, err := c.inv.Resolve(m.Target)
		if err != nil {
			continue
		}
		st, err := vfs.StatFilesystem(fsys, rel)
		if err != nil || st.Blocks == 0 {
			continue
		}
		d := s.list[m.Target]
		if d == nil || d.source != m.Source {
			d = &disk{target: m.Target, name: path.Base(m.Target), source: m.Source, kind: m.Type}
			if m.Target == "/" {
				d.name = "root"
			}
			s.list[m.Target] = d
		}
		d.seen = true
		s.order = append(s.order, m.Target)
		size := float64(st.Frsize)
		if size == 0 {
			size = float64(st.Bsize)
		}
		free := st.Bavail
		if c.cfg.on("disk_free_priv") {
			free = st.Bfree
		}
		d.total, d.used, d.free = float64(st.Blocks)*size, float64(since(st.Blocks, st.Bfree))*size, float64(free)*size
		n, ok := all[c.device(m.Source, all)]
		if ok && d.counted && c.elapsed > 0 {
			d.readRate = float64(since(n.ReadBytes, d.last.ReadBytes)) / c.elapsed
			d.writeRate = float64(since(n.WriteBytes, d.last.WriteBytes)) / c.elapsed
			d.busy.push(min(max((n.BusyTime-d.last.BusyTime).Seconds(), 0)/c.elapsed*100, 100))
			d.reads.push(d.readRate)
			d.writes.push(d.writeRate)
		}
		d.counted, d.last = ok, n
	}
	for k, d := range s.list {
		if !d.seen {
			delete(s.list, k)
		}
	}
}
