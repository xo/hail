package applet

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS tells about its devices only through the framework IOKit, whose
// values are those of CoreFoundation. hail opens both when an applet asks,
// so that no other command pays for them.

//go:cgo_import_dynamic libc_dlopen dlopen "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"

// The addresses of the trampolines in iokit_darwin.s.
var (
	libc_dlopen_trampoline_addr uintptr
	libc_dlsym_trampoline_addr  uintptr
)

// The numbers of <CoreFoundation/CFString.h> and <CoreFoundation/CFNumber.h>.
const (
	cfUTF8  = 0x08000100 // kCFStringEncodingUTF8
	cfInt64 = 4          // kCFNumberSInt64Type
)

// The bounds of what the registry gives.
const (
	maxIOEntries = 1 << 14
	maxIOText    = 1 << 10
	maxIOData    = 1 << 16
)

// ioKit holds the functions of the two frameworks by their names.
type ioKit map[string]uintptr

// openIOKit opens the frameworks and finds the functions.
func openIOKit() (ioKit, error) {
	k := make(ioKit)
	for _, f := range []struct {
		path  string
		names []string
	}{
		{"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", []string{
			"CFRelease", "CFGetTypeID", "CFStringGetTypeID", "CFNumberGetTypeID", "CFDataGetTypeID", "CFStringCreateWithCString",
			"CFStringGetCString", "CFNumberGetValue", "CFDataGetLength", "CFDataGetBytes",
		}},
		{"/System/Library/Frameworks/IOKit.framework/IOKit", []string{
			"IOServiceMatching", "IOServiceGetMatchingServices", "IOIteratorNext", "IOObjectRelease", "IORegistryEntryCreateCFProperty",
		}},
	} {
		path, err := unix.BytePtrFromString(f.path)
		if err != nil {
			return nil, err
		}
		const lazy = 1 // RTLD_LAZY
		lib, _, _ := syscall_syscall6(libc_dlopen_trampoline_addr, uintptr(unsafe.Pointer(path)), lazy, 0, 0, 0, 0)
		if lib == 0 {
			return nil, fmt.Errorf("%s: %w", f.path, errors.ErrUnsupported)
		}
		for _, name := range f.names {
			p, err := unix.BytePtrFromString(name)
			if err != nil {
				return nil, err
			}
			fn, _, _ := syscall_syscall6(libc_dlsym_trampoline_addr, lib, uintptr(unsafe.Pointer(p)), 0, 0, 0, 0)
			if fn == 0 {
				return nil, fmt.Errorf("%s: %w", name, errors.ErrUnsupported)
			}
			k[name] = fn
		}
	}
	return k, nil
}

// entries returns the properties keys of each entry of the class class.
func (k ioKit) entries(class string, keys []string) ([]ioEntry, error) {
	p, err := unix.BytePtrFromString(class)
	if err != nil {
		return nil, err
	}
	match, _, _ := syscall_syscall6(k["IOServiceMatching"], uintptr(unsafe.Pointer(p)), 0, 0, 0, 0, 0)
	if match == 0 {
		return nil, fmt.Errorf("IOKit: %s: %w", class, errors.ErrUnsupported)
	}
	// The call takes match over, so that it needs no release here.
	var iter uint32
	r, _, _ := syscall_syscall6(k["IOServiceGetMatchingServices"], 0, match, uintptr(unsafe.Pointer(&iter)), 0, 0, 0)
	if uint32(r) != 0 {
		return nil, fmt.Errorf("IOKit: %s: error %#x", class, uint32(r))
	}
	defer k.free(iter)
	names := make(map[string]uintptr)
	defer func() {
		for _, ref := range names {
			k.release(ref)
		}
	}()
	for _, key := range keys {
		if ref := k.string(key); ref != 0 {
			names[key] = ref
		}
	}
	var all []ioEntry
	for range maxIOEntries {
		r, _, _ := syscall_syscall6(k["IOIteratorNext"], uintptr(iter), 0, 0, 0, 0, 0)
		if uint32(r) == 0 {
			break
		}
		e := make(ioEntry)
		for key, ref := range names {
			v, _, _ := syscall_syscall6(k["IORegistryEntryCreateCFProperty"], uintptr(uint32(r)), ref, 0, 0, 0, 0)
			if v == 0 {
				continue
			}
			if val := k.value(v); val != nil {
				e[key] = val
			}
			k.release(v)
		}
		k.free(uint32(r))
		all = append(all, e)
	}
	return all, nil
}

