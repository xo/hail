package applet

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// ifMediaReq is struct ifmediareq of macOS. The kernel packs it to 4
// bytes, so the pointer ifm_ulist is two words of 32 bits here.
type ifMediaReq struct {
	name                                 [unix.IFNAMSIZ]byte
	current, mask, status, active, count int32
	ulist                                [2]uint32
}

// The bits of the status of a medium.
const (
	ifmAvalid = 0x1
	ifmActive = 0x2
)

// readMedia reads the state of the carrier of l from its medium, which
// ifconfig prints as its status. A link without a medium, such as lo0 or
// a tunnel, keeps the state unknown.
func readMedia(l *rtLink) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	var req ifMediaReq
	copy(req.name[:len(req.name)-1], l.name)
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.SIOCGIFMEDIA, uintptr(unsafe.Pointer(&req)))
	if errno != 0 || req.status&ifmAvalid == 0 {
		return
	}
	l.state = rtStateDown
	if req.status&ifmActive != 0 {
		l.state = rtStateUp
	}
}
