package proc

// This file holds the privileges that setpriv gives its program (D57),
// and passes them to the starter as arguments.

import (
	"fmt"
	"strconv"
	"strings"
)

// Privs holds the privileges of a process that setpriv gives its program.
// They are features of Linux. Elsewhere each one fails with an error that
// wraps [errors.ErrUnsupported]. The process sets them in the order of the
// fields, other than Groups, which comes after the IDs of [Settings].
type Privs struct {
	// LSM names the security module of Label: "selinux" or "apparmor".
	// Label is the label of the program, which the process writes to the
	// attribute exec of the module before the IDs change.
	LSM, Label string

	// SetRESUID sets the real and the effective user ID to RUID and EUID,
	// as setresuid(2) does. An ID of -1 keeps the ID. The process keeps
	// its capabilities across the change, so that the settings after it
	// still work.
	SetRESUID  bool
	RUID, EUID int
	// SetRESGID sets the real and the effective group ID to RGID and
	// EGID, as setresgid(2) does. An ID of -1 keeps the ID.
	SetRESGID  bool
	RGID, EGID int
	// SetGroups gives the process the supplementary groups Groups.
	SetGroups bool
	Groups    []int

	// SetSecurebits gives the process the secure bits Securebits, as
	// PR_SET_SECUREBITS takes them.
	SetSecurebits bool
	Securebits    int
	// SetBounding keeps in the bounding set only the capabilities of the
	// mask Bounding, where bit n is the capability n. It needs
	// CAP_SETPCAP.
	SetBounding bool
	Bounding    uint64
	// SetInheritable makes Inheritable the inheritable set.
	SetInheritable bool
	Inheritable    uint64
	// SetAmbient makes Ambient the ambient set, as far as the kernel
	// takes each capability. A capability that the kernel refuses is left
	// out without an error.
	SetAmbient bool
	Ambient    uint64

	// SetPdeathsig gives the process the signal Pdeathsig, or none when
	// it is 0, for when its parent ends. KeepPdeathsig keeps the signal
	// that the process has, which a change of the IDs clears.
	SetPdeathsig  bool
	Pdeathsig     int
	KeepPdeathsig bool
	// SetPtracer lets the process Ptracer trace the program, as
	// PR_SET_PTRACER does. -1 lets any process trace it, and 0 none.
	SetPtracer bool
	Ptracer    int
	// NoNewPrivs sets no_new_privs, so that execve grants no privilege.
	NoNewPrivs bool
}

// The privileges that can fail.
const (
	SettingLabel       Setting = "label"
	SettingAppArmor    Setting = "apparmor"
	SettingRESUID      Setting = "resuid"
	SettingCaps        Setting = "caps"
	SettingRESGID      Setting = "resgid"
	SettingSecurebits  Setting = "securebits"
	SettingBounding    Setting = "bounding"
	SettingInheritable Setting = "inheritable"
	SettingPdeathsig   Setting = "pdeathsig"
	SettingPtracer     Setting = "ptracer"
	SettingNoNewPrivs  Setting = "nnp"
)

// first returns the first privilege of p that is set, for a platform that
// has none of them.
func (p *Privs) first() Setting {
	switch {
	case p.Label != "":
		return SettingLabel
	case p.SetRESUID:
		return SettingRESUID
	case p.SetRESGID:
		return SettingRESGID
	case p.SetGroups:
		return SettingGroups
	case p.SetSecurebits:
		return SettingSecurebits
	case p.SetBounding:
		return SettingBounding
	case p.SetInheritable, p.SetAmbient:
		return SettingInheritable
	case p.SetPdeathsig || p.KeepPdeathsig:
		return SettingPdeathsig
	case p.SetPtracer:
		return SettingPtracer
	}
	return SettingNoNewPrivs
}

