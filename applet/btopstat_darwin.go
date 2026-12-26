package applet

import (
	"fmt"
	"unsafe"
)

//go:cgo_import_dynamic libc_host_processor_info host_processor_info "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_mach_task_self mach_task_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_vm_deallocate vm_deallocate "/usr/lib/libSystem.B.dylib"

// The addresses of the trampolines in btopstat_darwin.s.
var (
	libc_host_processor_info_trampoline_addr uintptr
	libc_mach_task_self_trampoline_addr      uintptr
	libc_vm_deallocate_trampoline_addr       uintptr
)

// processorCPULoad is PROCESSOR_CPU_LOAD_INFO of <mach/processor_info.h>.
const processorCPULoad = 2

// darwinCores returns the times of each processor, or nil when the call
// fails.
func darwinCores() []cpuTimes {
	var cpus, count uint32
	// The kernel gives the array in memory of its own, which the caller
	// frees. A pointer to it stays an unsafe.Pointer all the way.
	var info unsafe.Pointer
	r, _, _ := syscall_syscall6(libc_host_processor_info_trampoline_addr, hostPort(), processorCPULoad,
		uintptr(unsafe.Pointer(&cpus)), uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&count)), 0)
	if int32(r) != 0 || info == nil {
		return nil
	}
	// The array holds count numbers of 32 bits.
	size := uintptr(count) * 4
	b := make([]byte, size)
	copy(b, unsafe.Slice((*byte)(info), size))
	self, _, _ := syscall_syscall6(libc_mach_task_self_trampoline_addr, 0, 0, 0, 0, 0, 0)
	_, _, _ = syscall_syscall6(libc_vm_deallocate_trampoline_addr, uintptr(uint32(self)), uintptr(info), size, 0, 0, 0)
	return decodeCoreLoads(b)
}

// Disks fails. macOS gives the counters of a disk only through the
// framework IOKit, whose calls need the objects of Core Foundation.
func (systemCounters) Disks() ([]DiskCounter, error) {
	return nil, fmt.Errorf("counters of the disks: %w", unsupported)
}

// Machine returns the name and the speed of the processors. A processor of
// Apple gives no speed.
func (systemCounters) Machine() (Machine, error) {
	return Machine{
		CPU: sysctlText("machdep.cpu.brand_string"),
		MHz: oneSpeed(float64(sysctlNumber("hw.cpufrequency")) / 1e6),
	}, nil
}
