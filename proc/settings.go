package proc

// This file passes the settings of a wrapper (D57) to the starter as
// arguments, and reads them back in the starter.

import (
	"fmt"
	"strconv"
	"strings"
)

// settingCodes gives each setting that can fail a code for the pipe of
// errors of the starter: 'A' for the first, 'B' for the second, and so on.
var settingCodes = [...]Setting{
	SettingNice, SettingIOPrio, SettingSched, SettingCPUs, SettingPersonality,
	SettingRoot, SettingChdir, SettingGroups, SettingGID, SettingUID,
	SettingSetsid, SettingCtty,
	SettingLabel, SettingAppArmor, SettingRESUID, SettingCaps, SettingRESGID,
	SettingSecurebits, SettingBounding, SettingInheritable, SettingPdeathsig,
	SettingPtracer, SettingNoNewPrivs, SettingOOMScore,
}

// settingCode returns the code of the setting s on the pipe of errors.
func settingCode(s Setting) byte {
	for i, c := range settingCodes {
		if c == s {
			return byte('A' + i)
		}
	}
	return starterExec
}

// codeSetting returns the setting of the code b, and false when b names
// none.
func codeSetting(b byte) (Setting, bool) {
	if b < 'A' || int(b-'A') >= len(settingCodes) {
		return "", false
	}
	return settingCodes[b-'A'], true
}

// args returns the arguments of a starter for the settings s.
func (s *Settings) args() []string {
	var args []string
	if s.SetPersonality {
		args = append(args, "personality="+strconv.FormatUint(uint64(s.Personality), 10))
	}
	if s.Nice != 0 {
		args = append(args, "nice="+strconv.Itoa(s.Nice))
	}
	if s.SetIOPrio {
		args = append(args, "ioprio="+strconv.Itoa(s.IOPrio))
	}
	if p := s.Sched; p != nil {
		reset := 0
		if p.ResetOnFork {
			reset = 1
		}
		args = append(args, fmt.Sprintf("sched=%d:%d:%d:%d:%d:%d", p.Policy, p.Priority, reset, p.Runtime, p.Deadline, p.Period))
	}
	if s.CPUs != nil {
		words := make([]string, len(s.CPUs))
		for i, w := range s.CPUs {
			words[i] = strconv.FormatUint(w, 16)
		}
		args = append(args, "cpus="+strings.Join(words, ","))
	}
	if s.SetOOMScore {
		args = append(args, "oomscore="+strconv.Itoa(s.OOMScore))
	}
	if s.Root != "" {
		args = append(args, "root="+s.Root)
	}
	if s.KeepDir {
		args = append(args, "keepdir")
	}
	if s.SetGroups {
		ids := make([]string, len(s.Groups))
		for i, g := range s.Groups {
			ids[i] = strconv.Itoa(g)
		}
		args = append(args, "groups="+strings.Join(ids, ","))
	}
	if s.SetGID {
		args = append(args, "gid="+strconv.Itoa(s.GID))
	}
	if s.SetUID {
		args = append(args, "uid="+strconv.Itoa(s.UID))
	}
	if s.Search {
		args = append(args, "search")
	}
	if s.Privs != nil {
		args = append(args, s.Privs.args()...)
	}
	return args
}

// parseSetting reads the argument key=value of a starter into s. It
// returns false when key names no setting.
func (s *Settings) parseSetting(key, value string) (bool, error) {
	bad := func() (bool, error) {
		return true, fmt.Errorf("starter: bad %s %q", key, value)
	}
	switch key {
	case "personality":
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return bad()
		}
		s.SetPersonality, s.Personality = true, uint32(n)
	case "nice":
		n, err := strconv.Atoi(value)
		if err != nil {
			return bad()
		}
		s.Nice = n
	case "oomscore":
		n, err := strconv.Atoi(value)
		if err != nil {
			return bad()
		}
		s.SetOOMScore, s.OOMScore = true, n
	case "ioprio":
		n, err := strconv.Atoi(value)
		if err != nil {
			return bad()
		}
		s.SetIOPrio, s.IOPrio = true, n
	case "sched":
		f := strings.Split(value, ":")
		if len(f) != 6 {
			return bad()
		}
		var n [6]uint64
		for i, v := range f {
			x, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return bad()
			}
			n[i] = x
		}
		s.Sched = &Sched{
			Policy: int(n[0]), Priority: int(n[1]), ResetOnFork: n[2] != 0,
			Runtime: n[3], Deadline: n[4], Period: n[5],
		}
	case "cpus":
		s.CPUs = []uint64{}
		for _, v := range strings.Split(value, ",") {
			w, err := strconv.ParseUint(v, 16, 64)
			if err != nil {
				return bad()
			}
			s.CPUs = append(s.CPUs, w)
		}
	case "root":
		s.Root = value
	case "keepdir":
		s.KeepDir = true
	case "groups":
		s.SetGroups, s.Groups = true, []int{}
		if value != "" {
			for _, v := range strings.Split(value, ",") {
				g, err := strconv.Atoi(v)
				if err != nil {
					return bad()
				}
				s.Groups = append(s.Groups, g)
			}
		}
	case "gid", "uid":
		n, err := strconv.Atoi(value)
		if err != nil {
			return bad()
		}
		if key == "gid" {
			s.SetGID, s.GID = true, n
		} else {
			s.SetUID, s.UID = true, n
		}
	case "search":
		s.Search = true
	default:
		return s.parsePriv(key, value)
	}
	return true, nil
}
