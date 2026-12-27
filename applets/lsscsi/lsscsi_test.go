package lsscsi

import (
	"encoding/hex"
	"io/fs"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/sysdev/sysdevtest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lsscsi and compares the answers with the
// reference.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lsscsi)
}

// TestTrees compares the answers for the trees of testdata with those of
// lsscsi 0.32.
func TestTrees(t *testing.T) {
	sysdevtest.Golden(t, Lsscsi, 100)
}

// TestUsage refuses wrong flags and addresses.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{{"-J"}, {"-y"}, {"-t", "-u"}, {"-t", "-l"}, {"1:2:3:4:5"}, {"zz"}} {
		if out, stderr, st := sysdevtest.Run(Lsscsi, vfs.NewMem(), applet.Host{}, args...); st != 1 || out != "" || stderr == "" {
			t.Errorf("%q: got the status %d, %q and %q", args, st, out, stderr)
		}
	}
}

// page returns a page 0x83 with the designators in hex.
func page(list ...string) []byte {
	b, err := hex.DecodeString(strings.Join(list, ""))
	if err != nil {
		panic(err)
	}
	return append([]byte{0, pageID, byte(len(b) >> 8), byte(len(b))}, b...)
}

// TestUnit chooses the name of a logical unit. lsscsi 0.32 gives the same
// names to these pages.
func TestUnit(t *testing.T) {
	const (
		naa  = "010300085001122334455667"
		eui  = "010200080011223344556677"
		uuid = "010a0012" + "1000" + "000102030405060708090a0b0c0d0e0f"
		name = "03080008" + "69716e2e78000000"
		t10  = "0201000c" + "56454e442020202053455231"
		port = "03180008" + "69716e2e78000000"
	)
	for _, c := range []struct {
		page []byte
		want unitID
	}{
		{page(t10, name, uuid, eui, naa), unitID{"naa.", "5001122334455667"}},
		{page(t10, name, uuid, eui), unitID{"eui.", "0011223344556677"}},
		{page(t10, name, uuid), unitID{"uuid.", "00010203-0405-0607-0809-0a0b0c0d0e0f"}},
		{page(t10, name), unitID{"", "iqn.x"}},
		{page(t10), unitID{"t10.", "VEND    SER1"}},
		{page(naa, name, port), unitID{"", "iqn.x"}},
		{page("010a0002" + "1000"), unitID{"", "??"}},
		{page("010300025001"), unitID{}},
		{page(port), unitID{}},
		{page(), unitID{}},
		{nil, unitID{}},
		{page(naa)[:12], unitID{}},
		{append([]byte{0, 0x80}, page(naa)[2:]...), unitID{}},
	} {
		if got := chooseUnit(readDesignators(c.page)); got != c.want {
			t.Errorf("% x: got %+v, want %+v", c.page, got, c.want)
		}
	}
}

// TestLUN writes numbers of logical units as SAM-5 does.
func TestLUN(t *testing.T) {
	a := address{host: 1, channel: 2, target: 3, lun: 0x4005}
	for hex, want := range []string{"[1:2:3:16389]", "[1:2:3:0x4005]", "[1:2:3:0x4005000000000000]"} {
		if got := a.tuple(hex); got != want {
			t.Errorf("the form %d: got %q, want %q", hex, got, want)
		}
	}
	a = address{host: nvmeHost, channel: 0, target: 1, lun: 2}
	if got, want := a.tuple(0)+a.tuple(1)+a.tuple(2), "[N:0:1:2][N:0:1:0x0002][N:0:1:0x00000002]"; got != want {
		t.Errorf("NVMe: got %q, want %q", got, want)
	}
}

// disk is a system with one disk, whose device files and links of udev are
// there too.
const disk = `sys/bus/scsi/devices/0:0:0:0 -> ../../../devices/host0/target0:0:0/0:0:0:0
sys/devices/host0/target0:0:0/0:0:0:0/type: 0
sys/devices/host0/target0:0:0/0:0:0:0/vendor: VEND
sys/devices/host0/target0:0:0/0:0:0:0/model: MODEL
sys/devices/host0/target0:0:0/0:0:0:0/rev: 1.0
sys/devices/host0/target0:0:0/0:0:0:0/block/sda/dev: 8:16
sys/devices/host0/target0:0:0/0:0:0:0/scsi_generic/sg0/dev: 21:16
sys/devices/host0/target0:0:0/0:0:0:0/generic -> scsi_generic/sg0
sys/class/scsi_host/
dev/disk/by-id/ata-DISK -> ../../named
`

