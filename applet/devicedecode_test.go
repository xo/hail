package applet

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// put copies the number v to b at the byte at, in the order num.
func put[T uint8 | uint16 | uint32](num binary.ByteOrder, b []byte, at int, v T) {
	switch v := any(v).(type) {
	case uint8:
		b[at] = v
	case uint16:
		num.PutUint16(b[at:], v)
	case uint32:
		num.PutUint32(b[at:], v)
	}
}

// native is the order of the bytes of the machine.
var native = binary.ByteOrder(binary.LittleEndian)

func init() {
	if binary.NativeEndian.Uint16([]byte{0, 1}) == 1 {
		native = binary.BigEndian
	}
}

// TestReadConfs decodes two records of PCIOCGETCONF and a part of a third.
func TestReadConfs(t *testing.T) {
	for _, size := range []int{confSize14, confSize} {
		b := make([]byte, 2*size+size/2)
		le := binary.LittleEndian
		put(le, b, 0, uint32(1))
		copy(b[4:], []byte{2, 3, 4})
		put(le, b, 10, uint16(0x1111))
		put(le, b, 12, uint16(0x2222))
		put(le, b, 14, uint16(0x1234))
		put(le, b, 16, uint16(0x5678))
		copy(b[18:], []byte{1, 6, 2, 9})
		copy(b[22:], "ahci\x00junk")
		copy(b[size+22:], strings.Repeat("x", 17))
		got := readConfs(b, size)
		want := []PCIDevice{
			{
				Domain: 1, Bus: 2, Device: 3, Function: 4, VendorID: 0x1234, DeviceID: 0x5678, SubVendorID: 0x1111, SubDeviceID: 0x2222,
				Class: 0x0106, ProgIf: 2, Revision: 9, Driver: "ahci",
			},
			{Driver: strings.Repeat("x", 17)},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("records of %d bytes: got %+v, want %+v", size, got, want)
		}
	}
	if got := readConfs(make([]byte, 100), 0); got != nil {
		t.Errorf("records of 0 bytes: got %+v", got)
	}
}

// TestScanPCI scans a bus with a device of one function, one of eight, and
// one that fails in the middle of its header.
func TestScanPCI(t *testing.T) {
	header := func(id uint32, kind byte) []byte {
		b := make([]byte, pciHeaderSize)
		binary.LittleEndian.PutUint32(b, id)
		copy(b[8:], []byte{7, 1, 4, 6})
		b[0x0e] = kind
		copy(b[0x2c:], []byte{0xaa, 0, 0xbb, 0})
		return b
	}
	bus := map[[2]uint8][]byte{
		{0, 0}: header(0x00011234, 0), {0, 1}: header(0x00021234, 0),
		{3, 0}: header(0x00031234, 0x81), {3, 7}: header(0x00041234, 0),
		{4, 0}: header(0x00051234, 0)[:32],
	}
	got := scanPCI(5, 9, 100, func(dev, fn uint8, at int) (uint32, error) {
		b, ok := bus[[2]uint8{dev, fn}]
		if !ok {
			return 0xffffffff, nil
		}
		if at+4 > len(b) {
			return 0, errors.New("no register")
		}
		return binary.LittleEndian.Uint32(b[at:]), nil
	})
	var names []string
	for _, d := range got {
		names = append(names, fmt.Sprintf("%d.%d.%d", d.Device, d.Function, d.DeviceID))
		if d.Domain != 5 || d.Bus != 9 || d.VendorID != 0x1234 || d.Class != 0x0604 || d.ProgIf != 1 || d.Revision != 7 {
			t.Errorf("got the device %+v", d)
		}
	}
	// The function 1 of the device 0 does not count, because the header of
	// the function 0 says that it is alone.
	if want := []string{"0.0.1", "3.0.3", "3.7.4"}; !slices.Equal(names, want) {
		t.Errorf("got the devices %q, want %q", names, want)
	}
	if got[0].SubVendorID != 0xaa || got[0].SubDeviceID != 0xbb || got[1].SubVendorID != 0 {
		t.Errorf("got the cards %+v and %+v", got[0], got[1])
	}
}

