package lsusb

import (
	"encoding/hex"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/sysdev/sysdevtest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lsusb and compares the answers with usbutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lsusb)
}

// TestTrees compares the answers for the trees of testdata with those of
// lsusb of usbutils 020.
func TestTrees(t *testing.T) {
	sysdevtest.Golden(t, Lsusb, 32)
}

// deviceBytes is the descriptor of a device with one configuration.
var deviceBytes = []byte{18, 1, 0, 2, 0, 0, 0, 64, 0x34, 0x12, 7, 0, 0, 1, 1, 2, 3, 1}

// ownList is a list of the system without a name for the devices of the tests.
const ownList = "usr/share/hwdata/usb.ids: fffe  None\n"

// oneDevice returns a system with one device, with the descriptors b. more
// holds other files, and @ stands for the folder of the device.
func oneDevice(t testing.TB, b []byte, more string) *vfs.Mem {
	t.Helper()
	const dir = "sys/bus/usb/devices/1-1/"
	return sysdevtest.Parse(t, ownList+strings.ReplaceAll(`@busnum: 1
@devnum: 4
@idVendor: 1234
@idProduct: 0007
@bDeviceClass: 00
@bConfigurationValue: 1
@devpath: 1
@speed: 480
@product: Made-up
@descriptors = `+hex.EncodeToString(b)+"\n"+more, "@", dir))
}

// TestStrings shows the strings of the device that sysfs has. The reference
// asks the device itself for them.
func TestStrings(t *testing.T) {
	b := append(append([]byte(nil), deviceBytes...), 9, 2, 18, 0, 1, 1, 4, 0x80, 50, 9, 4, 0, 0, 0, 255, 0, 0, 5)
	mem := oneDevice(t, b, "@configuration: Set one\n@1-1:1.0/bInterfaceNumber: 00\n@1-1:1.0/bAlternateSetting: 0\n@1-1:1.0/interface: Face\n"+
		"sys/bus/usb/devices/1-1:1.0/bInterfaceNumber: 00\nsys/bus/usb/devices/1-1:1.0/bAlternateSetting: 0\nsys/bus/usb/devices/1-1:1.0/interface: Face\n")
	out, stderr, st := sysdevtest.Run(Lsusb, mem, applet.Host{}, "-v")
	if st != 0 || stderr != "" {
		t.Errorf("got the status %d and %q", st, stderr)
	}
	for _, want := range []string{"iProduct                2 Made-up", "iConfiguration          4 Set one"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is not in\n%s", want, out)
		}
	}
}

// TestUsage refuses wrong flags with the status 1.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{{"-Z"}, {"-s"}, {"-d", "1234"}, {"bus"}} {
		if out, stderr, st := sysdevtest.Run(Lsusb, vfs.NewMem(), applet.Host{}, args...); st != 1 || out != "" || stderr == "" {
			t.Errorf("%q: got the status %d, %q and %q", args, st, out, stderr)
		}
	}
}

// TestLies writes a device whose descriptors lie about their sizes.
func TestLies(t *testing.T) {
	for name, tail := range map[string]string{
		"no size":          "0902ffff010100805000000000",
		"a short one":      "090209000101008050" + "0904",
		"past the end":     "090219000101008050" + "ff2411",
		"one byte":         "090219000101008050" + "01",
		"too many ends":    "090219000101008050" + "090400ffff00000000" + "07058102ff",
		"many in one":      "0902ffffffff008050" + strings.Repeat("0904ffffff0e0100ff"+"0424ffff", 200),
		"no device at all": "",
	} {
		b, err := hex.DecodeString(tail)
		if err != nil {
			t.Fatal(err)
		}
		out, _, st := sysdevtest.Run(Lsusb, oneDevice(t, append(append([]byte(nil), deviceBytes...), b...), ""), applet.Host{}, "-v")
		if st != 0 || !strings.Contains(out, "idVendor           0x1234") || len(out) > 1<<20 {
			t.Errorf("%s: got the status %d and %d bytes", name, st, len(out))
		}
	}
	_, stderr, _ := sysdevtest.Run(Lsusb, oneDevice(t, deviceBytes[:9], ""), applet.Host{}, "-v")
	if !strings.Contains(stderr, "descriptors") {
		t.Errorf("a device with 9 bytes: got the error %q", stderr)
	}
}

