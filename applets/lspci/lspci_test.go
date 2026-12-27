package lspci

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/sysdev/sysdevtest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lspci and compares the answers with
// pciutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lspci)
}

// TestTrees compares the answers for the trees of testdata with those of
// lspci of pciutils 3.15.0.
func TestTrees(t *testing.T) {
	sysdevtest.Golden(t, Lspci, 80)
}

// header returns a configuration space of size bytes with the numbers
// 1234:5678 and the class 0200.
func header(size int) []byte {
	b := make([]byte, size)
	copy(b, []byte{0x34, 0x12, 0x78, 0x56, 0, 0, 0x10, 0, 3, 0, 0, 2})
	b[0x34] = 0x40
	return b
}

// lineWith returns the lines of text that hold part.
func lineWith(text, part string) string {
	var out strings.Builder
	for l := range strings.Lines(text) {
		if strings.Contains(l, part) {
			out.WriteString(strings.TrimSpace(l) + "\n")
		}
	}
	return out.String()
}

// ownList is a list of the system without a name for the devices of the tests.
const ownList = "usr/share/hwdata/pci.ids: fffe  None\n"

// sysfs returns a system with one device, whose configuration space is conf.
func sysfs(t testing.TB, conf []byte, more string) *vfs.Mem {
	t.Helper()
	const dir = "sys/bus/pci/devices/0000:00:01.0/"
	text := dir + "config = " + hex.EncodeToString(conf) + "\n" + strings.ReplaceAll(more, "@", dir)
	return sysdevtest.Parse(t, ownList+text)
}

// TestPin writes the right letter of a pin of an interrupt. The reference
// 3.15.0 writes the next letter.
func TestPin(t *testing.T) {
	b := header(256)
	b[0x3d] = 1
	out, _, _ := sysdevtest.Run(Lspci, sysfs(t, b, "@irq: 9\n"), applet.Host{}, "-vv")
	if got, want := lineWith(out, "Interrupt"), "Interrupts: pin A routed to IRQ 9\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestVital writes the vital product data of a card, and stops where it
// lies about its size.
func TestVital(t *testing.T) {
	b := header(256)
	b[0x40] = 3
	for _, c := range []struct{ vpd, want string }{
		{"820400436172642d", "Not readable"},
		{"82040043617264900a00504e024142534e0158ff", "PN"},
		{"8204004361726490ff00504e0241", "Card"},
		{"ff", "Not readable"},
		{"78", "End"},
	} {
		out, stderr, st := sysdevtest.Run(Lspci, sysfs(t, b, "@vpd = "+c.vpd+"\n"), applet.Host{}, "-vv")
		if st != 0 || stderr != "" || !strings.Contains(out, "Vital Product Data") {
			t.Errorf("%s: got the status %d, %q and %q", c.vpd, st, stderr, out)
		}
		if c.vpd != "820400436172642d" && !strings.Contains(out, c.want) {
			t.Errorf("%s: %q is not in %q", c.vpd, c.want, out)
		}
	}
}

// TestModules finds the modules that drive a device, in files first.
func TestModules(t *testing.T) {
	const alias = "pci:v00001234d00005678sv00000000sd00000000bc02sc00i00"
	more := `@modalias: ` + alias + `
proc/sys/kernel/osrelease: 7.0-made-up
lib/modules/7.0-made-up/modules.alias: alias pci:v00001234d*sv*sd*bc*sc*i* netone
`
	out, _, _ := sysdevtest.Run(Lspci, sysfs(t, header(64), more), applet.Host{}, "-k")
	if got, want := lineWith(out, "Kernel modules"), "Kernel modules: netone\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	builtin := hex.EncodeToString([]byte("nettwo.alias=pci:v*d00005678sv*sd*bc*sc*i*\x00other.alias=pci:v00009999d*\x00"))
	more = strings.Replace(more, "modules.alias: alias pci:v00001234", "modules.alias: alias pci:v00009999", 1) +
		"lib/modules/7.0-made-up/modules.builtin.modinfo = " + builtin + "\n"
	out, _, _ = sysdevtest.Run(Lspci, sysfs(t, header(64), more), applet.Host{}, "-k")
	if got, want := lineWith(out, "Kernel modules"), "Kernel modules: nettwo\n"; got != want {
		t.Errorf("in the kernel: got %q, want %q", got, want)
	}
}

// TestProc reads /proc/bus/pci of Linux.
func TestProc(t *testing.T) {
	line := "0108\t12345678\t10\t               f0000000" + strings.Repeat("\t0", 6) + "\t1000" + strings.Repeat("\t0", 6) + "\tnetdrv\n"
	mem := sysdevtest.Parse(t, "proc/bus/pci/01/01.0 = "+hex.EncodeToString(header(256))+"\n-- proc/bus/pci/devices --\n"+line+"-- end --\n")
	out, stderr, st := sysdevtest.Run(Lspci, mem, applet.Host{}, "-A", "linux-proc", "-v", "-n")
	for _, want := range []string{"01:01.0 0200: 1234:5678 (rev 03)", "Memory at f0000000", "[size=4K]", "driver in use: netdrv"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is not in %q", want, out)
		}
	}
	if st != 0 || stderr != "" {
		t.Errorf("got the status %d and %q", st, stderr)
	}
}

