package lsblk

import (
	"bufio"
	"context"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/vfs"
)

// maxFile is the most that lsblk reads of one file.
const maxFile = 1 << 20

// reader reads the devices and what lsblk shows of them.
type reader struct {
	inv *applet.Invocation
	o   *options
	// root is the folder of --sysroot, or "".
	root string
	// disks reads the content of a device.
	disks *disks.Reader
	// devs holds the whole devices, by their names in the kernel.
	devs map[string]*device
	// mounts and swaps hold the mounts and the swaps, once read.
	mounts     []mounts.Entry
	swaps      []string
	mountsRead bool
	// hostDevs holds the devices of the part Blocks of the host, and files
	// their attributes, by the paths that they have on Linux. files is nil
	// on a system with /sys. See host.go.
	hostDevs []*device
	files    map[string]string
}

// device is one block device: a whole device of /sys/block, or a partition
// of one.
type device struct {
	r *reader
	// kname is the name in the kernel, and name the name that NAME shows,
	// which is the name of the mapping of a device of device mapper.
	kname, name string
	// dir is the folder of the device, under the root.
	dir      string
	maj, min uint64
	// disk is the whole device of a partition, or nil.
	disk *device
	dm   bool
	// kids holds the partitions and the holders, once read.
	kids     []*device
	kidsRead bool
	props    *props
	// host is the device as the part Blocks of the host gives it, or nil,
	// and below is true for a device of the host that is on another.
	host  *applet.BlockDevice
	below bool
}

// newReader returns a reader for the flags o.
func newReader(inv *applet.Invocation, o *options) *reader {
	return &reader{inv: inv, o: o, root: o.sysroot, disks: disks.New(inv), devs: make(map[string]*device)}
}

// sys returns the path p of the system, under the root.
func (r *reader) sys(p string) string {
	if r.root == "" {
		return p
	}
	return strings.TrimSuffix(r.root, "/") + p
}

// readFile reads the file p of the system, up to maxFile bytes.
func (r *reader) readFile(p string) ([]byte, error) {
	if r.files != nil {
		s, ok := r.files[p]
		if !ok {
			return nil, fs.ErrNotExist
		}
		return []byte(s), nil
	}
	f, err := r.inv.Open(r.sys(p))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFile))
}

// attr returns the attribute name of the folder dir of sysfs, without its
// last newline, and false when it cannot read it.
func (r *reader) attr(dir, name string) (string, bool) {
	b, err := r.readFile(dir + "/" + name)
	if err != nil {
		return "", false
	}
	return strings.TrimSuffix(string(b), "\n"), true
}

// exists reports whether the file p of the system exists.
func (r *reader) exists(p string) bool {
	_, err := r.inv.Stat(r.sys(p))
	return err == nil
}

// readDir returns the names in the folder p of the system.
func (r *reader) readDir(p string) ([]string, error) {
	fsys, name, err := r.inv.Resolve(r.sys(p))
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list))
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names, nil
}

// physical returns the folder p of the system with its links followed, as
// a path under the root.
func (r *reader) physical(p string) (string, bool) {
	full, err := r.inv.PhysicalPath(r.sys(p), true)
	if err != nil {
		return "", false
	}
	if r.root == "" {
		return full, true
	}
	root, err := r.inv.PhysicalPath(r.root, true)
	if err != nil {
		return "", false
	}
	if root == "/" {
		return full, true
	}
	rest, ok := strings.CutPrefix(full, root)
	if !ok || rest != "" && rest[0] != '/' {
		return "", false
	}
	return rest, true
}

// parseDevno reads a device number as MAJ:MIN.
func parseDevno(s string) (uint64, uint64, bool) {
	a, b, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, 0, false
	}
	maj, err1 := strconv.ParseUint(a, 10, 32)
	min, err2 := strconv.ParseUint(b, 10, 32)
	return maj, min, err1 == nil && err2 == nil
}

