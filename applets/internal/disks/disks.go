// Package disks reads what the block devices of the system hold, for blkid,
// findfs, mount and umount. It lists the devices, reads their superblocks with
// the package superblock, and finds the device that has a tag such as
// LABEL=root.
//
// Linux lists its devices in /sys/block, and /sys/dev/block says which disk a
// partition is on. The part Blocks of the host lists the devices of
// macOS, of the BSD systems and of Windows, with what those systems tell about
// a device that the user cannot read.
package disks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/vfs"
)

const (
	// maxFile is the most that the package reads of one file of the system.
	maxFile = 1 << 20
	// maxDevices is the most devices that the package looks at.
	maxDevices = 4096
)

// ErrNotDisk is the error of a path that names no file and no disk.
var ErrNotDisk = errors.New("not a block device or a regular file")

// ErrNotFound is the error of a tag that no device has.
var ErrNotFound = errors.New("no device has the tag")

// Reader reads the devices. It keeps the list of the part Blocks of the host.
type Reader struct {
	inv  *applet.Invocation
	host []applet.BlockDevice
	read bool
	err  error
}

// New returns a reader for inv.
func New(inv *applet.Invocation) *Reader {
	return &Reader{inv: inv}
}

// blocks returns the devices of the part Blocks of the host.
func (r *Reader) blocks() ([]applet.BlockDevice, error) {
	if !r.read {
		r.read = true
		if r.inv.Host.Blocks != nil {
			r.host, r.err = r.inv.Host.Blocks.BlockDevices()
			r.host = slices.Clone(r.host)
			r.addTypes()
		}
	}
	return r.host, r.err
}

// addTypes gives a mounted device the type of its mount, when the part Blocks
// does not know the type. macOS tells it only there.
func (r *Reader) addTypes() {
	if r.inv.Host.Mounts == nil {
		return
	}
	points, err := r.inv.Host.Mounts.Mounts()
	if err != nil {
		return
	}
	types := make(map[string]string, len(points))
	for _, p := range points {
		if name, ok := strings.CutPrefix(p.Source, "/dev/"); ok {
			types[name] = p.Type
		}
	}
	for i := range r.host {
		if b := &r.host[i]; b.FSType == "" {
			b.FSType = types[b.Name]
		}
	}
}

// Disk is an open file or device.
type Disk struct {
	// Size is the size in bytes, or 0 when it is not known.
	Size int64
	// Sector is the size of a sector.
	Sector int

	r    *Reader
	file fs.File
	data io.ReaderAt
	// rdev is the number of a device of Linux, and block is true for a
	// device.
	rdev  uint64
	block bool
	host  *applet.BlockDevice
	// closed holds the error of a device that the host knows and that the
	// user cannot open.
	closed error
}

// Open opens the file or the device p. A device that the part Blocks of the
// host knows opens also when the user has no right to read it.
func (r *Reader) Open(p string) (*Disk, error) {
	d := &Disk{r: r, Sector: 512, host: r.hostDevice(p)}
	info, err := r.inv.Stat(p)
	if d.host != nil {
		d.block, d.Size, d.Sector = true, int64(d.host.Size), max(int(d.host.Sector), 512)
	}
	switch {
	case err != nil:
		if d.host == nil {
			return nil, err
		}
		d.closed = err
		return d, nil
	case info.IsDir() && d.host != nil:
		// A drive of Windows, such as C:, is also its own root folder.
		d.closed = errors.ErrUnsupported
		return d, nil
	case info.Mode().IsRegular():
		d.Size = info.Size()
	case info.Mode()&fs.ModeDevice != 0 && (info.Mode()&fs.ModeCharDevice == 0 || d.host != nil):
		d.block = true
		if st, ok := vfs.StatOf(info); ok {
			d.rdev = st.Rdev
		}
	default:
		// The open of a pipe or of a terminal can wait without end.
		return nil, ErrNotDisk
	}
	f, err := r.inv.Open(p)
	if err != nil {
		if d.host == nil {
			return nil, err
		}
		d.closed = err
		return d, nil
	}
	d.file = f
	var ok bool
	if d.data, ok = f.(io.ReaderAt); !ok {
		f.Close()
		return nil, fmt.Errorf("reading %s at an offset: %w", p, errors.ErrUnsupported)
	}
	if d.block && d.host == nil {
		if s, ok := f.(io.Seeker); ok {
			if n, err := s.Seek(0, io.SeekEnd); err == nil {
				d.Size = n
			}
		}
		if n, ok := r.number(d.queue() + "/logical_block_size"); ok {
			d.Sector = int(min(n, 64<<10))
		}
	}
	return d, nil
}