// loops holds chains of capabilities that go around, or lead out of the
// configuration space.
func TestLoops(t *testing.T) {
	for name, edit := range map[string]func(b []byte){
		"itself":       func(b []byte) { copy(b[0x40:], []byte{1, 0x40}) },
		"two":          func(b []byte) { copy(b[0x40:], []byte{1, 0x80}); copy(b[0x80:], []byte{5, 0x40}) },
		"the header":   func(b []byte) { copy(b[0x40:], []byte{1, 0x04}) },
		"the end":      func(b []byte) { copy(b[0x40:], []byte{0x10, 0xfc}); copy(b[0xfc:], []byte{0x10, 0, 0xff, 0xff}) },
		"far":          func(b []byte) { copy(b[0x40:], []byte{0x10, 0, 2, 0}); copy(b[0x100:], []byte{1, 0, 1, 0xff}) },
		"far, itself":  func(b []byte) { copy(b[0x40:], []byte{0x10, 0, 2, 0}); copy(b[0x100:], []byte{3, 0, 1, 0x10}) },
		"each the end": func(b []byte) { copy(b[0x40:], []byte{0x10, 0, 2, 0}); copy(b[0xffc:], []byte{1, 0, 1, 0x10}) },
	} {
		b := header(4096)
		edit(b)
		out, _, st := sysdevtest.Run(Lspci, sysfs(t, b, ""), applet.Host{}, "-vvv")
		if st != 0 || !strings.Contains(out, "Capabilities:") || len(out) > 100_000 {
			t.Errorf("%s: got the status %d and %d bytes", name, st, len(out))
		}
	}
}

// TestBridgeLoop writes the tree of two bridges that hold each other.
func TestBridgeLoop(t *testing.T) {
	var text strings.Builder
	for i, buses := range []string{"02 02", "01 01"} {
		b := header(64)
		b[0x0b], b[0x0a], b[0x0e], b[0x34] = 6, 4, 1, 0
		fmt.Fprintf(&text, "%02x:00.0 x\n", i+1)
		h, _ := hex.DecodeString(strings.ReplaceAll(buses, " ", ""))
		copy(b[0x19:], h)
		for at := 0; at < len(b); at += 16 {
			fmt.Fprintf(&text, "%02x: % x\n", at, b[at:at+16])
		}
		text.WriteString("\n")
	}
	mem := sysdevtest.Parse(t, "-- w/dump --\n"+text.String()+"-- end --\n")
	for _, flags := range []string{"-t", "-P", "-PP", "-tv"} {
		out, _, st := sysdevtest.Run(Lspci, mem, applet.Host{}, flags, "-F", "/w/dump")
		if st != 0 || out == "" || len(out) > 1000 {
			t.Errorf("%s: got the status %d and %q", flags, st, out)
		}
	}
}

// fakeBus is the part PCI of a system without sysfs.
type fakeBus struct {
	devs []applet.PCIDevice
	conf []byte
	err  error
}