// whole returns the whole device kname of /sys/block, or nil when there is
// none.
func (r *reader) whole(kname string) *device {
	if d, ok := r.devs[kname]; ok {
		return d
	}
	var d *device
	dir := "/sys/block/" + kname
	if s, ok := r.attr(dir, "dev"); ok && !strings.Contains(kname, "/") {
		if maj, min, ok := parseDevno(s); ok {
			d = &device{r: r, kname: kname, name: kname, dir: dir, maj: maj, min: min}
			if strings.HasPrefix(kname, "dm-") {
				d.dm = true
				if n, ok := r.attr(dir, "dm/name"); ok && n != "" {
					d.name = n
				}
			}
		}
	}
	r.devs[kname] = d
	return d
}

// partitions returns the partitions of the whole device d.
func (d *device) partitions() []*device {
	names, _ := d.r.readDir(d.dir)
	var list []*device
	for _, n := range names {
		dir := d.dir + "/" + n
		if !d.r.exists(dir + "/partition") {
			continue
		}
		s, ok := d.r.attr(dir, "dev")
		if !ok {
			continue
		}
		maj, min, ok := parseDevno(s)
		if !ok {
			continue
		}
		list = append(list, &device{r: d.r, kname: n, name: n, dir: dir, maj: maj, min: min, disk: d})
	}
	return list
}

// holders returns the whole devices that hold d, as a device of device
// mapper or of RAID.
func (d *device) holders() []*device {
	names, _ := d.r.readDir(d.dir + "/holders")
	var list []*device
	for _, n := range names {
		if h := d.r.whole(n); h != nil {
			list = append(list, h)
		}
	}
	return list
}

// hasSlaves reports whether d sits on other devices.
func (d *device) hasSlaves() bool {
	names, _ := d.r.readDir(d.dir + "/slaves")
	return len(names) > 0
}

// sortDevices sorts list by device number.
func sortDevices(list []*device) {
	slices.SortStableFunc(list, func(a, b *device) int {
		if a.maj != b.maj {
			if a.maj < b.maj {
				return -1
			}
			return 1
		}
		switch {
		case a.min < b.min:
			return -1
		case a.min > b.min:
			return 1
		}
		return 0
	})
}

// children returns the partitions and the holders of d that lsblk shows,
// sorted by device number.
func (d *device) children() []*device {
	if d.r.o.nodeps {
		return nil
	}
	if !d.kidsRead {
		d.kidsRead = true
		if d.disk == nil {
			for _, p := range d.partitions() {
				if d.r.sizeShown(p) {
					d.kids = append(d.kids, p)
				}
			}
		}
		for _, h := range d.holders() {
			if d.r.majorShown(h.maj) && d.r.sizeShown(h) {
				d.kids = append(d.kids, h)
			}
		}
		sortDevices(d.kids)
	}
	return d.kids
}

// majorShown reports whether -I and -e keep the major number maj.
func (r *reader) majorShown(maj uint64) bool {
	if !r.o.hasMajors {
		return true
	}
	return slices.Contains(r.o.majors, maj) == r.o.include
}

// sizeShown reports whether d has a size, or -a shows the empty devices
// too.
func (r *reader) sizeShown(d *device) bool {
	return r.o.all || d.size() > 0
}

// kept reports whether -S, -N and -v keep d.
func (r *reader) kept(d *device) bool {
	if r.o.scsi {
		if _, ok := d.hctl(); !ok {
			return false
		}
	}
	if r.o.nvme && d.transport() != "nvme" {
		return false
	}
	if r.o.virtio && d.transport() != "virtio" {
		return false
	}
	return true
}

// roots returns the whole devices that sit on no other device, which are
// the roots of the tree.
func (r *reader) roots(ctx context.Context) ([]*device, error) {
	if r.files != nil {
		var list []*device
		for _, d := range r.hostDevs {
			// A device of the host without a size is one that only root
			// can ask, so it shows.
			if !d.below && r.majorShown(d.maj) && r.kept(d) {
				list = append(list, d)
			}
		}
		return list, nil
	}
	names, err := r.readDir("/sys/block")
	if err != nil {
		if r.root != "" {
			return nil, nil
		}
		return nil, err
	}
	var list []*device
	for _, n := range names {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		d := r.whole(n)
		if d == nil || d.hasSlaves() || !r.majorShown(d.maj) || !r.sizeShown(d) || !r.kept(d) {
			continue
		}
		list = append(list, d)
	}
	return list, nil
}

