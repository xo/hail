package applet

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

// show writes the fields of the devices that the tests compare, a line for
// each.
func show(devs []*BlockDevice) string {
	var b strings.Builder
	for _, d := range devs {
		fmt.Fprintf(&b, "%s %s %d", d.Name, d.Type, d.Size)
		if len(d.Parents) > 0 {
			b.WriteString(" on " + strings.Join(d.Parents, ","))
		}
		if len(d.Aliases) > 0 {
			b.WriteString(" also " + strings.Join(d.Aliases, ","))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// conftxt is a value of kern.geom.conftxt, in the form that the functions
// g_conftxt and dumpconf of the source of FreeBSD write it: a disk with a GPT
// and labels, a disk with an MBR and a label of BSD in its first slice, an
// encrypted disk, a mirror of two disks and a drive of CDs.
const conftxt = `0 DISK ada0 17179869184 512 hd 16 sc 63
1 PART ada0p1 524288 512 i 1 o 20480 ty freebsd-boot xs GPT xt 83bd6b9d-7f41-11dc-be0b-001560b84f0f
2 LABEL gpt/boot 524288 512 i 0 o 0
1 PART ada0p2 16106127360 512 i 2 o 544768 ty freebsd-ufs xs GPT xt 516e7cb6-6ecf-11d6-8ff8-00022d09712b
2 LABEL gpt/root 16106127360 512 i 0 o 0
0 DISK da0 4004511744 512 hd 255 sc 63
1 PART da0s1 4004478976 512 i 1 o 32256 ty freebsd xs MBR xt 165
2 PART da0s1a 4004470784 512 i 1 o 8192 ty freebsd-ufs xs BSD xt 7
0 DISK ada1 1073741824 4096 hd 16 sc 63
1 ELI ada1.eli 1073737728 4096
0 DISK ada2 1000 512 hd 16 sc 63
1 MIRROR mirror/gm0 512 512
0 DISK ada3 1000 512 hd 16 sc 63
1 MIRROR mirror/gm0 512 512
0 DISK cd0 0 2048 hd 0 sc 0
`

// TestGeomDevices reads the providers of FreeBSD.
func TestGeomDevices(t *testing.T) {
	devs := geomDevices(conftxt + "\x00")
	want := `ada0 disk 17179869184
ada0p1 part 524288 on ada0 also gpt/boot
ada0p2 part 16106127360 on ada0 also gpt/root
da0 disk 4004511744
da0s1 part 4004478976 on da0
da0s1a part 4004470784 on da0s1
ada1 disk 1073741824
ada1.eli crypt 1073737728 on ada1
ada2 disk 1000
mirror/gm0 raid1 512 on ada2,ada3
ada3 disk 1000
cd0 rom 0
`
	if got := show(devs); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	p := devs[2]
	if p.PartTable != "gpt" || p.PartType != "516e7cb6-6ecf-11d6-8ff8-00022d09712b" || p.PartNumber != 2 || p.Start != 544768 || p.Sector != 512 {
		t.Errorf("ada0p2 is %+v", p)
	}
	if s := devs[4]; s.PartTable != "dos" || s.PartType != "0xa5" {
		t.Errorf("da0s1 is %+v", s)
	}
	for _, text := range []string{"", "x", "0 DISK", "5 PART a 1 1", "-1 DISK a 1 1", "0 LABEL a 1 1\n1 PART a 1 1 i"} {
		geomDevices(text)
	}
}

// TestNamedDisks reads the names of the disks of NetBSD, OpenBSD and
// DragonFly BSD, and the partitions of the mounts.
func TestNamedDisks(t *testing.T) {
	if got, want := diskNames("sd0:3f2b4c5d6e7f8091,cd0:,sd1:"), []string{"sd0", "cd0", "sd1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("OpenBSD: got %q, want %q", got, want)
	}
	names := diskNames("sd1 sd10 dk0 cd0\n")
	got := show(namedDisks(names, []MountPoint{
		{Source: "/dev/sd10a", Size: 5}, {Source: "/dev/sd1e", Size: 6}, {Source: "/dev/dk0", Size: 7},
		{Source: "tmpfs"}, {Source: "/dev/other0"}, {Source: "/dev/"}, {Source: "/dev/sd10a", Size: 9},
	}))
	want := "sd1 disk 0\nsd10 disk 0\ndk0 disk 0\ncd0 rom 0\nsd10a part 5 on sd10\nsd1e part 6 on sd1\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestReadWedge reads a struct dkwedge_info of NetBSD.
func TestReadWedge(t *testing.T) {
	b := make([]byte, wedgeSize)
	copy(b, "dk0")
	copy(b[16:], "root")
	copy(b[144:], "wd0")
	binary.NativeEndian.PutUint64(b[160:], 2048)
	binary.NativeEndian.PutUint64(b[168:], 4096)
	copy(b[176:], "ffs")
	d := &BlockDevice{Name: "dk0", Type: "part"}
	readWedge(d, b)
	readWedge(d, b[:100])
	want := BlockDevice{Name: "dk0", Type: "part", Parents: []string{"wd0"}, PartLabel: "root", Start: 1 << 20, Size: 1 << 21, FSType: "ffs"}
	if !reflect.DeepEqual(*d, want) {
		t.Errorf("got %+v, want %+v", *d, want)
	}
	if got := show(parentsFirst([]*BlockDevice{d, {Name: "wd0", Type: "disk"}})); !strings.HasPrefix(got, "wd0") {
		t.Errorf("the wedge is before its disk:\n%s", got)
	}
}

// TestDarwinDisks reads the names of the disks of macOS.
func TestDarwinDisks(t *testing.T) {
	got := show(darwinDisks([]string{"disk0s2", "disk0", "disk0s1", "rdisk0", "disk3s1s1", "disk3s1", "disk3", "diskx", "disk0s", "disk", "null"}))
	want := "disk0 disk 0\ndisk3 disk 0\ndisk0s2 part 0 on disk0\ndisk0s1 part 0 on disk0\ndisk3s1 part 0 on disk3\ndisk3s1s1 part 0 on disk3s1\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// layoutBytes returns a DRIVE_LAYOUT_INFORMATION_EX in the style style.
func layoutBytes(style uint32, parts ...[]byte) []byte {
	b := make([]byte, layoutHeader)
	binary.LittleEndian.PutUint32(b, style)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(parts)))
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

// partBytes returns a PARTITION_INFORMATION_EX, without what the style adds.
func partBytes(number uint32, start, size uint64) []byte {
	b := make([]byte, layoutEntry)
	binary.LittleEndian.PutUint64(b[8:], start)
	binary.LittleEndian.PutUint64(b[16:], size)
	binary.LittleEndian.PutUint32(b[24:], number)
	return b
}

// descriptorBytes returns a STORAGE_DEVICE_DESCRIPTOR.
func descriptorBytes(removable bool, bus uint32, vendor, product, serial string) []byte {
	b := make([]byte, 40)
	if removable {
		b[10] = 1
	}
	for _, t := range []struct {
		at   int
		text string
	}{{12, vendor}, {16, product}, {24, serial}} {
		if t.text != "" {
			binary.LittleEndian.PutUint32(b[t.at:], uint32(len(b)))
			b = append(append(b, t.text...), 0)
		}
	}
	binary.LittleEndian.PutUint32(b[28:], bus)
	return b
}

// TestWindowsDevices reads the answers of the disks of Windows, in the layout
// that the documentation of winioctl.h gives, and builds the devices.
func TestWindowsDevices(t *testing.T) {
	geometry := make([]byte, 40)
	binary.LittleEndian.PutUint32(geometry[20:], 512)
	binary.LittleEndian.PutUint64(geometry[24:], 1<<40)
	efi := partBytes(1, 1<<20, 100<<20)
	// c12a7328-f81f-11d2-ba4b-00a0c93ec93b, as a GUID in memory.
	copy(efi[32:], []byte{0x28, 0x73, 0x2a, 0xc1, 0x1f, 0xf8, 0xd2, 0x11, 0xba, 0x4b, 0x00, 0xa0, 0xc9, 0x3e, 0xc9, 0x3b})
	for i, c := range utf16.Encode([]rune("EFI é")) {
		binary.LittleEndian.PutUint16(efi[72+2*i:], c)
	}
	var d windowsDisk
	d.readGeometry(geometry)
	d.readDescriptor(descriptorBytes(false, 17, "", "WD_BLACK SN850X ", " 0123 "))
	d.readLayout(layoutBytes(1, efi, partBytes(3, 200<<20, 1<<39)))
	stick := windowsDisk{number: 27}
	stick.readDescriptor(descriptorBytes(true, 7, "Kingston", "DT", ""))
	mbr := partBytes(1, 1<<20, 1<<30)
	mbr[32] = 0x0c
	stick.readLayout(layoutBytes(0, mbr, partBytes(0, 0, 0)))
	extent := make([]byte, 8+24)
	binary.LittleEndian.PutUint32(extent, 1)
	binary.LittleEndian.PutUint64(extent[16:], 200<<20)
	binary.LittleEndian.PutUint64(extent[24:], 1<<39)
	devs := windowsDevices([]windowsDisk{d, stick}, []windowsVolume{
		{letter: 'C', kind: 3, fstype: "NTFS", label: "System"},
		{letter: 'D', kind: driveCDROM, fstype: "CDFS", label: "Disc", size: 700},
		{letter: 'Z', kind: driveRemote, fstype: "NTFS"},
	}, map[byte][]windowsExtent{'C': readExtents(extent)})
	want := `sda disk 1099511627776 also PhysicalDrive0
sda1 part 104857600 on sda
sda3 part 549755813888 on sda also C:
sdab disk 0 also PhysicalDrive27
sdab1 part 1073741824 on sdab
sr0 rom 700 also D:
`
	if got := show(devs); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if d := devs[0]; d.Model != "WD_BLACK SN850X" || d.Serial != "0123" || d.Transport != "nvme" || d.PartTable != "gpt" || d.Sector != 512 {
		t.Errorf("sda is %+v", d)
	}
	if p := devs[1]; p.PartType != "c12a7328-f81f-11d2-ba4b-00a0c93ec93b" || p.PartLabel != "EFI é" {
		t.Errorf("sda1 is %+v", p)
	}
	if p := devs[2]; p.FSType != "ntfs" || p.Label != "System" {
		t.Errorf("sda3 is %+v", p)
	}
	if p := devs[4]; p.PartType != "0xc" || p.PartTable != "dos" || !p.Removable || devs[3].Vendor != "Kingston" {
		t.Errorf("sdab1 is %+v", p)
	}
	v := windowsVolume{letter: 'C', kind: 3, fstype: "NTFS", size: 9}
	if got, want := v.mount(), (MountPoint{Source: "C:", Target: "/c", Type: "ntfs", Size: 9}); got != want {
		t.Errorf("the mount of C: is %+v, want %+v", got, want)
	}
}

// FuzzGeomDevices checks that no value of kern.geom.conftxt stops lsblk.
func FuzzGeomDevices(f *testing.F) {
	f.Add(conftxt)
	f.Fuzz(func(_ *testing.T, text string) { geomDevices(text) })
}

// FuzzWindowsDisk checks that no answer of a disk stops lsblk.
func FuzzWindowsDisk(f *testing.F) {
	f.Add(layoutBytes(1, partBytes(1, 2, 3)), descriptorBytes(true, 7, "a", "b", "c"))
	f.Fuzz(func(_ *testing.T, a, b []byte) {
		var d windowsDisk
		d.readGeometry(a)
		d.readLayout(a)
		d.readDescriptor(b)
		windowsDevices([]windowsDisk{d}, []windowsVolume{{letter: 'C'}}, map[byte][]windowsExtent{'C': readExtents(b)})
	})
}