// Close closes the file.
func (d *Disk) Close() error {
	if d.file == nil {
		return nil
	}
	return d.file.Close()
}

// Probe finds what the disk holds.
func (d *Disk) Probe(o superblock.Options) (*superblock.Result, error) {
	if d.data == nil {
		return nil, d.closed
	}
	if o.SectorSize == 0 {
		o.SectorSize = d.Sector
	}
	return superblock.Probe(d.data, d.Size, o)
}

// IsDevice reports whether the disk is a device and not a file.
func (d *Disk) IsDevice() bool {
	return d.block
}

// Host returns the device as the part Blocks of the host gives it, or nil.
func (d *Disk) Host() *applet.BlockDevice {
	return d.host
}

// Entry is the entry of a partition in the table of its disk.
type Entry struct {
	superblock.Partition
	// Scheme is the type of the table, and Disk the number of the disk as
	// MAJ:MIN.
	Scheme, Disk string
}

// Entry returns the entry of the partition d. ok is false for a file, for a
// whole disk, and for a disk that the user cannot read.
func (d *Disk) Entry() (e Entry, ok bool) {
	if h := d.host; h != nil {
		if h.Type != "part" || h.PartNumber == 0 {
			return e, false
		}
		e.Number, e.Start, e.Size = int(h.PartNumber), h.Start/512, h.Size/512
		e.Type, e.UUID, e.Name, e.Scheme = h.PartType, h.PartUUID, h.PartLabel, h.PartTable
		if len(h.Parents) > 0 {
			if p := d.r.hostDevice("/dev/" + h.Parents[0]); p != nil {
				e.Disk = fmt.Sprintf("%d:%d", p.Major, p.Minor)
			}
		}
		return e, true
	}
	if !d.block {
		return e, false
	}
	dir, err := d.r.inv.PhysicalPath(d.sys(), true)
	if err != nil {
		return e, false
	}
	n, ok := d.r.number(dir + "/partition")
	if !ok || n == 0 {
		return e, false
	}
	start, _ := d.r.number(dir + "/start")
	parent := path.Dir(dir)
	dev, err := d.r.readFile(parent + "/dev")
	if err != nil {
		return e, false
	}
	disk, err := d.r.Open("/dev/" + strings.ReplaceAll(path.Base(parent), "!", "/"))
	if err != nil {
		return e, false
	}
	defer disk.Close()
	table, err := superblock.ReadTable(disk.data, disk.Size, superblock.Options{SectorSize: disk.Sector})
	if err != nil {
		return e, false
	}
	for _, p := range table.Partitions {
		// The numbers of the kernel can differ from those of the table after
		// a change, so the start counts too.
		if p.Number == int(n) && p.Start == start {
			return Entry{Partition: p, Scheme: table.Type, Disk: strings.TrimSpace(dev)}, true
		}
	}
	return e, false
}

// sys returns the folder of the device in sysfs.
func (d *Disk) sys() string {
	major := d.rdev>>8&0xfff | d.rdev>>32&^0xfff
	minor := d.rdev&0xff | d.rdev>>12&^0xff
	return fmt.Sprintf("/sys/dev/block/%d:%d", major, uint32(minor))
}

// queue returns the folder with the sizes of the disk, which a partition has
// not.
func (d *Disk) queue() string {
	dir, err := d.r.inv.PhysicalPath(d.sys(), true)
	if err != nil {
		return d.sys() + "/queue"
	}
	if _, err := d.r.inv.Stat(dir + "/partition"); err == nil {
		dir = path.Dir(dir)
	}
	return dir + "/queue"
}