// operand returns the device that the operand arg names, or nil after it
// writes why it cannot. lsblk finds a whole device by the name of the file
// in /sys/block, and else by its number.
func (r *reader) operand(arg string) *device {
	if r.files != nil {
		return r.hostOperand(arg)
	}
	info, err := r.inv.Stat(arg)
	if err != nil {
		r.inv.Errorf("%s: %s", arg, applet.ErrorText(err))
		return nil
	}
	st, ok := vfs.StatOf(info)
	if !ok || info.Mode()&fs.ModeDevice == 0 || info.Mode()&fs.ModeCharDevice != 0 {
		r.inv.Errorf("%s: not a block device", arg)
		return nil
	}
	name := arg
	if p, err := r.inv.PhysicalPath(arg, true); err == nil {
		name = p
	}
	name = path.Base(name)
	maj, min := major(st.Rdev), minor(st.Rdev)
	if s, ok := r.attr("/sys/block/"+name, "dev"); ok {
		if a, b, ok := parseDevno(s); ok {
			maj, min = a, b
		}
	}
	dir, ok := r.physical("/sys/dev/block/" + strconv.FormatUint(maj, 10) + ":" + strconv.FormatUint(min, 10))
	if !ok {
		return nil
	}
	kname := path.Base(dir)
	parent := path.Base(path.Dir(dir))
	if !r.exists(dir + "/partition") {
		return r.whole(kname)
	}
	disk := r.whole(parent)
	if disk == nil {
		return nil
	}
	for _, p := range disk.partitions() {
		if p.kname == kname {
			return p
		}
	}
	return nil
}

// major and minor return the numbers of the device number dev of Linux.
func major(dev uint64) uint64 {
	return (dev>>8)&0xfff | (dev>>32)&^0xfff
}

func minor(dev uint64) uint64 {
	return dev&0xff | (dev>>12)&^0xff
}

// readMounts reads the mounts and the swaps of the system, once.
func (r *reader) readMounts() {
	if r.mountsRead {
		return
	}
	r.mountsRead = true
	if b, err := r.readFile("/proc/self/mountinfo"); err == nil {
		r.mounts = mounts.ParseMountinfo(string(b))
	}
	if b, err := r.readFile("/proc/swaps"); err == nil {
		for i, line := range strings.Split(string(b), "\n") {
			if f := strings.Fields(line); i > 0 && len(f) > 0 {
				r.swaps = append(r.swaps, mounts.Unescape(f[0]))
			}
		}
	}
}

// mountsOf returns the mounts of d, the last of mountinfo first, as
// libmount finds them by number or by the path of the device.
func (d *device) mountsOf() (list []mounts.Entry, swap bool) {
	d.r.readMounts()
	p := d.path()
	for _, s := range d.r.swaps {
		if s == p || s == "/dev/"+d.kname {
			swap = true
		}
	}
	for i := len(d.r.mounts) - 1; i >= 0; i-- {
		m := d.r.mounts[i]
		if d.host != nil && d.isSource(m.Source) || d.host == nil && (m.Major == d.maj && m.Minor == d.min || m.Source == p) {
			list = append(list, m)
		}
	}
	return list, swap
}

// mountpoints returns where d is mounted, with [SWAP] for a swap.
func (d *device) mountpoints() []string {
	list, swap := d.mountsOf()
	var out []string
	if swap {
		out = append(out, "[SWAP]")
	}
	for _, m := range list {
		out = append(out, m.Target)
	}
	return out
}

// mountpoint returns the mount of d that shows its whole file system, or
// else its last mount.
func (d *device) mountpoint() string {
	list, swap := d.mountsOf()
	if swap {
		return "[SWAP]"
	}
	for _, m := range list {
		if m.Root == "/" {
			return m.Target
		}
	}
	if len(list) > 0 {
		return list[0].Target
	}
	return ""
}

// path returns the path of the node of d in /dev.
func (d *device) path() string {
	if d.dm && d.name != d.kname {
		return "/dev/mapper/" + d.name
	}
	return "/dev/" + d.kname
}

// whole returns the whole device of d, which is d itself unless it is a
// partition.
func (d *device) whole() *device {
	if d.disk != nil {
		return d.disk
	}
	return d
}