// TestNode takes the file of a device.
func TestNode(t *testing.T) {
	mem := oneDevice(t, deviceBytes, "")
	out, _, st := sysdevtest.Run(Lsusb, mem, applet.Host{}, "-D", "/dev/bus/usb/001/004")
	if want := "Device: ID 1234:0007  Made-up\n"; st != 0 || !strings.HasPrefix(out, want) {
		t.Errorf("got the status %d and %q", st, out)
	}
	_, stderr, st := sysdevtest.Run(Lsusb, mem, applet.Host{}, "-D", "/dev/bus/usb/001/005")
	if st == 0 || !strings.Contains(stderr, "Cannot open") {
		t.Errorf("no such device: got the status %d and %q", st, stderr)
	}
}

// fakeBus is the part USB of a system without sysfs.
type fakeBus struct {
	devs []applet.USBDevice
	err  error
}

func (b fakeBus) USBDevices() ([]applet.USBDevice, error) { return b.devs, b.err }

// TestHost lists the devices of a system without sysfs.
func TestHost(t *testing.T) {
	devs := []applet.USBDevice{
		{Bus: 1, Address: 5, VendorID: 0x1234, ProductID: 7, Path: "2", Speed: "12", Manufacturer: "Man", Product: "Prod", Driver: "ukbd"},
		{Bus: 1, Address: 1, VendorID: 0, ProductID: 0, Class: 9, Path: "0", Speed: "480", Ports: 4, Driver: "uhub"},
	}
	host := applet.Host{USB: fakeBus{devs: devs}}
	out, _, st := sysdevtest.Run(Lsusb, sysdevtest.Parse(t, ownList), host)
	if want := "Bus 001 Device 001: ID 0000:0000  \nBus 001 Device 005: ID 1234:0007 Man Prod\n"; st != 0 || out != want {
		t.Errorf("got the status %d and %q, want %q", st, out, want)
	}
	out, _, st = sysdevtest.Run(Lsusb, vfs.NewMem(), host, "-t")
	if want := "/:  Bus 001.Port 001: Dev 001, Class=root_hub, Driver=uhub/4p, 480M\n    |__ Port 002: Dev 005"; st != 0 || !strings.HasPrefix(out, want) {
		t.Errorf("the tree: got the status %d and %q", st, out)
	}
	_, stderr, st := sysdevtest.Run(Lsusb, vfs.NewMem(), host, "-v")
	if !strings.Contains(stderr, "descriptors") {
		t.Errorf("no descriptors: got the status %d and %q", st, stderr)
	}
	// Root hubs with the address 0, of Windows and of NetBSD.
	hub := make([]byte, 18)
	hub[0], hub[1] = 18, 1
	zero := applet.Host{USB: fakeBus{devs: []applet.USBDevice{
		{Bus: 1, Class: 9, Path: "0", Speed: "480"}, {Bus: 2, Class: 9, Path: "0", Speed: "480", Product: "Hub", Descriptors: hub},
	}}}
	if out, _, st := sysdevtest.Run(Lsusb, vfs.NewMem(), zero); st != 0 || out != "Bus 002 Device 000: ID 0000:0000  Hub\n" {
		t.Errorf("hubs with the address 0: got the status %d and %q", st, out)
	}
	devs[0].Path = ""
	_, stderr, st = sysdevtest.Run(Lsusb, vfs.NewMem(), host, "-t")
	if st == 0 || !strings.Contains(stderr, "hub") {
		t.Errorf("a system that does not tell the hub: got the status %d and %q", st, stderr)
	}
	for name, h := range map[string]applet.Host{"an error": {USB: fakeBus{err: errors.New("no way in")}}, "no part": {}} {
		if _, stderr, st := sysdevtest.Run(Lsusb, vfs.NewMem(), h); st == 0 || stderr == "" {
			t.Errorf("%s: got the status %d and %q", name, st, stderr)
		}
	}
}