// args returns the arguments of a starter for p.
func (p *Privs) args() []string {
	var args []string
	if p.Label != "" {
		args = append(args, "label="+p.LSM+":"+p.Label)
	}
	if p.SetRESUID {
		args = append(args, fmt.Sprintf("resuid=%d:%d", p.RUID, p.EUID))
	}
	if p.SetRESGID {
		args = append(args, fmt.Sprintf("resgid=%d:%d", p.RGID, p.EGID))
	}
	if p.SetGroups {
		ids := make([]string, len(p.Groups))
		for i, g := range p.Groups {
			ids[i] = strconv.Itoa(g)
		}
		args = append(args, "pgroups="+strings.Join(ids, ","))
	}
	if p.SetSecurebits {
		args = append(args, "securebits="+strconv.Itoa(p.Securebits))
	}
	if p.SetBounding {
		args = append(args, "bounding="+strconv.FormatUint(p.Bounding, 16))
	}
	if p.SetInheritable {
		args = append(args, "inheritable="+strconv.FormatUint(p.Inheritable, 16))
	}
	if p.SetAmbient {
		args = append(args, "ambient="+strconv.FormatUint(p.Ambient, 16))
	}
	if p.SetPdeathsig {
		args = append(args, "pdeathsig="+strconv.Itoa(p.Pdeathsig))
	}
	if p.KeepPdeathsig {
		args = append(args, "keeppdeathsig")
	}
	if p.SetPtracer {
		args = append(args, "ptracer="+strconv.Itoa(p.Ptracer))
	}
	if p.NoNewPrivs {
		args = append(args, "nnp")
	}
	return args
}

// parsePriv reads the argument key=value of a starter into s.Privs. It
// returns false when key names no privilege.
func (s *Settings) parsePriv(key, value string) (bool, error) {
	bad := func() (bool, error) {
		return true, fmt.Errorf("starter: bad %s %q", key, value)
	}
	switch key {
	case "label", "resuid", "resgid", "pgroups", "securebits", "pdeathsig", "ptracer",
		"bounding", "inheritable", "ambient", "keeppdeathsig", "nnp":
	default:
		return false, nil
	}
	if s.Privs == nil {
		s.Privs = &Privs{}
	}
	p := s.Privs
	switch key {
	case "label":
		lsm, label, ok := strings.Cut(value, ":")
		if !ok || label == "" {
			return bad()
		}
		p.LSM, p.Label = lsm, label
	case "resuid", "resgid":
		a, b, ok := strings.Cut(value, ":")
		r, err1 := strconv.Atoi(a)
		e, err2 := strconv.Atoi(b)
		if !ok || err1 != nil || err2 != nil {
			return bad()
		}
		if key == "resuid" {
			p.SetRESUID, p.RUID, p.EUID = true, r, e
		} else {
			p.SetRESGID, p.RGID, p.EGID = true, r, e
		}
	case "pgroups":
		p.SetGroups, p.Groups = true, []int{}
		if value != "" {
			for _, v := range strings.Split(value, ",") {
				g, err := strconv.Atoi(v)
				if err != nil {
					return bad()
				}
				p.Groups = append(p.Groups, g)
			}
		}
	case "securebits", "pdeathsig", "ptracer":
		n, err := strconv.Atoi(value)
		if err != nil {
			return bad()
		}
		switch key {
		case "securebits":
			p.SetSecurebits, p.Securebits = true, n
		case "pdeathsig":
			p.SetPdeathsig, p.Pdeathsig = true, n
		default:
			p.SetPtracer, p.Ptracer = true, n
		}
	case "bounding", "inheritable", "ambient":
		n, err := strconv.ParseUint(value, 16, 64)
		if err != nil {
			return bad()
		}
		switch key {
		case "bounding":
			p.SetBounding, p.Bounding = true, n
		case "inheritable":
			p.SetInheritable, p.Inheritable = true, n
		default:
			p.SetAmbient, p.Ambient = true, n
		}
	case "keeppdeathsig":
		p.KeepPdeathsig = true
	case "nnp":
		p.NoNewPrivs = true
	}
	return true, nil
}