// size returns the size of d in bytes.
func (d *device) size() uint64 {
	s, _ := d.r.attr(d.dir, "size")
	n, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n * 512
}

// hctl returns the host, the channel, the target and the LUN of a device
// of SCSI, from the name of the folder that its link "device" names.
func (d *device) hctl() ([4]uint64, bool) {
	var h [4]uint64
	fsys, name, err := d.r.inv.Resolve(d.r.sys(d.dir + "/device"))
	if err != nil {
		return h, false
	}
	target, err := fs.ReadLink(fsys, name)
	if err != nil {
		return h, false
	}
	f := strings.Split(path.Base(target), ":")
	if len(f) != 4 {
		return h, false
	}
	for i, s := range f {
		n, rest, ok, over := strtoul(s)
		if !ok || over || rest != "" {
			return h, false
		}
		h[i] = n
	}
	return h, true
}

// transport returns the transport of d, as sata, usb or nvme.
func (d *device) transport() string {
	if d.host != nil {
		return d.host.Transport
	}
	h, ok := d.hctl()
	if !ok {
		switch {
		case strings.HasPrefix(d.kname, "nvme"):
			return "nvme"
		case strings.HasPrefix(d.kname, "vd"):
			return "virtio"
		case strings.HasPrefix(d.kname, "mmcblk"):
			return "mmc"
		}
		return ""
	}
	host := "host" + strconv.FormatUint(h[0], 10)
	hctl := strconv.FormatUint(h[0], 10) + ":" + strconv.FormatUint(h[1], 10) + ":" + strconv.FormatUint(h[2], 10) + ":" + strconv.FormatUint(h[3], 10)
	switch {
	case d.r.exists("/sys/class/spi_host/" + host):
		return "spi"
	case d.r.exists("/sys/class/fc_host/" + host):
		return "fc"
	case d.r.exists("/sys/class/sas_host/" + host):
		return "sas"
	case d.r.exists(d.dir + "/device/ieee1394_id"):
		return "sbp"
	case d.r.exists("/sys/class/iscsi_host/" + host):
		return "iscsi"
	}
	if p, ok := d.r.physical("/sys/bus/scsi/devices/" + hctl); ok && strings.Contains(p, "usb") {
		return "usb"
	}
	if name, ok := d.r.attr("/sys/class/scsi_host/"+host, "proc_name"); ok {
		switch {
		case strings.HasPrefix(name, "ahci"), strings.HasPrefix(name, "sata"):
			return "sata"
		case strings.Contains(name, "ata"):
			return "ata"
		}
	}
	return ""
}

// chain returns the folders from the physical folder of d up to
// /sys/devices.
func (d *device) chain() []string {
	p, ok := d.r.physical(d.dir)
	if !ok {
		return nil
	}
	var list []string
	for i := 0; i < 64 && strings.HasPrefix(p, "/sys/devices/"); i++ {
		list = append(list, p)
		p = path.Dir(p)
	}
	return list
}

// hotplug reports whether a device in the chain of d says that it is
// removable, before one says that it is fixed.
func (d *device) hotplug() bool {
	if d.host != nil {
		return d.whole().host.Removable || d.whole().host.Transport == "usb"
	}
	for _, p := range d.chain() {
		switch s, _ := d.r.attr(p, "removable"); s {
		case "removable":
			return true
		case "fixed":
			return false
		}
	}
	return false
}

