package applet

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/vfs"
)

// systemUsers returns the part Users of the system.
func systemUsers() Users {
	return windowsUsers{}
}

// windowsUsers is the part Users of Windows. The numbers are those of Git
// Bash (users_sid.go), and the names are those of Windows without the domain.
type windowsUsers struct{}

// tokenAccounts holds what the token of the process says of its user.
type tokenAccounts struct {
	user, group *windows.SID
	groups      []*windows.SID
	// machine is the SID of the machine, and domain that of the domain of
	// the user, or the zero value for a user of the machine.
	machine, domain sidValue
	home            string
}

// ofProcess returns the accounts of the process. The token does not change
// while the process runs.
var ofProcess = sync.OnceValues(func() (*tokenAccounts, error) {
	token := windows.GetCurrentProcessToken()
	usr, err := token.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("reading the user of the process: %w", err)
	}
	a := new(tokenAccounts)
	if a.user, err = usr.User.Sid.Copy(); err != nil {
		return nil, fmt.Errorf("reading the user of the process: %w", err)
	}
	group, err := token.GetTokenPrimaryGroup()
	if err != nil {
		return nil, fmt.Errorf("reading the group of the process: %w", err)
	}
	if a.group, err = group.PrimaryGroup.Copy(); err != nil {
		return nil, fmt.Errorf("reading the group of the process: %w", err)
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return nil, fmt.Errorf("reading the groups of the process: %w", err)
	}
	for _, g := range groups.AllGroups() {
		// Git Bash leaves out a group that only denies, such as
		// Administrators without elevation, and Everyone.
		if g.Attributes&(windows.SE_GROUP_ENABLED|windows.SE_GROUP_INTEGRITY) == 0 || g.Sid.IsWellKnown(windows.WinWorldSid) {
			continue
		}
		sid, err := g.Sid.Copy()
		if err != nil {
			return nil, fmt.Errorf("reading the groups of the process: %w", err)
		}
		a.groups = append(a.groups, sid)
	}
	a.machine = machineSID()
	if v := sidOf(a.user); v.auth == 5 && len(v.subs) > 2 && v.subs[0] == 21 && !v.under(a.machine) {
		a.domain = sidValue{v.auth, v.subs[:len(v.subs)-1]}
	}
	// Git Bash takes the home folder from HOME, and then from the profile.
	a.home = os.Getenv("HOME")
	if a.home == "" {
		a.home, _ = token.GetUserProfileDirectory()
	}
	if a.home != "" {
		a.home = vfs.HostMSYS().Shell(a.home)
	}
	return a, nil
})