// free gives back an object of IOKit.
func (k ioKit) free(obj uint32) {
	_, _, _ = syscall_syscall6(k["IOObjectRelease"], uintptr(obj), 0, 0, 0, 0, 0)
}

// release gives back a value of CoreFoundation.
func (k ioKit) release(ref uintptr) {
	_, _, _ = syscall_syscall6(k["CFRelease"], ref, 0, 0, 0, 0, 0)
}

// string returns a string of CoreFoundation, or 0.
func (k ioKit) string(s string) uintptr {
	p, err := unix.BytePtrFromString(s)
	if err != nil {
		return 0
	}
	ref, _, _ := syscall_syscall6(k["CFStringCreateWithCString"], 0, uintptr(unsafe.Pointer(p)), cfUTF8, 0, 0, 0)
	return ref
}

// value returns the value ref as a string, an int64 or a []byte, and nil for
// one of another kind.
func (k ioKit) value(ref uintptr) any {
	// A function without an argument ignores the one that it gets.
	ask := func(name string) uintptr {
		r, _, _ := syscall_syscall6(k[name], ref, 0, 0, 0, 0, 0)
		return r
	}
	switch ask("CFGetTypeID") {
	case ask("CFStringGetTypeID"):
		b := make([]byte, maxIOText)
		r, _, _ := syscall_syscall6(k["CFStringGetCString"], ref, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), cfUTF8, 0, 0)
		if uint8(r) == 0 {
			return nil
		}
		return cString(b)
	case ask("CFNumberGetTypeID"):
		var n int64
		r, _, _ := syscall_syscall6(k["CFNumberGetValue"], ref, cfInt64, uintptr(unsafe.Pointer(&n)), 0, 0, 0)
		if uint8(r) == 0 {
			return nil
		}
		return n
	case ask("CFDataGetTypeID"):
		n := int(ask("CFDataGetLength"))
		if n <= 0 || n > maxIOData {
			return nil
		}
		b := make([]byte, n)
		// CFRange is two numbers, which the call takes as two arguments.
		_, _, _ = syscall_syscall6(k["CFDataGetBytes"], ref, 0, uintptr(n), uintptr(unsafe.Pointer(&b[0])), 0, 0)
		return b
	}
	return nil
}

// ioEntries opens IOKit and returns the entries of the class class.
func ioEntries(class string, keys []string) ([]ioEntry, error) {
	k, err := openIOKit()
	if err != nil {
		return nil, err
	}
	return k.entries(class, keys)
}

// systemPCI reads the registry of IOKit.
type systemPCI struct{}

// hostPCI returns the devices of PCI of the system.
func hostPCI() PCIBus {
	return systemPCI{}
}

// PCIMethod returns the name that pciutils gives to this way.
func (systemPCI) PCIMethod() string {
	return "darwin"
}

// PCIDevices returns the devices of the registry, with their numbers.
func (systemPCI) PCIDevices() ([]PCIDevice, error) {
	entries, err := ioEntries("IOPCIDevice", ioPCIKeys)
	if err != nil {
		return nil, err
	}
	var devs []PCIDevice
	for _, e := range entries {
		if d, ok := readIOPCI(e); ok {
			devs = append(devs, d)
		}
	}
	return devs, nil
}

// PCIConfig fails, because macOS gives the configuration space to drivers
// only.
func (systemPCI) PCIConfig(PCIDevice, int) ([]byte, error) {
	return nil, fmt.Errorf("the configuration space: %w", errors.ErrUnsupported)
}

// systemUSB reads the registry of IOKit.
type systemUSB struct{}

// hostUSB returns the devices of USB of the system.
func hostUSB() USBBus {
	return systemUSB{}
}

// USBDevices returns the devices of the registry. The registry has no
// descriptors.
func (systemUSB) USBDevices() ([]USBDevice, error) {
	entries, err := ioEntries("IOUSBHostDevice", ioUSBKeys)
	if err != nil {
		return nil, err
	}
	var devs []USBDevice
	for _, e := range entries {
		if d, ok := readIOUSB(e); ok {
			devs = append(devs, d)
		}
	}
	return withRootHubs(devs), nil
}