func (r *Reader) readFile(p string) (string, error) {
	f, err := r.inv.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile))
	return string(b), err
}

func (r *Reader) number(p string) (uint64, bool) {
	s, err := r.readFile(p)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n, err == nil
}

// limits holds the tags of the sizes of the reads and writes of a disk, with
// the files of Linux that hold them.
var limits = [...]struct {
	tag, file string
	// zero is true for a tag that also shows a zero.
	zero bool
}{
	{"ALIGNMENT_OFFSET", "../alignment_offset", false},
	{"MINIMUM_IO_SIZE", "minimum_io_size", true},
	{"OPTIMAL_IO_SIZE", "optimal_io_size", false},
	{"PHYSICAL_SECTOR_SIZE", "physical_block_size", true},
	{"LOGICAL_SECTOR_SIZE", "logical_block_size", true},
	{"DAX", "dax", false},
	{"DISKSEQ", "../diskseq", false},
}

// Limits returns the sizes of the reads and writes of a device. A file has
// none.
func (d *Disk) Limits() []superblock.Tag {
	if !d.block {
		return nil
	}
	if d.host != nil {
		return []superblock.Tag{{Name: "LOGICAL_SECTOR_SIZE", Value: strconv.Itoa(d.Sector)}}
	}
	var tags []superblock.Tag
	queue := d.queue()
	for _, l := range limits {
		if n, ok := d.r.number(path.Join(queue, l.file)); ok && (n != 0 || l.zero) {
			tags = append(tags, superblock.Tag{Name: l.tag, Value: strconv.FormatUint(n, 10)})
		}
	}
	return tags
}

// hostDevice returns the device of the part Blocks of the host with the path
// p, or nil. On Windows, p can also be the name of a drive, such as C:.
func (r *Reader) hostDevice(p string) *applet.BlockDevice {
	list, _ := r.blocks()
	if len(list) == 0 {
		return nil
	}
	names := []string{p}
	if full, err := r.inv.PhysicalPath(p, true); err == nil {
		names = append(names, full)
	}
	for _, name := range names {
		short, dev := strings.CutPrefix(name, "/dev/")
		if !dev && !strings.HasSuffix(name, ":") {
			continue
		}
		for i := range list {
			// The BSD systems have a node with an r before the name, which
			// reads without a buffer.
			b := &list[i]
			if b.Name == short || slices.Contains(b.Aliases, short) || dev && "r"+b.Name == short {
				return b
			}
		}
	}
	return nil
}

// List returns the paths of the block devices of the system. A disk with
// partitions is not in it, because its partitions are. The error wraps
// [errors.ErrUnsupported] on a system that has no list.
func (r *Reader) List() ([]string, error) {
	if r.inv.Host.Blocks != nil {
		list, err := r.blocks()
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, b := range list {
			p := "/dev/" + b.Name
			for _, a := range b.Aliases {
				if strings.HasSuffix(a, ":") {
					// Windows has no nodes, and names a volume by its drive.
					p = a
				}
			}
			if !slices.ContainsFunc(list, func(k applet.BlockDevice) bool {
				return k.Type == "part" && slices.Contains(k.Parents, b.Name)
			}) {
				paths = append(paths, p)
			}
		}
		return paths, nil
	}
	names, err := r.readDir("/sys/block")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("listing the block devices: %w", errors.ErrUnsupported)
	}
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(names, func(a, b string) int { return rank(a) - rank(b) })
	var paths []string
	for _, name := range names {
		dir := "/sys/block/" + name
		kids, _ := r.readDir(dir)
		parts := kids[:0:0]
		for _, k := range kids {
			if n, ok := r.number(dir + "/" + k + "/partition"); ok && n > 0 {
				parts = append(parts, k)
			}
		}
		slices.SortFunc(parts, func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) })
		if len(parts) == 0 {
			parts, dir = []string{name}, "/sys/block"
		}
		for _, k := range parts {
			// An empty drive has the size 0. The partition around the logical
			// ones shows only two sectors.
			if size, ok := r.number(dir + "/" + k + "/size"); !ok || size <= 2 || len(paths) == maxDevices {
				continue
			}
			paths = append(paths, r.node(k))
		}
	}
	return paths, nil
}

