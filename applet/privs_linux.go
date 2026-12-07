//go:build linux && !wasip2

package applet

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// Privs reads the privileges of the calling thread. Linux keeps them for
// each thread, and the threads of hail hold the same ones.
func (systemPrivs) Privs() (Privs, error) {
	var p Privs
	p.UID, p.EUID, p.SUID = unix.Getresuid()
	p.GID, p.EGID, p.SGID = unix.Getresgid()
	groups, err := unix.Getgroups()
	if err != nil {
		return p, err
	}
	p.Groups = groups
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil {
		return p, err
	}
	p.NoNewPrivs = nnp == 1
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&hdr, &data[0]); err != nil {
		return p, err
	}
	join := func(lo, hi uint32) uint64 {
		return uint64(lo) | uint64(hi)<<32
	}
	p.Effective = join(data[0].Effective, data[1].Effective)
	p.Permitted = join(data[0].Permitted, data[1].Permitted)
	p.Inheritable = join(data[0].Inheritable, data[1].Inheritable)
	for p.LastCap < 63 {
		if _, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(p.LastCap+1), 0, 0, 0); err != nil {
			break
		}
		p.LastCap++
	}
	for n := 0; n <= p.LastCap; n++ {
		if on, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(n), 0, 0, 0); err == nil && on == 1 {
			p.Bounding |= 1 << n
		}
		on, err := unix.PrctlRetInt(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_IS_SET, uintptr(n), 0, 0)
		switch {
		case err != nil:
			p.NoAmbient = true
		case on == 1:
			p.Ambient |= 1 << n
		}
	}
	bits, err := unix.PrctlRetInt(unix.PR_GET_SECUREBITS, 0, 0, 0, 0)
	if err != nil {
		return p, err
	}
	p.Securebits = bits
	var sig int32
	if err := unix.Prctl(unix.PR_GET_PDEATHSIG, uintptr(unsafe.Pointer(&sig)), 0, 0, 0); err != nil {
		return p, err
	}
	p.Pdeathsig = int(sig)
	return p, nil
}