// machineSID returns the SID of the machine, or the zero value when Windows
// does not give it.
func machineSID() sidValue {
	name, err := windows.ComputerName()
	if err != nil {
		return sidValue{}
	}
	// The "\" asks for the machine, and not for a user of the same name.
	sid, _, _, err := windows.LookupSID("", name+`\`)
	if err != nil {
		if sid, _, _, err = windows.LookupSID("", name); err != nil {
			return sidValue{}
		}
	}
	return sidOf(sid)
}

// sidOf returns the numbers of sid.
func sidOf(sid *windows.SID) sidValue {
	var v sidValue
	for _, b := range sid.IdentifierAuthority().Value {
		v.auth = v.auth<<8 | uint64(b)
	}
	for i := range uint32(sid.SubAuthorityCount()) {
		v.subs = append(v.subs, sid.SubAuthority(i))
	}
	return v
}

// sid returns v in the form of Windows.
func (v sidValue) sid() (*windows.SID, error) {
	s := fmt.Sprintf("S-1-%d", v.auth)
	for _, n := range v.subs {
		s += fmt.Sprintf("-%d", n)
	}
	return windows.StringToSid(s)
}

// IDs returns the IDs of the process.
func (windowsUsers) IDs() (IDs, error) {
	a, err := ofProcess()
	if err != nil {
		return IDs{}, err
	}
	uid, gid := sidNumber(sidOf(a.user), a.machine), sidNumber(sidOf(a.group), a.machine)
	ids := IDs{UID: uid, EUID: uid, GID: gid, EGID: gid}
	for _, g := range a.groups {
		if id := sidNumber(sidOf(g), a.machine); id != noID {
			ids.Groups = append(ids.Groups, id)
		}
	}
	return ids, nil
}

// account is a user or a group of Windows.
type account struct {
	name string
	id   int
	sid  *windows.SID
}

// find returns the account with the name name, or with the number id when
// byID is true.
func (windowsUsers) find(name string, id int, byID bool) (account, *tokenAccounts, error) {
	a, err := ofProcess()
	if err != nil {
		return account{}, nil, err
	}
	missing := fmt.Errorf("account database: %w", ErrNotFound)
	if !byID {
		if name == "" {
			return account{}, nil, missing
		}
		sid, _, kind, err := windows.LookupSID("", name)
		if err != nil || !isAccount(kind) {
			return account{}, nil, missing
		}
		id = sidNumber(sidOf(sid), a.machine)
		if id == noID {
			return account{}, nil, missing
		}
		// Windows compares names without case. The account gives the name
		// as Windows holds it.
		if full, _, _, err := sid.LookupAccount(""); err == nil {
			name = full
		}
		return account{name, id, sid}, a, nil
	}
	if id == sidLogon {
		return account{"CurrentSession", id, nil}, a, nil
	}
	// The accounts of the process are known, so they come first.
	sids := append([]*windows.SID{a.user, a.group}, a.groups...)
	for _, v := range numberSIDs(id, a.machine, a.domain) {
		if sid, err := v.sid(); err == nil {
			sids = append(sids, sid)
		}
	}
	for _, sid := range sids {
		if sidNumber(sidOf(sid), a.machine) != id {
			continue
		}
		if name, _, kind, err := sid.LookupAccount(""); err == nil && isAccount(kind) {
			return account{name, id, sid}, a, nil
		}
	}
	return account{}, nil, missing
}

// isAccount reports whether the kind of a SID is one that a user or a group
// has, and not a domain, a computer or an account that is gone.
func isAccount(kind uint32) bool {
	switch kind {
	case windows.SidTypeUser, windows.SidTypeGroup, windows.SidTypeAlias, windows.SidTypeWellKnownGroup, windows.SidTypeLabel:
		return true
	}
	return false
}

// LookupUser finds a user of the machine or of its domain.
func (w windowsUsers) LookupUser(name string, uid int, byID bool) (User, error) {
	acc, a, err := w.find(name, uid, byID)
	if err != nil {
		return User{}, err
	}
	u := User{Name: acc.name, UID: acc.id, GID: acc.id}
	switch {
	case acc.sid != nil && acc.sid.Equals(a.user):
		u.GID, u.Home = sidNumber(sidOf(a.group), a.machine), a.home
	case acc.sid != nil && len(a.machine.subs) != 0 && sidOf(acc.sid).under(a.machine):
		// The group None holds the users of a machine.
		u.GID = sidMachine + 513
	}
	return u, nil
}

// LookupGroup finds a group. Users and groups share their numbers, and Git
// Bash takes a user as a group too.
func (w windowsUsers) LookupGroup(name string, gid int, byID bool) (Group, error) {
	acc, _, err := w.find(name, gid, byID)
	if err != nil {
		return Group{}, err
	}
	return Group{Name: acc.name, GID: acc.id}, nil
}

// UserGroups returns the groups of the user of the process, without the
// group gid. hail does not know the groups of another user.
func (w windowsUsers) UserGroups(name string, gid int) ([]Group, error) {
	acc, a, err := w.find(name, 0, false)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil || acc.sid == nil || !acc.sid.Equals(a.user) {
		return nil, err
	}
	ids, err := w.IDs()
	if err != nil {
		return nil, err
	}
	var groups []Group
	for _, id := range ids.Groups {
		if id == gid {
			continue
		}
		if g, err := w.LookupGroup("", id, true); err == nil {
			groups = append(groups, g)
		}
	}
	return groups, nil
}

// LoginName returns the user of the process.
func (w windowsUsers) LoginName() (string, error) {
	ids, err := w.IDs()
	if err != nil {
		return "", err
	}
	u, err := w.LookupUser("", ids.UID, true)
	if err != nil {
		return "", err
	}
	return cmp.Or(u.Name, os.Getenv("USERNAME")), nil
}

// processUID returns the number of the user of the process pid, or noID when
// Windows does not let hail read it.
func processUID(pid int) int {
	a, err := ofProcess()
	if err != nil {
		return noID
	}
	h, err := openProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if err != nil {
		return noID
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return noID
	}
	defer token.Close()
	usr, err := token.GetTokenUser()
	if err != nil {
		return noID
	}
	return sidNumber(sidOf(usr.User.Sid), a.machine)
}