// subsystems returns the subsystems of the chain of d, each once.
func (d *device) subsystems() string {
	var list []string
	for _, p := range d.chain() {
		fsys, name, err := d.r.inv.Resolve(d.r.sys(p + "/subsystem"))
		if err != nil {
			continue
		}
		target, err := fs.ReadLink(fsys, name)
		if err != nil {
			continue
		}
		if s := path.Base(target); !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return strings.Join(list, ":")
}

// queue returns the attribute name of the queue of d, which a partition
// takes from its whole device.
func (d *device) queue(name string) string {
	s, _ := d.r.attr(d.whole().dir, "queue/"+name)
	return s
}

// devType returns the type of d, as disk, part, crypt or lvm.
func (d *device) devType() string {
	if d.host != nil {
		return strings.ToLower(d.host.Type)
	}
	var t string
	switch {
	case d.disk != nil:
		return "part"
	case d.dm:
		if uuid, ok := d.r.attr(d.dir, "dm/uuid"); ok && uuid != "" {
			t, _, _ = strings.Cut(uuid, "-")
			if len(t) >= 4 && strings.EqualFold(t[:4], "part") {
				t = t[:4]
			}
		}
		if t == "" {
			t = "dm"
		}
	case strings.HasPrefix(d.kname, "loop"):
		t = "loop"
	case strings.HasPrefix(d.kname, "md"):
		t = "md"
		if s, ok := d.r.attr(d.dir, "md/level"); ok {
			t = s
		}
	default:
		t = "disk"
		if s, ok := d.r.attr(d.dir, "device/type"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				if name, ok := scsiTypes[n]; ok {
					t = name
				}
			}
		}
	}
	return strings.ToLower(t)
}

// scsiTypes holds the names of the types of the devices of SCSI.
var scsiTypes = map[int]string{
	0x00: "disk", 0x01: "tape", 0x02: "printer", 0x03: "processor", 0x04: "worm",
	0x05: "rom", 0x06: "scanner", 0x07: "mo-disk", 0x08: "changer", 0x09: "comm",
	0x0c: "raid", 0x0d: "enclosure", 0x0e: "rbc", 0x11: "osd", 0x7f: "no-lun",
}

// state returns the state of d, from its device or from device mapper.
func (d *device) state() string {
	if d.disk != nil {
		return ""
	}
	if d.dm {
		if s, ok := d.r.attr(d.dir, "dm/suspended"); ok {
			if strings.TrimSpace(s) == "1" {
				return "suspended"
			}
			return "running"
		}
		return ""
	}
	s, _ := d.r.attr(d.dir, "device/state")
	return s
}

// mqueues returns the number of the queues of the whole device of d, or 0
// when it has no folder mq.
func (d *device) mqueues() int {
	names, _ := d.r.readDir(d.whole().dir + "/mq")
	return len(names)
}

// props holds the properties of a device that udev gives, or the file of
// the device under --sysroot.
type props struct {
	label, uuid, partLabel, ptUUID, ptType, fsType, fsVersion string
	partType, partUUID, partFlags, partN                      string
	model, wwn, serial, idLink                                string
	mode, owner, group                                        string
	// unread is true when udev knows nothing about the device, and lsblk did
	// not read its content.
	unread bool
}

// properties returns the properties of d, once read.
func (d *device) properties() *props {
	if d.props != nil {
		return d.props
	}
	d.props = &props{}
	if d.r.root != "" {
		name := d.kname
		if d.dm && d.name != d.kname {
			name = "mapper/" + d.name
		}
		if b, err := d.r.readFile("/dev/" + name); err == nil {
			d.props.readFile(b)
		}
		return d.props
	}
	b, err := d.r.readFile("/run/udev/data/b" + strconv.FormatUint(d.maj, 10) + ":" + strconv.FormatUint(d.min, 10))
	if err == nil {
		d.props.readUdev(b)
	} else {
		d.props.unread = true
	}
	return d.props
}

// content returns the properties of d with those of its content. Without the
// database of udev it reads the device itself, when the user can read it.
func (d *device) content() *props {
	p := d.properties()
	if !p.unread {
		return p
	}
	p.unread = false
	disk, err := d.r.disks.Open(d.path())
	if err != nil {
		return p
	}
	defer disk.Close()
	tags, _ := disk.Tags()
	p.fsType, p.fsVersion = superblock.Get(tags, "TYPE"), superblock.Get(tags, "VERSION")
	p.label, p.uuid = superblock.Get(tags, "LABEL"), superblock.Get(tags, "UUID")
	p.ptType, p.ptUUID = superblock.Get(tags, "PTTYPE"), superblock.Get(tags, "PTUUID")
	if e, ok := disk.Entry(); ok {
		p.partLabel, p.partUUID, p.partType = e.Name, e.UUID, e.Type
		p.partN = strconv.Itoa(e.Number)
		if e.Flags != 0 {
			p.partFlags = "0x" + strconv.FormatUint(e.Flags, 16)
		}
		if p.ptType == "" {
			p.ptType = e.Scheme
		}
	}
	return p
}

