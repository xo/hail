//go:build !(linux || (!tinygo && unix)) || wasip2

package proc

import (
	"errors"
	"runtime"
)

// hasNice reports whether start gives the child the niceness of Settings, as
// a priority class of Windows.
const hasNice = runtime.GOOS == "windows" && runtime.Compiler != "tinygo"

// checkSettings fails on the first setting of s that the platform lacks:
// Windows has a niceness, and no platform has another setting.
func checkSettings(s *Settings) error {
	rest := *s
	if hasNice {
		rest.Nice = 0
	}
	if !rest.changes() {
		return nil
	}
	setting := SettingRoot
	switch {
	case rest.Nice != 0:
		setting = SettingNice
	case s.SetIOPrio:
		setting = SettingIOPrio
	case s.Sched != nil:
		setting = SettingSched
	case s.CPUs != nil:
		setting = SettingCPUs
	case s.SetPersonality:
		setting = SettingPersonality
	case s.SetGroups:
		setting = SettingGroups
	case s.SetGID:
		setting = SettingGID
	case s.SetUID:
		setting = SettingUID
	case s.SetOOMScore:
		setting = SettingOOMScore
	case s.Privs != nil:
		setting = s.Privs.first()
	}
	return &AttrError{Setting: setting, Err: errors.ErrUnsupported}
}