// TestCarried shows the names of the copy that hail carries when the system has
// no list, and never otherwise.
func TestCarried(t *testing.T) {
	host := applet.Host{USB: fakeBus{devs: []applet.USBDevice{{Bus: 1, Address: 2, VendorID: 0x1d6b, ProductID: 2, Path: "0"}}}}
	for name, c := range map[string]struct{ tree, want string }{
		"no list":              {"", "Bus 001 Device 002: ID 1d6b:0002 Linux Foundation 2.0 root hub\n"},
		"a list of the system": {ownList, "Bus 001 Device 002: ID 1d6b:0002  \n"},
	} {
		if out, stderr, st := sysdevtest.Run(Lsusb, sysdevtest.Parse(t, c.tree), host); st != 0 || out != c.want {
			t.Errorf("%s: got the status %d, %q and %q, want %q", name, st, out, stderr, c.want)
		}
	}
}

// TestLive lists the devices of the system of the test. A system can have
// none, or refuse, and then lsusb says so.
func TestLive(t *testing.T) {
	for _, flags := range [][]string{nil, {"-t"}, {"-tvv"}, {"-v"}} {
		out, stderr, st := sysdevtest.Run(Lsusb, vfs.OS(), applet.SystemHost(), flags...)
		if st > 1 || strings.Contains(out, "\x1b") {
			t.Errorf("%v: got the status %d and %q", flags, st, out)
		}
		t.Logf("%v: the status %d, %d bytes, %.400q, %.300q", flags, st, len(out), out, stderr)
	}
}

// TestReference compares lsusb with the reference on the system of the test.
func TestReference(t *testing.T) {
	bin, err := exec.LookPath("lsusb")
	if err != nil || runtime.GOOS != "linux" {
		t.Skip("no reference")
	}
	if v, _ := exec.Command(bin, "-V").Output(); string(v) != "lsusb (usbutils) 020\n" {
		t.Skipf("the reference is %q", v)
	}
	want, err := exec.Command(bin, "-t").Output()
	if err != nil {
		t.Skipf("the reference fails: %v", err)
	}
	out, stderr, _ := sysdevtest.Run(Lsusb, vfs.OS(), applet.SystemHost(), "-t")
	if out != string(want) {
		t.Errorf("lsusb -t: %s\n%s", stderr, sysdevtest.Diff(string(want), out))
	}
}

// FuzzDescriptors gives lsusb a device with random descriptors.
func FuzzDescriptors(f *testing.F) {
	f.Add([]byte{9, 2, 0xff, 0xff, 1, 1, 0, 0x80, 50, 9, 4, 0, 0, 1, 3, 1, 2, 0, 9, 0x21, 0x11, 1, 0, 1, 0x22, 0x34, 0, 7, 5, 0x81, 3, 8, 0, 10})
	for _, class := range [][3]byte{{1, 1, 0}, {1, 2, 0}, {1, 3, 0}, {2, 2, 1}, {3, 0, 0}, {7, 1, 2}, {8, 6, 0x62}, {9, 0, 0}, {11, 0, 0}, {14, 1, 0}, {14, 2, 0}, {0xfe, 1, 1}} {
		b := []byte{9, 2, 0xff, 0xff, 1, 1, 0, 0x80, 50, 9, 4, 0, 0, 1, class[0], class[1], class[2], 0}
		for kind := range byte(0x20) {
			b = append(b, 12, 0x24, kind, 1, 2, 3, 0xff, 0xff, 1, 2, 3, 4)
		}
		b = append(b, append([]byte{54, 0x21}, make([]byte, 52)...)...)
		f.Add(append(b, 9, 5, 1, 9, 0xc8, 0, 1, 0, 0, 7, 0x25, 1, 1, 1, 1, 0, 6, 0x30, 15, 4, 0, 0))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		mem := oneDevice(t, append(append([]byte(nil), deviceBytes...), b...), "")
		out, _, st := sysdevtest.Run(Lsusb, mem, applet.Host{}, "-v")
		if st != 0 || len(out) > 4096*(len(b)+1) {
			t.Errorf("got the status %d and %d bytes from %d", st, len(out), len(b))
		}
		sysdevtest.Run(Lsusb, vfs.NewMem(), applet.Host{USB: fakeBus{devs: []applet.USBDevice{{Bus: 1, Address: 1, Path: "0", Descriptors: b, Config: 1}}}}, "-tvv")
	})
}
