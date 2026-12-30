//go:build linux && !wasip2

package proc

import (
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The values of the kernel that the settings need.
const (
	ioprioWhoProcess   = 1
	schedDeadline      = 6
	schedResetOnFork   = 0x40000000
	schedFlagResetFork = 1
)

// applySettings sets s on the calling thread of the process, which then
// calls execve. It returns the setting that failed and its error.
func applySettings(s *Settings) (Setting, error) {
	if s.SetPersonality {
		if _, _, e := unix.RawSyscall(unix.SYS_PERSONALITY, uintptr(s.Personality), 0, 0); e != 0 {
			return SettingPersonality, e
		}
	}
	if s.Nice != 0 {
		// The system call gives 20 less the niceness, from 1 to 40.
		prio, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
		if err != nil {
			return SettingNice, err
		}
		nice := min(max(20-prio+max(min(s.Nice, 40), -40), -20), 19)
		if err := unix.Setpriority(unix.PRIO_PROCESS, 0, nice); err != nil {
			return SettingNice, err
		}
	}
	if s.SetIOPrio {
		if _, _, e := unix.RawSyscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, 0, uintptr(s.IOPrio)); e != 0 {
			return SettingIOPrio, e
		}
	}
	if p := s.Sched; p != nil {
		if err := setSched(p); err != nil {
			return SettingSched, err
		}
	}
	if s.CPUs != nil {
		var set unix.CPUSet
		for i, w := range s.CPUs {
			for b := range 64 {
				if w&(1<<b) == 0 {
					continue
				}
				cpu := i*64 + b
				if cpu >= len(set)*64 {
					return SettingCPUs, syscall.EINVAL
				}
				set.Set(cpu)
			}
		}
		if err := unix.SchedSetaffinity(0, &set); err != nil {
			return SettingCPUs, err
		}
	}
	if s.SetOOMScore {
		// The file of the process comes before a new root and a new user.
		if err := setOOMScore(s.OOMScore); err != nil {
			return SettingOOMScore, err
		}
	}
	return applyPrivs(s.Privs, func() (Setting, error) {
		return applyCommon(s)
	})
}

// setOOMScore writes the adjustment n for the process.
func setOOMScore(n int) error {
	fd, err := unix.Open("/proc/self/oom_score_adj", unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	_, err = unix.Write(fd, []byte(strconv.Itoa(n)))
	if e := unix.Close(fd); err == nil {
		err = e
	}
	return err
}

// setSched sets the scheduling policy p. A policy other than
// SCHED_DEADLINE goes through sched_setscheduler, which keeps the
// niceness.
func setSched(p *Sched) error {
	if p.Policy == schedDeadline {
		attr := unix.SchedAttr{
			Size:     unix.SizeofSchedAttr,
			Policy:   uint32(p.Policy),
			Priority: uint32(p.Priority),
			Runtime:  p.Runtime,
			Deadline: p.Deadline,
			Period:   p.Period,
		}
		if p.ResetOnFork {
			attr.Flags = schedFlagResetFork
		}
		return unix.SchedSetAttr(0, &attr, 0)
	}
	policy := p.Policy
	if p.ResetOnFork {
		policy |= schedResetOnFork
	}
	param := int32(p.Priority)
	if _, _, e := unix.RawSyscall(unix.SYS_SCHED_SETSCHEDULER, 0, uintptr(policy), uintptr(unsafe.Pointer(&param))); e != 0 {
		return e
	}
	return nil
}