// TestNodes finds the device files by their numbers, and the names of a
// disk in the links of udev.
func TestNodes(t *testing.T) {
	const line = "[0:0:0:0]    disk    VEND     MODEL            1.0   "
	for _, c := range []struct{ links, flags, want string }{
		{"", "", line + "/dev/named\n"},
		{"", "-k", line + "/dev/sda \n"},
		{"", "-g", line + "/dev/named  /dev/generic\n"},
		{"scsi-3abc scsi-1x", "-i", line + "/dev/named  3abc\n"},
		{"scsi-1x usb-y", "-i", line + "/dev/named  1x\n"},
		{"usb-y", "-i", line + "/dev/named  usb-y\n"},
		{"wwn-0x5001 scsi-36002", "-w", strings.TrimSpace(line) + "   0x5001                              /dev/named\n"},
		{"scsi-36002", "-w", strings.TrimSpace(line) + "   0x6002                              /dev/named\n"},
	} {
		text := disk
		for _, l := range strings.Fields(c.links) {
			// -w reads the name of the kernel in the link, and -i the numbers of
			// the file behind it.
			to := "named"
			if c.flags == "-w" {
				to = "sda"
			}
			text += "dev/disk/by-id/" + l + " -> ../../" + to + "\n"
		}
		mem := sysdevtest.Parse(t, text)
		root := mem.As(0, 0, nil)
		for name, dev := range map[string]uint64{"named": 8<<8 | 16, "other": 8<<8 | 17} {
			if err := root.Mknod("dev/"+name, fs.ModeDevice|0o660, dev); err != nil {
				t.Fatal(err)
			}
		}
		if err := root.Mknod("dev/generic", fs.ModeDevice|fs.ModeCharDevice|0o660, 21<<8|16); err != nil {
			t.Fatal(err)
		}
		out, stderr, st := sysdevtest.Run(Lsscsi, mem, applet.Host{}, strings.Fields(c.flags)...)
		if got := strings.Join(strings.Fields(out), " "); st != 0 || got != strings.Join(strings.Fields(c.want), " ") {
			t.Errorf("%s with %q: got the status %d, %q and %q, want %q", c.flags, c.links, st, out, stderr, c.want)
		}
	}
}

// fakeBus is the part SCSI of a system without sysfs.
type fakeBus []applet.SCSIDevice

func (b fakeBus) SCSIDevices() ([]applet.SCSIDevice, error) { return b, nil }

// TestHost lists the devices of a system without sysfs, such as Windows.
func TestHost(t *testing.T) {
	host := applet.Host{SCSI: fakeBus{
		{Host: 1, Type: 5, Vendor: "OPT", Model: "DVD", Revision: "0.9", Name: "sr0", Transport: "ata"},
		{Host: 0, Target: 2, LUN: 1, Vendor: "VEND", Model: "MODEL", Revision: "1.0", Name: "sda", Transport: "sas", Size: 1 << 30, Sector: 4096},
	}}
	for flags, want := range map[string]string{
		"":     "[0:0:2:1]    disk    VEND     MODEL            1.0   /dev/sda \n[1:0:0:0]    cd/dvd  OPT      DVD              0.9   /dev/sr0 \n",
		"-t 1": "[1:0:0:0]    cd/dvd  ata                             /dev/sr0 \n",
		"-s 0": "[0:0:2:1]    disk    VEND     MODEL            1.0   /dev/sda   1.07GB\n",
		"-S 0": "[0:0:2:1]    disk    VEND     MODEL            1.0   /dev/sda         262144\n",
		"-c 0": "Attached devices: \nHost: scsi0 Channel: 00 Target: 02 Lun: 01\n  Vendor: VEND     Model: MODEL            Rev: 1.0 \n  Type:   Direct-Access\n",
	} {
		out, stderr, st := sysdevtest.Run(Lsscsi, vfs.NewMem(), host, strings.Fields(flags)...)
		if st != 0 || out != want {
			t.Errorf("%q: got the status %d, %q and %q, want %q", flags, st, out, stderr, want)
		}
	}
	for _, h := range []applet.Host{host, {}} {
		if _, stderr, st := sysdevtest.Run(Lsscsi, vfs.NewMem(), h, "-H"); st != 1 || !strings.Contains(stderr, "/sys") {
			t.Errorf("-H: got the status %d and %q", st, stderr)
		}
	}
}