// TestReadPCINames decodes the names of a device of Windows.
func TestReadPCINames(t *testing.T) {
	got, ok := readPCINames([]string{
		`PCI\VEN_8086&DEV_100E&SUBSYS_11001AF4&REV_03`, `PCI\VEN_8086&DEV_100E&CC_020001`, `PCI\VEN_8086&CC_0300`,
	}, 0x0102, 0x0003_0002)
	want := PCIDevice{
		Domain: 1, Bus: 2, Device: 3, Function: 2, VendorID: 0x8086, DeviceID: 0x100e, SubVendorID: 0x1af4, SubDeviceID: 0x1100,
		Class: 0x0200, ProgIf: 1, Revision: 3,
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %t, want %+v", got, ok, want)
	}
	for _, name := range []string{"", `PCI\`, `PCI\VEN_XYZW`, `PCI\VEN_12345`, `USB\VID_1234`} {
		if d, ok := readPCINames([]string{name}, 0, 0); ok {
			t.Errorf("%q: got the device %+v", name, d)
		}
	}
}

// TestReadUSBInfo decodes struct usb_device_info of the three BSD systems.
func TestReadUSBInfo(t *testing.T) {
	want := USBDevice{
		Bus: 1, Address: 5, VendorID: 0x1234, ProductID: 0x0007, Class: 9, Config: 1, Speed: "480", Ports: 4,
		Product: "Hub", Manufacturer: "Maker", Serial: "S1",
	}

	b := make([]byte, usbInfoSizeFreeBSD)
	put(native, b, 0, uint16(7))
	put(native, b, 2, uint16(0x1234))
	b[8], b[10], b[11], b[14], b[16], b[18], b[20], b[21] = 1, 5, 9, 1, 3, 4, 2, 3
	copy(b[40:], "Hub")
	copy(b[168:], "Maker")
	copy(b[296:], "S1")
	if d, at, ok := readUSBInfoFreeBSD(b); !ok || !reflect.DeepEqual(d, want) || at != (usbPlace{hub: 2, port: 3}) {
		t.Errorf("FreeBSD: got %+v at %+v, %t", d, at, ok)
	}
	if _, _, ok := readUSBInfoFreeBSD(b[1:]); ok {
		t.Error("FreeBSD: a short struct has a device")
	}

	want.Driver = "uhub,ukbd"
	b = make([]byte, usbInfoSizeNetBSD)
	b[0], b[1], b[1174], b[1177], b[1178] = 1, 5, 9, 1, 3
	copy(b[8:], "Hub")
	copy(b[392:], "Maker")
	copy(b[784:], "S1")
	put(native, b, 1168, uint16(7))
	put(native, b, 1170, uint16(0x1234))
	put(native, b, 1184, uint32(4))
	copy(b[1188:], "uhub3")
	copy(b[1204:], "ukbd0")
	copy(b[1252:], []byte{6, 200, 7, 200, 9})
	if d, ports, ok := readUSBInfoNetBSD(b); !ok || !reflect.DeepEqual(d, want) || !bytes.Equal(ports, []byte{6, 200, 7, 200}) {
		t.Errorf("NetBSD: got %+v with the ports %v, %t", d, ports, ok)
	}
	if _, _, ok := readUSBInfoNetBSD(b[1:]); ok {
		t.Error("NetBSD: a short struct has a device")
	}

	b = make([]byte, usbInfoSizeOpenBSD)
	b[0], b[1], b[270], b[273], b[274] = 1, 5, 9, 1, 3
	copy(b[2:], "Hub")
	copy(b[129:], "Maker")
	copy(b[412:], "S1")
	put(native, b, 264, uint16(7))
	put(native, b, 266, uint16(0x1234))
	put(native, b, 280, uint32(4))
	copy(b[284:], "uhub3")
	copy(b[300:], "ukbd0")
	if d, ok := readUSBInfoOpenBSD(b); !ok || !reflect.DeepEqual(d, want) {
		t.Errorf("OpenBSD: got %+v, %t", d, ok)
	}
	if _, ok := readUSBInfoOpenBSD(b[1:]); ok {
		t.Error("OpenBSD: a short struct has a device")
	}
}

// TestUSBPath follows the hubs up to the root hub.
func TestUSBPath(t *testing.T) {
	places := map[int]usbPlace{1: {}, 2: {1, 4}, 3: {2, 1}, 5: {6, 1}, 6: {5, 1}, 7: {99, 1}}
	for address, want := range map[int]string{1: "0", 2: "4", 3: "4.1", 5: "", 7: "", 8: ""} {
		if got := usbPath(places, address); got != want {
			t.Errorf("the device %d: got the path %q, want %q", address, got, want)
		}
	}
}

// TestReadUSBDescriptors asks a device for its descriptors.
func TestReadUSBDescriptors(t *testing.T) {
	head := append(make([]byte, 17), 3)
	conf := []byte{9, 2, 12, 0, 1, 1, 0, 0x80, 50, 3, 0xff, 7}
	got := readUSBDescriptors(func(kind, index, size int) []byte {
		switch {
		case kind == usbKindDevice:
			return head
		case index == 0:
			// The device sends more than hail asks for.
			return append(conf[:len(conf):len(conf)], 1, 2, 3)
		case index == 1:
			return conf[:9]
		}
		return nil
	})
	want := slices.Concat(head, conf, conf[:9])
	if !bytes.Equal(got, want) {
		t.Errorf("got % x, want % x", got, want)
	}
	if got := readUSBDescriptors(func(int, int, int) []byte { return head[:17] }); got != nil {
		t.Errorf("a short descriptor: got % x", got)
	}
}

// wireString returns s in UTF-16.
func wireString(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// TestReadUSBString decodes descriptors of strings.
func TestReadUSBString(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		want string
	}{
		{append([]byte{8, 3}, wireString("Añ😀")...), "Añ\ufffd"},
		{append([]byte{10, 3}, wireString("Añ😀")...), "Añ😀"},
		{append([]byte{200, 3}, wireString("ab\x00")...), "ab"},
		{append([]byte{8, 2}, wireString("abc")...), ""},
		{[]byte{0, 3, 'a', 0}, ""},
		{[]byte{5, 3, 'a', 0, 'b'}, "a"},
		{[]byte{4}, ""},
	} {
		if got := readUSBString(c.b); got != c.want {
			t.Errorf("% x: got %q, want %q", c.b, got, c.want)
		}
	}
	if got := readUSBName(append(wireString("xx\\HUB"), 0, 0, 'z', 0), 4); got != `\HUB` {
		t.Errorf("the name of a hub: got %q", got)
	}
	if got := readUSBName([]byte{1, 2}, 6); got != "" {
		t.Errorf("a name after the end: got %q", got)
	}
}

// TestReadUSBConnection decodes what Windows says about a port.
func TestReadUSBConnection(t *testing.T) {
	b := make([]byte, 35)
	le := binary.LittleEndian
	b[4], b[5], b[8] = 18, 1, 9
	put(le, b, 12, uint16(0x1234))
	put(le, b, 14, uint16(7))
	b[22], b[23], b[24] = 1, 2, 1
	put(le, b, 25, uint16(5))
	put(le, b, 31, uint32(1))
	want := USBDevice{Address: 5, VendorID: 0x1234, ProductID: 7, Class: 9, Config: 1, Speed: "480"}
	if d, hub, ok := readUSBConnection(b); !ok || !hub || !reflect.DeepEqual(d, want) {
		t.Errorf("got %+v, %t, %t, want %+v", d, hub, ok, want)
	}
	if _, _, ok := readUSBConnection(b[:34]); ok {
		t.Error("a short struct has a device")
	}
	b[31] = 0
	if _, _, ok := readUSBConnection(b); ok {
		t.Error("an empty port has a device")
	}
}

// TestReadIOKit decodes properties of the registry of macOS.
func TestReadIOKit(t *testing.T) {
	d, ok := readIOPCI(ioEntry{
		"reg": []byte{0, 0x1a, 2, 0, 9, 9, 9, 9, 9, 9}, "vendor-id": []byte{0x34, 0x12, 0, 0}, "device-id": []byte{7, 0, 0, 0},
		"class-code": []byte{0x30, 3, 0x0c, 0}, "revision-id": []byte{4}, "subsystem-id": "wrong",
	})
	want := PCIDevice{Bus: 2, Device: 3, Function: 2, VendorID: 0x1234, DeviceID: 7, Class: 0x0c03, ProgIf: 0x30, Revision: 4}
	if !ok || !reflect.DeepEqual(d, want) {
		t.Errorf("PCI: got %+v, %t, want %+v", d, ok, want)
	}
	if _, ok := readIOPCI(ioEntry{"reg": []byte{1}}); ok {
		t.Error("an entry without an address is a device")
	}
	u, ok := readIOUSB(ioEntry{
		"idVendor": int64(0x1234), "idProduct": int64(7), "USB Address": int64(5), "locationID": int64(0x14120000),
		"Device Speed": int64(2), "USB Product Name": "Mouse", "USB Vendor Name": int64(1),
	})
	wantUSB := USBDevice{Bus: 0x14, Address: 5, Path: "1.2", VendorID: 0x1234, ProductID: 7, Speed: "480", Product: "Mouse"}
	if !ok || !reflect.DeepEqual(u, wantUSB) {
		t.Errorf("USB: got %+v, %t, want %+v", u, ok, wantUSB)
	}
	if _, ok := readIOUSB(ioEntry{}); ok {
		t.Error("an entry without numbers is a device of USB")
	}
	all := withRootHubs([]USBDevice{u, u, {Bus: 3}})
	if len(all) != 5 || all[0].Path != "0" || all[3].Bus != 3 || all[3].Path != "0" {
		t.Errorf("the root hubs: got %+v", all)
	}
}

// TestReadSCSI decodes what Windows says about a disk.
func TestReadSCSI(t *testing.T) {
	d, ok := readSCSIAddress([]byte{8, 0, 0, 0, 1, 2, 3, 4})
	if !ok || d.Host != 1 || d.Channel != 2 || d.Target != 3 || d.LUN != 4 {
		t.Errorf("got the address %+v, %t", d, ok)
	}
	for _, b := range [][]byte{nil, {7, 0, 0, 0, 1, 2, 3, 4}, {8, 0, 0, 0, 1, 2, 3}} {
		if _, ok := readSCSIAddress(b); ok {
			t.Errorf("% x has an address", b)
		}
	}
	b := make([]byte, 40, 80)
	le := binary.LittleEndian
	b[8] = 5
	put(le, b, 12, uint32(40))
	put(le, b, 16, uint32(46))
	put(le, b, 20, uint32(52))
	put(le, b, 28, uint32(10))
	b = append(b, "VEND \x00MODEL\x001.0"...)
	d = readSCSIDescriptor(d, b)
	if d.Vendor != "VEND" || d.Model != "MODEL" || d.Revision != "1.0" || d.Type != 5 || d.Transport != "sas" {
		t.Errorf("got the device %+v", d)
	}
	put(le, b, 20, uint32(1<<31))
	if d := readSCSIDescriptor(SCSIDevice{}, b); d.Revision != "" {
		t.Errorf("a place after the end: got the revision %q", d.Revision)
	}
}

// FuzzDevices gives the readers of the devices of each system random bytes.
func FuzzDevices(f *testing.F) {
	f.Add(make([]byte, confSize))
	f.Add(make([]byte, usbInfoSizeNetBSD))
	f.Add(append([]byte{18, 1}, make([]byte, 64)...))
	f.Add([]byte(`PCI\VEN_8086&DEV_100E&SUBSYS_11001AF4&REV_03`))
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, size := range []int{confSize14, confSize} {
			if n := len(readConfs(b, size)); n > len(b)/size {
				t.Errorf("%d devices from %d bytes", n, len(b))
			}
		}
		_, _ = readPCINames([]string{string(b)}, 0, 0)
		_, _, _ = readUSBInfoFreeBSD(b)
		_, _, _ = readUSBInfoNetBSD(b)
		_, _ = readUSBInfoOpenBSD(b)
		_, _, _ = readUSBConnection(b)
		_ = readUSBString(b)
		_ = readUSBName(b, 4)
		_, _ = readIOPCI(ioEntry{"reg": b, "vendor-id": b, "class-code": b})
		_, _ = readIOUSB(ioEntry{"idVendor": b, "locationID": b, "Device Speed": b})
		_, _ = readSCSIAddress(b)
		_ = readSCSIDescriptor(SCSIDevice{}, b)
		all := readUSBDescriptors(func(_, index, size int) []byte { return b[min(index, len(b)):min(index+size, len(b))] })
		if len(all) > 18+255*65535 {
			t.Errorf("%d bytes of descriptors", len(all))
		}
		places := make(map[int]usbPlace)
		for i := 0; i+2 < len(b); i += 3 {
			places[int(b[i])] = usbPlace{int(b[i+1]), int(b[i+2])}
		}
		for address := range 256 {
			_ = usbPath(places, address)
		}
	})
}

// TestSystemDevices reads the devices of the system itself. A system without
// the part gives nil. An error is one of rights, or one that says that the
// system does not have the devices.
func TestSystemDevices(t *testing.T) {
	host := SystemHost()
	good := func(name string, err error) {
		t.Helper()
		if err != nil && !errors.Is(err, fs.ErrPermission) && !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", name, err)
		}
		if errors.Is(err, fs.ErrPermission) && os.Geteuid() == 0 && strings.HasSuffix(runtime.GOOS, "bsd") {
			t.Errorf("%s: root cannot read the devices: %v", name, err)
		}
		t.Logf("%s: the error %v", name, err)
	}
	has := map[string]bool{
		"PCI":  slices.Contains([]string{"darwin", "windows", "freebsd", "netbsd", "openbsd"}, runtime.GOOS),
		"SCSI": runtime.GOOS == "windows",
	}
	has["USB"] = has["PCI"]
	if (host.PCI != nil) != has["PCI"] || (host.USB != nil) != has["USB"] || (host.SCSI != nil) != has["SCSI"] {
		t.Errorf("%s has the parts PCI %t, USB %t and SCSI %t", runtime.GOOS, host.PCI != nil, host.USB != nil, host.SCSI != nil)
	}
	if host.PCI != nil {
		devs, err := host.PCI.PCIDevices()
		good("PCI", err)
		for _, d := range devs {
			t.Logf("%+v", d)
			if d.VendorID == 0 || d.VendorID == 0xffff || d.Device > 31 || d.Function > 7 {
				t.Errorf("the device %+v is wrong", d)
			}
			conf, err := host.PCI.PCIConfig(d, 256)
			if err == nil && len(conf) >= 4 && (binary.LittleEndian.Uint16(conf) != d.VendorID || binary.LittleEndian.Uint16(conf[2:]) != d.DeviceID) {
				t.Errorf("the configuration space % x is not that of %+v", conf[:4], d)
			}
		}
	}
	if host.USB != nil {
		devs, err := host.USB.USBDevices()
		good("USB", err)
		for _, d := range devs {
			t.Logf("%+v", d)
			if b := d.Descriptors; len(b) > 0 && (len(b) < 18 || b[1] != usbKindDevice) {
				t.Errorf("the device %+v has wrong descriptors", d)
			}
		}
	}
	if host.SCSI != nil {
		devs, err := host.SCSI.SCSIDevices()
		good("SCSI", err)
		for _, d := range devs {
			t.Logf("%+v", d)
		}
	}
}
