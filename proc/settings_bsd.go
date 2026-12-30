//go:build !linux && !tinygo && unix

package proc

import (
	"errors"
	"syscall"
)

// applySettings sets s on the process, which then calls execve. The
// niceness, the root directory and the IDs work as on Linux, and FreeBSD has
// one flag of the personality. The other settings are features of Linux, and
// fail. It returns the setting that
// failed and its error.
func applySettings(s *Settings) (Setting, error) {
	switch {
	case s.SetIOPrio:
		return SettingIOPrio, errors.ErrUnsupported
	case s.Sched != nil:
		return SettingSched, errors.ErrUnsupported
	case s.CPUs != nil:
		return SettingCPUs, errors.ErrUnsupported
	case s.SetOOMScore:
		return SettingOOMScore, errors.ErrUnsupported
	case s.Privs != nil:
		return s.Privs.first(), errors.ErrUnsupported
	}
	if s.SetPersonality {
		if err := setPersonality(s.Personality); err != nil {
			return SettingPersonality, err
		}
	}
	if s.Nice != 0 {
		prio, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0)
		if err != nil {
			return SettingNice, err
		}
		nice := min(max(prio+max(min(s.Nice, 40), -40), -20), 20)
		if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, nice); err != nil {
			return SettingNice, err
		}
	}
	return applyCommon(s)
}