// TestController finds the device file of a controller of NVMe, which is a
// character device, and that of its namespace, which is a block device. Each has
// the numbers of a file of the other kind too.
func TestController(t *testing.T) {
	mem := sysdevtest.Parse(t, `sys/class/nvme/nvme0 -> ../../devices/pci0/nvme/nvme0
sys/devices/pci0/nvme/nvme0/dev: 241:0
sys/devices/pci0/nvme/nvme0/cntlid: 1
sys/devices/pci0/nvme/nvme0/model: MODEL
sys/devices/pci0/nvme/nvme0/serial: SN
sys/devices/pci0/nvme/nvme0/firmware_rev: 1.0
sys/devices/pci0/nvme/nvme0/nvme0n1/dev: 259:0
`)
	root := mem.As(0, 0, nil)
	if err := root.Mkdir("dev", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, major := range map[string]uint64{"nvme0": 241, "other": 259} {
		if err := root.Mknod("dev/"+name, fs.ModeDevice|fs.ModeCharDevice|0o600, major<<8); err != nil {
			t.Fatal(err)
		}
	}
	for name, major := range map[string]uint64{"nvme0n1": 259, "disk241": 241} {
		if err := root.Mknod("dev/"+name, fs.ModeDevice|0o660, major<<8); err != nil {
			t.Fatal(err)
		}
	}
	for flags, want := range map[string]string{"-H": "/dev/nvme0", "": "/dev/nvme0n1"} {
		out, stderr, st := sysdevtest.Run(Lsscsi, mem, applet.Host{}, strings.Fields(flags)...)
		if st != 0 || !slices.Contains(strings.Fields(out), want) {
			t.Errorf("lsscsi %s: got the status %d, %q and %q, want %s", flags, st, out, stderr, want)
		}
	}
}

// TestLive lists the devices of the system of the test. A system can have
// none, or lack the way to them, and then lsscsi says so.
func TestLive(t *testing.T) {
	for _, flags := range []string{"", "-g", "-t", "-s", "-c", "-H", "-L"} {
		out, stderr, st := sysdevtest.Run(Lsscsi, vfs.OS(), applet.SystemHost(), strings.Fields(flags)...)
		if st != 0 && stderr == "" || strings.Contains(out, "\x1b") {
			t.Errorf("%q: got the status %d and %q", flags, st, out)
		}
		t.Logf("%q: the status %d, %d bytes, %.400q, %.300q", flags, st, len(out), out, stderr)
	}
}

// TestReference compares lsscsi with the reference on the system of the
// test.
func TestReference(t *testing.T) {
	bin, err := exec.LookPath("lsscsi")
	if err != nil || runtime.GOOS != "linux" {
		t.Skip("no reference")
	}
	if v, _ := exec.Command(bin, "-V").CombinedOutput(); !strings.HasPrefix(string(v), "release: 0.32 ") {
		t.Skipf("the reference is %q", v)
	}
	for _, flags := range []string{"", "-g", "-t", "-s", "-c", "-H", "-L", "-kUU"} {
		want, err := exec.Command(bin, strings.Fields(flags)...).Output()
		if err != nil {
			t.Skipf("the reference fails: %v", err)
		}
		out, stderr, _ := sysdevtest.Run(Lsscsi, vfs.OS(), applet.SystemHost(), strings.Fields(flags)...)
		// The kernel counts the requests of a disk that works.
		live := regexp.MustCompile(`(io[a-z]+_cnt)=0x[0-9a-f]+`)
		mask := func(s string) string { return live.ReplaceAllString(s, "$1=N") }
		if out, want := mask(out), mask(string(want)); out != want {
			t.Errorf("lsscsi %s: %s\n%s", flags, stderr, sysdevtest.Diff(want, out))
		}
	}
}

// FuzzUnit gives the decoder of the page 0x83 random bytes, through a disk.
func FuzzUnit(f *testing.F) {
	f.Add(page("010300085001122334455667", "010a00121000000102030405060708090a0b0c0d0e0f"))
	f.Add(page("03080008" + "69716e2e78000000" + "0201000c56454e442020202053455231"))
	f.Add([]byte{0, pageID, 0xff, 0xff, 1, 3, 0, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		total := 0
		for _, d := range readDesignators(b) {
			total += headSize + len(d.data)
		}
		if total > len(b) {
			t.Errorf("%d bytes of names from %d", total, len(b))
		}
		mem := sysdevtest.Parse(t, disk+"sys/devices/host0/target0:0:0/0:0:0:0/vpd_pg83 = "+hex.EncodeToString(b)+"\n")
		for _, flags := range []string{"-ku", "-kUU"} {
			if out, _, st := sysdevtest.Run(Lsscsi, mem, applet.Host{}, flags); st != 0 || len(out) > 4*len(b)+200 {
				t.Errorf("%s: got the status %d and %d bytes", flags, st, len(out))
			}
		}
	})
}

// FuzzAddress gives the readers of an address random text.
func FuzzAddress(f *testing.F) {
	f.Add("1:2:3:4", uint64(5))
	f.Add("[N:0x1:-:*]", uint64(1)<<63)
	f.Fuzz(func(t *testing.T, s string, lun uint64) {
		if a, ok := readAddress(s); ok {
			if g, err := readFilter([]string{a.String()}); err != nil || !g.keep(a) {
				t.Errorf("%q: the filter does not keep %v", s, a)
			}
		}
		_, _ = readFilter([]string{s})
		_, _ = readFilter(strings.Fields(s))
		if wireLUN(wireLUN(lun)) != lun {
			t.Errorf("the unit %#x changes", lun)
		}
		if got := shortLUN(lun); len(got) < 6 || len(got) > 24 {
			t.Errorf("the unit %#x is %q", lun, got)
		}
	})
}