func (b fakeBus) PCIMethod() string                       { return "fake" }
func (b fakeBus) PCIDevices() ([]applet.PCIDevice, error) { return b.devs, b.err }
func (b fakeBus) PCIConfig(_ applet.PCIDevice, n int) ([]byte, error) {
	if b.conf == nil {
		return nil, errors.ErrUnsupported
	}
	return b.conf[:min(n, len(b.conf))], nil
}

// TestHost lists the devices of a system without sysfs, with and without a
// configuration space.
func TestHost(t *testing.T) {
	d := applet.PCIDevice{Bus: 2, Device: 3, Function: 1, VendorID: 0x1234, DeviceID: 0x5678, Class: 0x0200, Revision: 3, Driver: "em0"}
	out, _, st := sysdevtest.Run(Lspci, vfs.NewMem(), applet.Host{PCI: fakeBus{devs: []applet.PCIDevice{d}}}, "-n")
	if want := "02:03.1 0200: 1234:5678 (rev 03)\n"; st != 0 || out != want {
		t.Errorf("got the status %d and %q, want %q", st, out, want)
	}
	out, _, _ = sysdevtest.Run(Lspci, vfs.NewMem(), applet.Host{PCI: fakeBus{devs: []applet.PCIDevice{d}}}, "-v", "-n")
	if !strings.Contains(out, "does not give the configuration space") || strings.Contains(out, "Flags:") {
		t.Errorf("without a configuration space: got %q", out)
	}
	d.Config = header(64)
	b := header(4096)
	copy(b[0x40:], []byte{0x10, 0, 2, 0})
	copy(b[0x100:], []byte{3, 0, 1, 0, 1, 2, 3, 4, 5, 6, 7, 8})
	out, _, _ = sysdevtest.Run(Lspci, vfs.NewMem(), applet.Host{PCI: fakeBus{devs: []applet.PCIDevice{d}, conf: b}}, "-v", "-n")
	if want := "Device Serial Number 08-07-06-05-04-03-02-01"; !strings.Contains(out, want) {
		t.Errorf("with a configuration space: %q is not in %q", want, out)
	}
	_, stderr, st := sysdevtest.Run(Lspci, vfs.NewMem(), applet.Host{PCI: fakeBus{err: errors.New("no way in")}})
	if st == 0 || !strings.Contains(stderr, "no way in") {
		t.Errorf("an error: got the status %d and %q", st, stderr)
	}
	_, stderr, st = sysdevtest.Run(Lspci, vfs.NewMem(), applet.Host{})
	if st == 0 || stderr == "" {
		t.Errorf("no way to the devices: got the status %d and %q", st, stderr)
	}
}

// TestCarried shows the names of the copy that hail carries when the system has
// no list, and never otherwise.
func TestCarried(t *testing.T) {
	host := applet.Host{PCI: fakeBus{devs: []applet.PCIDevice{{VendorID: 0x8086, DeviceID: 0x1237, Class: 0x0600}}}}
	const none = "00:00.0 Class 0600: Device 8086:1237\n"
	for _, c := range []struct{ name, tree, flags, want string }{
		{"no list", "", "", "00:00.0 Host bridge: Intel Corporation 440FX - 82441FX PMC [Natoma]\n"},
		{"no list, numbers", "", "-n", "00:00.0 0600: 8086:1237\n"},
		{"a list of the system", ownList, "", none},
		{"a list of -i", "w/ids: 8086  Own\n", "-i /w/ids", "00:00.0 Class 0600: Own Device 1237\n"},
		{"no file of -i", "", "-i /w/ids", none},
	} {
		out, stderr, st := sysdevtest.Run(Lspci, sysdevtest.Parse(t, c.tree), host, strings.Fields(c.flags)...)
		if st != 0 || out != c.want {
			t.Errorf("%s: got the status %d, %q and %q, want %q", c.name, st, out, stderr, c.want)
		}
	}
}

// TestLive lists the devices of the system of the test. A system can have
// none, or refuse, and then lspci says so.
func TestLive(t *testing.T) {
	for _, flags := range [][]string{{"-n"}, {"-nvv"}, {"-t"}, {"-nmm"}, {"-nk"}} {
		out, stderr, st := sysdevtest.Run(Lspci, vfs.OS(), applet.SystemHost(), flags...)
		if st != 0 && stderr == "" || st == 0 && strings.Contains(out, "\x1b") {
			t.Errorf("%v: got the status %d and %q", flags, st, out)
		}
		t.Logf("%v: the status %d, %d bytes, %.300q, %.300q", flags, st, len(out), out, stderr)
	}
}

