package applet

// Windows names a user or a group with a SID, such as S-1-5-32-544, and not
// with a number. This file gives each SID the number that Cygwin and Git Bash
// give it, so that the files and the scripts of both agree. The rules are in
// the User's Guide of Cygwin, under "Mapping Windows accounts to POSIX
// accounts". The file builds on every system, so that its tests run on Linux.

// The parts of the space of numbers.
const (
	// sidMachine is added to the last number of an account of the machine.
	sidMachine = 0x30000
	// sidDomain is added to the last number of an account of a domain. hail
	// gives every domain the numbers of the primary one.
	sidDomain = 0x100000
	// sidLabel is added to the number of a mandatory label.
	sidLabel = 0x60000
	// sidOther is the base of the SIDs of the other authorities.
	sidOther = 0x10000
	// sidLocalSystem is the number of the account SYSTEM.
	sidLocalSystem = 18
	// sidLogon is the number of the SID of a logon session.
	sidLogon = 0xfff
	// sidCloud is the number of an account of Microsoft Entra ID.
	sidCloud = 0x1000
)

// sidValue is a SID: the number of its authority, and the numbers after it.
type sidValue struct {
	auth uint64
	subs []uint32
}

// under reports whether s is an account of the domain or the machine d.
func (s sidValue) under(d sidValue) bool {
	if s.auth != d.auth || len(d.subs) == 0 || len(s.subs) != len(d.subs)+1 {
		return false
	}
	for i, v := range d.subs {
		if s.subs[i] != v {
			return false
		}
	}
	return true
}

// child returns the account of the domain or the machine s with the number
// rid.
func (s sidValue) child(rid int) sidValue {
	return sidValue{s.auth, append(append([]uint32(nil), s.subs...), uint32(rid))}
}

// sidNumber returns the number of the SID s, or noID for one that has none.
// machine is the SID of the machine.
func sidNumber(s, machine sidValue) int {
	n := len(s.subs)
	if n == 0 {
		return noID
	}
	last := int(s.subs[n-1])
	switch s.auth {
	case 5: // NT AUTHORITY
		switch first := s.subs[0]; {
		case n == 1:
			return last
		case first == 5 && n == 3:
			return sidLogon
		case first == 21 && s.under(machine):
			return sidMachine + last
		case first == 21:
			return sidDomain + last
		case first == 32 && n == 2:
			return last
		case n == 2:
			return 0x1000*int(first) + last
		}
		return noID
	case 12:
		return sidCloud
	case 16:
		return sidLabel + last
	}
	if n == 1 && s.auth < 0x100 && last < 0x100 {
		return sidOther + 0x100*int(s.auth) + last
	}
	return noID
}

// numberSIDs returns the SIDs that can have the number id, the likely one
// first. domain is the SID of the primary domain, or the zero value.
func numberSIDs(id int, machine, domain sidValue) []sidValue {
	switch {
	case id < 0:
		return nil
	case id < 0x200:
		return []sidValue{{5, []uint32{uint32(id)}}}
	case id < 0x400:
		return []sidValue{{5, []uint32{32, uint32(id)}}}
	case id >= sidDomain:
		if len(domain.subs) == 0 {
			return nil
		}
		return []sidValue{domain.child(id - sidDomain)}
	case id >= sidLabel && id < sidLabel+0x10000:
		return []sidValue{{16, []uint32{uint32(id - sidLabel)}}}
	case id >= sidOther && id < sidOther+0x10000:
		return []sidValue{{uint64(id-sidOther) / 0x100, []uint32{uint32(id-sidOther) % 0x100}}}
	case id < 0x2000:
		return nil
	}
	var out []sidValue
	if id >= sidMachine && len(machine.subs) != 0 {
		out = append(out, machine.child(id-sidMachine))
	}
	return append(out, sidValue{5, []uint32{uint32(id / 0x1000), uint32(id % 0x1000)}})
}
