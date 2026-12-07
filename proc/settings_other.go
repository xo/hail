//go:build !(linux || (!tinygo && unix)) || wasip2

package proc

import "errors"

// checkSettings fails on the first setting of s, because the platform
// has none of them.
func checkSettings(s *Settings) error {
	if !s.changes() {
		return nil
	}
	setting := SettingRoot
	switch {
	case s.Nice != 0:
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
	case s.Privs != nil:
		setting = s.Privs.first()
	}
	return &AttrError{Setting: setting, Err: errors.ErrUnsupported}
}