// TestReference compares lspci with the reference on the system of the test.
func TestReference(t *testing.T) {
	bin, err := exec.LookPath("lspci")
	if err != nil || runtime.GOOS != "linux" {
		t.Skip("no reference")
	}
	if v, _ := exec.Command(bin, "--version").Output(); string(v) != "lspci version 3.15.0\n" {
		t.Skipf("the reference is %q", v)
	}
	for _, flags := range []string{"-n", "-nmm", "-nvmmk", "-t", "-PP -n", "-x -n", "-D -nk", "-tvn"} {
		args := append(strings.Fields(flags), "-O", "hwdb.disable=1")
		want, err := exec.Command(bin, args...).Output()
		if err != nil {
			t.Skipf("the reference fails: %v", err)
		}
		out, stderr, _ := sysdevtest.Run(Lspci, vfs.OS(), applet.SystemHost(), args...)
		if out != string(want) {
			t.Errorf("lspci %s: %s\n%s", flags, stderr, sysdevtest.Diff(string(want), out))
		}
	}
}

// FuzzConfig gives lspci a device with a random configuration space.
func FuzzConfig(f *testing.F) {
	for i := range byte(0x16) {
		b := header(256)
		copy(b[0x40:], []byte{i, 0, 0x42, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
		f.Add(b, []byte{0x82, 1, 0, 'x', 0x78})
	}
	for i := range byte(0x35) {
		b := header(4096)
		copy(b[0x40:], []byte{0x10, 0, 0x42, 0})
		copy(b[0x100:], []byte{i, 0, 1, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
		f.Add(b, []byte{0x90, 4, 0, 'P', 'N', 1, 'x'})
	}
	f.Fuzz(func(t *testing.T, conf, vpd []byte) {
		mem := sysfs(t, conf[:min(len(conf), 4096)], "@vpd = "+hex.EncodeToString(vpd)+"\n")
		for _, flags := range [][]string{{"-vvv"}, {"-vb"}, {"-t", "-v"}, {"-vmmk"}, {"-xxxx"}} {
			if out, _, st := sysdevtest.Run(Lspci, mem, applet.Host{}, flags...); st != 0 || len(out) > 4<<20 {
				t.Errorf("%v: got the status %d and %d bytes", flags, st, len(out))
			}
		}
	})
}

// FuzzText gives the readers of text random text: a dump, the regions of a
// device, the lists of modules and the file of /proc.
func FuzzText(f *testing.F) {
	f.Add("00:00.0 x\n00: 34 12 78 56\n10: 00\n\n00:01.0 y\nff0: 00\n")
	f.Add("0x1 0x2 0x200\n0xffffffffffffffff 0x0 0x101\n")
	f.Add("alias pci:v*d*[ab]sv*\\ x\nm.alias=pci:*\x00")
	f.Fuzz(func(t *testing.T, text string) {
		if devs, err := parseDump(text); err == nil && len(devs) > len(text) {
			t.Errorf("%d devices from %d bytes", len(devs), len(text))
		}
		newDevice(address{}, header(64)).resources(text)
		list := moduleList{parseAliases(strings.NewReader(text)), parseBuiltin(strings.NewReader(text))}
		_ = list.find("pci:v00001234d00005678sv0sd0bc02sc00i00")
		mem := sysdevtest.Parse(t, ownList+"w/dump = "+hex.EncodeToString([]byte(text))+"\nproc/bus/pci/devices = "+hex.EncodeToString([]byte(text))+"\n")
		sysdevtest.Run(Lspci, mem, applet.Host{}, "-F", "/w/dump", "-tv")
		sysdevtest.Run(Lspci, mem, applet.Host{}, "-F", "/w/dump", "-PP")
		sysdevtest.Run(Lspci, mem, applet.Host{}, "-A", "linux-proc", "-v")
	})
}