// readDir returns the names in the folder p.
func (r *Reader) readDir(p string) ([]string, error) {
	fsys, name, err := r.inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(fsys, name)
	names := make([]string, 0, len(list))
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names, err
}

// node returns the path of the device with the name in the kernel. A device
// of the device mapper has a name of its own.
func (r *Reader) node(kname string) string {
	if strings.HasPrefix(kname, "dm-") && !strings.Contains(kname, "/") {
		if s, err := r.readFile("/sys/block/" + kname + "/dm/name"); err == nil {
			p := "/dev/mapper/" + strings.TrimSpace(s)
			if _, err := r.inv.Stat(p); err == nil && !strings.Contains(p[len("/dev/mapper/"):], "/") {
				return p
			}
		}
	}
	return "/dev/" + strings.ReplaceAll(kname, "!", "/")
}

// hostTypes gives the names of util-linux for types of a file system whose
// name differs on another system.
var hostTypes = map[string]string{
	"fat": "vfat", "fat12": "vfat", "fat16": "vfat", "fat32": "vfat", "msdos": "vfat", "msdosfs": "vfat",
	"cdfs": "iso9660", "cd9660": "iso9660", "ext2fs": "ext2", "refs": "ReFS", "hfs+": "hfsplus",
}

// Tags returns what the disk holds, with the tags of the partition that it is.
// It names what the system tells about a disk that the user cannot read.
func (d *Disk) Tags() ([]superblock.Tag, error) {
	var tags []superblock.Tag
	res, err := d.Probe(superblock.Options{})
	switch {
	case err == nil:
		tags = res.Tags()
	case d.host != nil:
		h := d.host
		if h.Label != "" {
			tags = append(tags, superblock.Tag{Name: "LABEL", Value: h.Label})
		}
		if t := h.FSType; t != "" {
			if n := hostTypes[t]; n != "" {
				t = n
			}
			tags = append(tags, superblock.Tag{Name: "TYPE", Value: t})
		}
		if h.Type != "part" && h.PartTable != "" {
			tags = append(tags, superblock.Tag{Name: "PTTYPE", Value: h.PartTable})
		}
	}
	if e, ok := d.Entry(); ok {
		if e.Name != "" {
			tags = append(tags, superblock.Tag{Name: "PARTLABEL", Value: e.Name})
		}
		if e.UUID != "" {
			tags = append(tags, superblock.Tag{Name: "PARTUUID", Value: e.UUID})
		}
	}
	if len(tags) > 0 {
		return tags, nil
	}
	return nil, err
}

// Tags returns the tags of the file or of the device p.
func (r *Reader) Tags(p string) ([]superblock.Tag, error) {
	d, err := r.Open(p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.Tags()
}

// Same reports whether the values a and b of the tag are the same. The case
// of a UUID does not count.
func Same(tag, a, b string) bool {
	return a == b || (tag == "UUID" || tag == "PARTUUID") && strings.EqualFold(a, b)
}

// rank orders the devices by their names in the kernel. A disk of a mirror or
// one with two paths has the content of the device that is on it, and that
// device is the one to use.
func rank(name string) int {
	switch {
	case strings.HasPrefix(name, "dm-"):
		return 0
	case strings.HasPrefix(name, "md"):
		return 1
	}
	return 2
}

// Find returns the device whose tag has the value. It reads each device of the
// system, and passes over those that the user cannot read.
func (r *Reader) Find(ctx context.Context, tag, value string) (string, error) {
	list, err := r.List()
	if err != nil {
		return "", err
	}
	for _, p := range list {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		tags, err := r.Tags(p)
		if err != nil {
			continue
		}
		if v := superblock.Get(tags, tag); v != "" && Same(tag, v, value) {
			return p, nil
		}
	}
	return "", ErrNotFound
}
