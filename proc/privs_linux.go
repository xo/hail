//go:build linux && !wasip2

package proc

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// capSetPCAP is the capability CAP_SETPCAP, which a change of the
// bounding set needs.
const capSetPCAP = 8

// applyPrivs sets the privileges p on the calling thread, which then calls
// execve. Linux keeps the credentials for each thread, and execve gives
// the program those of the thread that calls it. ids sets the root
// directory and the IDs of [Settings], after the IDs of p and before the
// groups of p. It returns the setting that failed and its error.
func applyPrivs(p *Privs, ids func() (Setting, error)) (Setting, error) {
	if p == nil {
		return ids()
	}
	if p.Label != "" {
		if s, err := writeLabel(p.LSM, p.Label); err != nil {
			return s, err
		}
	}
	pdeathsig := p.Pdeathsig
	if p.KeepPdeathsig {
		var sig int32
		if err := unix.Prctl(unix.PR_GET_PDEATHSIG, uintptr(unsafe.Pointer(&sig)), 0, 0, 0); err != nil {
			return SettingPdeathsig, err
		}
		pdeathsig = int(sig)
	}
	if p.SetRESUID {
		// The thread keeps its permitted capabilities when it leaves
		// the user ID 0, and then makes them effective again.
		if err := unix.Prctl(unix.PR_SET_KEEPCAPS, 1, 0, 0, 0); err != nil {
			return SettingRESUID, err
		}
		if err := rawIDs(sysSetresuid, p.RUID, p.EUID, -1); err != nil {
			return SettingRESUID, err
		}
		var c caps
		if err := c.get(); err != nil {
			return SettingCaps, err
		}
		c.data[0].Effective, c.data[1].Effective = c.data[0].Permitted, c.data[1].Permitted
		if err := c.set(); err != nil {
			return SettingCaps, err
		}
	}
	if p.SetRESGID {
		if err := rawIDs(sysSetresgid, p.RGID, p.EGID, -1); err != nil {
			return SettingRESGID, err
		}
	}
	if s, err := ids(); err != nil {
		return s, err
	}
	if p.SetGroups {
		if err := unix.Setgroups(p.Groups); err != nil {
			return SettingGroups, err
		}
	}
	if p.SetSecurebits {
		if err := unix.Prctl(unix.PR_SET_SECUREBITS, uintptr(p.Securebits), 0, 0, 0); err != nil {
			return SettingSecurebits, err
		}
	}
	last := lastCap()
	if p.SetBounding {
		if err := setBounding(p.Bounding, last); err != nil {
			return SettingBounding, err
		}
	}
	if p.SetInheritable {
		var c caps
		err := c.get()
		if err == nil {
			c.data[0].Inheritable, c.data[1].Inheritable = uint32(p.Inheritable), uint32(p.Inheritable>>32)
			err = c.set()
		}
		if err != nil {
			return SettingInheritable, err
		}
	}
	if p.SetAmbient {
		for n := 0; n <= last; n++ {
			want := p.Ambient&(1<<n) != 0
			on, err := unix.PrctlRetInt(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_IS_SET, uintptr(n), 0, 0)
			if err != nil || want == (on == 1) {
				continue
			}
			op := uintptr(unix.PR_CAP_AMBIENT_LOWER)
			if want {
				op = unix.PR_CAP_AMBIENT_RAISE
			}
			// The kernel raises only a capability that is permitted
			// and inheritable. The others stay out, as setpriv leaves
			// them.
			_ = unix.Prctl(unix.PR_CAP_AMBIENT, op, uintptr(n), 0, 0)
		}
	}
	if p.SetPdeathsig || p.KeepPdeathsig {
		if err := unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(pdeathsig), 0, 0, 0); err != nil {
			return SettingPdeathsig, err
		}
	}
	if p.SetPtracer {
		if err := unix.Prctl(unix.PR_SET_PTRACER, uintptr(p.Ptracer), 0, 0, 0); err != nil {
			return SettingPtracer, err
		}
	}
	if p.NoNewPrivs {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return SettingNoNewPrivs, err
		}
	}
	return "", nil
}

// writeLabel writes the label of the program to the attribute exec of the
// security module lsm, for the calling thread.
func writeLabel(lsm, label string) (Setting, error) {
	if lsm == "apparmor" {
		err := writeAttr("/proc/thread-self/attr/apparmor/exec", "exec "+label)
		if !errors.Is(err, syscall.ENOENT) {
			return SettingAppArmor, err
		}
		label = "exec " + label
	}
	return SettingLabel, writeAttr("/proc/thread-self/attr/exec", label)
}

// writeAttr writes data to the file of /proc at path. A starter writes it
// with system calls, before it calls execve.
func writeAttr(path, data string) error {
	fd, err := unix.Open(path, unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	_, err = unix.Write(fd, []byte(data))
	if cerr := unix.Close(fd); err == nil {
		err = cerr
	}
	return err
}

// rawIDs calls the system call trap with three IDs on the calling thread
// only. The package syscall sets an ID on every thread, and the threads
// that kept no capabilities would then give results that differ.
func rawIDs(trap uintptr, a, b, c int) error {
	if _, _, e := unix.RawSyscall(trap, uintptr(a), uintptr(b), uintptr(c)); e != 0 {
		return e
	}
	return nil
}

// caps holds the capability sets of the calling thread, as capget(2)
// gives them in version 3: the first 32 capabilities in data[0], and the
// next 32 in data[1].
type caps struct {
	hdr  unix.CapUserHeader
	data [2]unix.CapUserData
}

// get reads the sets of the calling thread.
func (c *caps) get() error {
	c.hdr = unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	return unix.Capget(&c.hdr, &c.data[0])
}

// set writes the sets of the calling thread.
func (c *caps) set() error {
	c.hdr = unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	return unix.Capset(&c.hdr, &c.data[0])
}

// lastCap returns the highest capability that the kernel knows: the last
// one that PR_CAPBSET_READ takes.
func lastCap() int {
	n := 0
	for n < 63 {
		if _, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(n+1), 0, 0, 0); err != nil {
			break
		}
		n++
	}
	return n
}

// setBounding drops from the bounding set each capability up to last that
// is not in the mask keep. Without CAP_SETPCAP it fails with EPERM, even
// when it drops nothing, as setpriv fails.
func setBounding(keep uint64, last int) error {
	var c caps
	if err := c.get(); err != nil {
		return err
	}
	if c.data[0].Effective&(1<<capSetPCAP) == 0 {
		return syscall.EPERM
	}
	for n := 0; n <= last; n++ {
		if keep&(1<<n) != 0 {
			continue
		}
		on, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(n), 0, 0, 0)
		if err != nil || on == 0 {
			continue
		}
		if err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(n), 0, 0, 0); err != nil {
			return err
		}
	}
	return nil
}