// readFile reads the lines KEY=VALUE of the file of a device. The first
// line with a value fills each property.
func (p *props) readFile(b []byte) {
	type key struct {
		name  string
		field *string
		hex   bool
	}
	keys := []key{
		{"ID_FS_LABEL_ENC", &p.label, true}, {"ID_FS_UUID_ENC", &p.uuid, true},
		{"ID_PART_ENTRY_NAME", &p.partLabel, true}, {"ID_PART_TABLE_UUID", &p.ptUUID, false},
		{"ID_PART_TABLE_TYPE", &p.ptType, false}, {"ID_FS_TYPE", &p.fsType, false},
		{"ID_FS_VERSION", &p.fsVersion, false}, {"ID_PART_ENTRY_TYPE", &p.partType, false},
		{"ID_PART_ENTRY_UUID", &p.partUUID, false}, {"ID_PART_ENTRY_FLAGS", &p.partFlags, false},
		{"ID_PART_ENTRY_NUMBER", &p.partN, false}, {"ID_MODEL", &p.model, false},
		{"ID_WWN_WITH_EXTENSION", &p.wwn, false}, {"ID_WWN", &p.wwn, false},
		{"ID_SCSI_SERIAL", &p.serial, false}, {"ID_SERIAL_SHORT", &p.serial, false},
		{"ID_SERIAL", &p.serial, false}, {"ID_PART_ENTRY_SCHEME", &p.ptType, false},
		{"MODE", &p.mode, false}, {"OWNER", &p.owner, false}, {"GROUP", &p.group, false},
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(nil, maxFile)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok || v == "" {
			continue
		}
		for _, key := range keys {
			if key.name == k && *key.field == "" {
				if key.hex {
					v = unhex(v)
				}
				*key.field = v
				break
			}
		}
	}
}

// readUdev reads the database of udev for a device: the properties of the
// lines E: and the links of the lines S:.
func (p *props) readUdev(b []byte) {
	env := make(map[string]string)
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "E:"); ok {
			if k, v, ok := strings.Cut(v, "="); ok {
				env[k] = v
			}
		} else if v, ok := strings.CutPrefix(line, "S:disk/by-id/"); ok && v != "" {
			if p.idLink == "" || len(v) < len(p.idLink) {
				p.idLink = v
			}
		}
	}
	first := func(names ...string) string {
		for _, n := range names {
			if v, ok := env[n]; ok {
				return v
			}
		}
		return ""
	}
	p.label = unhex(env["ID_FS_LABEL_ENC"])
	p.uuid = unhex(env["ID_FS_UUID_ENC"])
	p.ptUUID = env["ID_PART_TABLE_UUID"]
	p.ptType = first("ID_PART_TABLE_TYPE", "ID_PART_ENTRY_SCHEME")
	p.partLabel = unhex(env["ID_PART_ENTRY_NAME"])
	p.fsType = env["ID_FS_TYPE"]
	p.fsVersion = env["ID_FS_VERSION"]
	p.partType = env["ID_PART_ENTRY_TYPE"]
	p.partUUID = env["ID_PART_ENTRY_UUID"]
	p.partN = env["ID_PART_ENTRY_NUMBER"]
	p.partFlags = env["ID_PART_ENTRY_FLAGS"]
	p.wwn = first("ID_WWN_WITH_EXTENSION", "ID_WWN")
	p.serial = normalSpace(first("SCSI_IDENT_SERIAL", "ID_SCSI_SERIAL", "ID_SERIAL_SHORT", "ID_SERIAL"))
	if v, ok := env["ID_MODEL_ENC"]; ok {
		p.model = normalSpace(unhex(v))
	} else {
		p.model = normalSpace(env["ID_MODEL"])
	}
}

// normalSpace removes the blanks at both ends of s and joins each run of
// blanks in it into one space.
func normalSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// unhex reads the escapes \xHH of a property of udev.
func unhex(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' && isHex(s[i+2]) && isHex(s[i+3]) {
			v, _ := strconv.ParseUint(s[i+2:i+4], 16, 8)
			b.WriteByte(byte(v))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// isHex reports whether c is a hexadecimal digit.
func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
