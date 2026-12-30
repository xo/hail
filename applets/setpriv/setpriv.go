// Package setpriv is the applet setpriv, which follows setpriv of
// util-linux (D47, D51). It runs a program with other user and group IDs,
// supplementary groups, capability sets, secure bits, a parent death
// signal, no_new_privs or a security label. With -d it prints the
// privileges of the process. In a whole process, it sets them on its own
// process and the program replaces it, as D57 says. In the shell, the
// starter sets them (D6).
//
// setpriv reads the lists of capabilities after it changes the IDs. The
// applet reads them before it runs the program, so that a bad list fails
// before a change of an ID that would also fail.
package setpriv

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/caps"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/ox"
)

// Setpriv is the applet setpriv.
var Setpriv = &applet.Command{Name: "setpriv", Run: run}

// The statuses of setpriv.
const (
	statusUsage = 1
	statusPriv  = 127
)

// The secure bits, as PR_SET_SECUREBITS takes them.
const (
	bitKeepCaps = 1 << 4
	bitsKnown   = 0x3f
)

// securebitNames holds the names of the secure bits, by bit.
var securebitNames = [...]string{
	"noroot", "noroot_locked", "no_setuid_fixup", "no_setuid_fixup_locked",
	"keep_caps", "keep_caps_locked",
}

// errOutOfRange is the text of ERANGE, which setpriv adds to a number
// that is too large.
const errOutOfRange = "Numerical result out of range"

// options holds what the flags of setpriv ask for.
type options struct {
	dump     int
	listCaps int
	// given counts the flags other than -d.
	given int

	nnp bool

	ruid, euid, rgid, egid       int
	hasRUID, hasEUID             bool
	hasRGID, hasEGID             bool
	groupsOpt                    string
	groups                       []int
	clearGroups, keepGroups      bool
	initGroups                   bool
	inh, ambient, bounding       string
	hasInh, hasAmbient, hasBound bool

	securebits    int
	hasSecurebits bool
	pdeathsig     int
	hasPdeathsig  bool
	keepPdeathsig bool
	ptracer       int
	hasPtracer    bool

	selinux, apparmor string
	resetEnv          bool
	unsupported       string
}

// run runs setpriv.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with other privileges",
		Operands:      "PROGRAM [ARGUMENT]...",
		Status:        statusUsage,
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		LongOptions: []string{"dump", "nnp", "no-new-privs", "inh-caps", "ambient-caps",
			"list-caps", "ruid", "euid", "rgid", "egid", "reuid", "regid", "clear-groups",
			"keep-groups", "init-groups", "groups", "bounding-set", "securebits", "pdeathsig",
			"ptracer", "selinux-label", "apparmor-profile", "landlock-access", "landlock-rule",
			"seccomp-filter", "reset-env", "help", "version"},
		Flags: o.flags(inv),
	})
	if !ok {
		return res
	}
	switch {
	case o.dump > 0 && (o.given > 0 || len(operands) > 0):
		return fail(inv, statusUsage, "--dump is incompatible with all other options")
	case o.listCaps > 0 && (o.listCaps > 1 || o.given > o.listCaps || len(operands) > 0):
		return fail(inv, statusUsage, "--list-caps must be specified alone")
	case o.dump > 0:
		return dump(inv, o.dump)
	case o.listCaps > 0:
		return listCaps(inv)
	case len(operands) == 0:
		return fail(inv, statusUsage, "No program specified")
	case (o.hasRGID || o.hasEGID) && o.groupsOpt == "":
		return fail(inv, statusUsage, "--[re]gid requires --keep-groups, --clear-groups, --init-groups, or --groups")
	case o.initGroups && !o.hasRUID:
		return fail(inv, statusUsage, "--init-groups requires --ruid or --reuid")
	case o.unsupported != "":
		return fail(inv, statusUsage, "%s is not supported by this setpriv", o.unsupported)
	}
	return o.exec(ctx, inv, operands)
}

// fail writes the message of format and gives the status status.
func fail(inv *applet.Invocation, status int, format string, a ...any) applet.Result {
	inv.Errorf(format, a...)
	return applet.Exit(status)
}

// flags returns the flags of setpriv, in the order of its help. Each one
// is a hook, so that the errors come in the order of the command line, as
// in setpriv.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	stop := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: statusUsage}
	}
	// seen is the first flag of the flags of the groups, which exclude
	// each other.
	seen := ""
	group := func(name string) error {
		if seen != "" && seen != name {
			return stop("options --%s and --%s cannot be combined", seen, name)
		}
		seen = name
		o.groupsOpt = name
		return nil
	}
	once := func(done *bool, name string) error {
		if *done {
			return stop("duplicate %s", name)
		}
		*done = true
		return nil
	}
	flag := func(fn func(string) error) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			o.given++
			return fn(v)
		}
	}
	bool_ := func(fn func() error) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.given++
			return fn()
		}
	}
	user := func(what string, v string) (int, error) {
		id, err := parseID(inv, v, false)
		if err != nil {
			return 0, stop("failed to parse %s: '%s'%s", what, v, err)
		}
		return id, nil
	}
	gid := func(what string, v string) (int, error) {
		id, err := parseID(inv, v, true)
		if err != nil {
			return 0, stop("failed to parse %s: '%s'%s", what, v, err)
		}
		return id, nil
	}
	capFlag := func(done *bool, s *string, name string) func(string) error {
		return func(v string) error {
			if err := once(done, "--"+name+" option"); err != nil {
				return err
			}
			*s = v
			return nil
		}
	}
	unsupported := func(name string) func(string) error {
		return func(string) error {
			if o.unsupported == "" {
				o.unsupported = "--" + name
			}
			return nil
		}
	}
	var selinuxDone, apparmorDone bool
	return ox.Flags().
		Hook("dump", "print the privileges of the process, and run nothing; twice or more prints more", func(*ox.Context) {
			o.dump++
		}, ox.Short("d")).
		Hook("no-new-privs", "keep execve from granting privileges", bool_(func() error {
			return once(&o.nnp, "--no-new-privs option")
		}), ox.Aliases("nnp")).
		Var("ambient-caps", "change the ambient capabilities", ox.HookT,
			ox.Default(flag(capFlag(&o.hasAmbient, &o.ambient, "ambient-caps"))), ox.Spec("CAPS")).
		Var("inh-caps", "change the inheritable capabilities", ox.HookT,
			ox.Default(flag(capFlag(&o.hasInh, &o.inh, "inh-caps"))), ox.Spec("CAPS")).
		Var("bounding-set", "change the capability bounding set", ox.HookT,
			ox.Default(flag(capFlag(&o.hasBound, &o.bounding, "bounding-set"))), ox.Spec("CAPS")).
		Var("ruid", "set the real user ID", ox.HookT, ox.Default(flag(func(v string) error {
			if err := once(&o.hasRUID, "ruid"); err != nil {
				return err
			}
			id, err := user("ruid", v)
			o.ruid = id
			return err
		})), ox.Spec("UID|USER")).
		Var("euid", "set the effective user ID", ox.HookT, ox.Default(flag(func(v string) error {
			if err := once(&o.hasEUID, "euid"); err != nil {
				return err
			}
			id, err := user("euid", v)
			o.euid = id
			return err
		})), ox.Spec("UID|USER")).
		Var("rgid", "set the real group ID", ox.HookT, ox.Default(flag(func(v string) error {
			if err := once(&o.hasRGID, "rgid"); err != nil {
				return err
			}
			id, err := gid("rgid", v)
			o.rgid = id
			return err
		})), ox.Spec("GID|GROUP")).
		Var("egid", "set the effective group ID", ox.HookT, ox.Default(flag(func(v string) error {
			if err := once(&o.hasEGID, "egid"); err != nil {
				return err
			}
			id, err := gid("egid", v)
			o.egid = id
			return err
		})), ox.Spec("GID|GROUP")).
		Var("reuid", "set the real and the effective user ID", ox.HookT, ox.Default(flag(func(v string) error {
			if o.hasRUID || o.hasEUID {
				return stop("duplicate ruid or euid")
			}
			o.hasRUID, o.hasEUID = true, true
			id, err := user("reuid", v)
			o.ruid, o.euid = id, id
			return err
		})), ox.Spec("UID|USER")).
		Var("regid", "set the real and the effective group ID", ox.HookT, ox.Default(flag(func(v string) error {
			if o.hasRGID || o.hasEGID {
				return stop("duplicate rgid or egid")
			}
			o.hasRGID, o.hasEGID = true, true
			id, err := gid("regid", v)
			o.rgid, o.egid = id, id
			return err
		})), ox.Spec("GID|GROUP")).
		Hook("clear-groups", "drop the supplementary groups", bool_(func() error {
			if err := group("clear-groups"); err != nil {
				return err
			}
			return once(&o.clearGroups, "--clear-groups option")
		})).
		Hook("keep-groups", "keep the supplementary groups", bool_(func() error {
			if err := group("keep-groups"); err != nil {
				return err
			}
			return once(&o.keepGroups, "--keep-groups option")
		})).
		Hook("init-groups", "take the supplementary groups of the user of --ruid", bool_(func() error {
			if err := group("init-groups"); err != nil {
				return err
			}
			return once(&o.initGroups, "--init-groups option")
		})).
		Hook("list-caps", "list the capabilities that the kernel knows", func(*ox.Context) {
			o.given++
			o.listCaps++
		}).
		Var("groups", "set the supplementary groups, as numbers or names with commas between them", ox.HookT,
			ox.Default(flag(func(v string) error {
				if err := group("groups"); err != nil {
					return err
				}
				if o.groups != nil {
					return stop("duplicate --groups option")
				}
				gs, err := parseGroups(inv, v)
				if err != nil {
					return stop("%s", err)
				}
				o.groups = gs
				return nil
			})), ox.Spec("GROUP[,...]")).
		Var("securebits", "change the secure bits, as +bit or -bit with commas between them", ox.HookT,
			ox.Default(flag(func(v string) error {
				if o.hasSecurebits {
					return stop("duplicate --securebits option")
				}
				o.hasSecurebits = true
				bits, err := parseSecurebits(inv, v)
				if err != nil {
					return stop("%s", err)
				}
				o.securebits = bits
				return nil
			})), ox.Spec("BITS")).
		Var("pdeathsig", "set the signal for when the parent ends: keep, clear or a name", ox.HookT,
			ox.Default(flag(func(v string) error {
				if o.hasPdeathsig {
					return stop("duplicate --keep-pdeathsig option")
				}
				o.hasPdeathsig = true
				switch v {
				case "keep":
					o.keepPdeathsig = true
				case "clear":
				default:
					sig, ok := wrap.ParseSignal(v)
					if !ok {
						return stop("unknown signal: %s", v)
					}
					o.pdeathsig = sig
				}
				return nil
			})), ox.Spec("keep|clear|SIGNAL")).
		Var("ptracer", "let the process PID trace the program, or any, or none", ox.HookT,
			ox.Default(flag(func(v string) error {
				if o.hasPtracer {
					return stop("duplicate --ptracer option")
				}
				o.hasPtracer = true
				switch v {
				case "any":
					o.ptracer = -1
				case "none":
					o.ptracer = 0
				default:
					pid, err := parsePID(v)
					if err != nil {
						return stop("invalid PID argument: '%s'%s", v, err)
					}
					o.ptracer = pid
				}
				return nil
			})), ox.Spec("PID|any|none")).
		Var("selinux-label", "set the SELinux label of the program", ox.HookT,
			ox.Default(flag(func(v string) error {
				if err := once(&selinuxDone, "--selinux-label option"); err != nil {
					return err
				}
				o.selinux = v
				return nil
			})), ox.Spec("LABEL")).
		Var("apparmor-profile", "set the AppArmor profile of the program", ox.HookT,
			ox.Default(flag(func(v string) error {
				if err := once(&apparmorDone, "--apparmor-profile option"); err != nil {
					return err
				}
				o.apparmor = v
				return nil
			})), ox.Spec("PROFILE")).
		Var("landlock-access", "restrict the program with Landlock", ox.HookT,
			ox.Default(flag(unsupported("landlock-access"))), ox.Spec("ACCESS")).
		Var("landlock-rule", "allow an access through Landlock", ox.HookT,
			ox.Default(flag(unsupported("landlock-rule"))), ox.Spec("RULE")).
		Var("seccomp-filter", "load a seccomp filter from FILE", ox.HookT,
			ox.Default(flag(unsupported("seccomp-filter"))), ox.Spec("FILE")).
		Hook("reset-env", "clear the environment, and set HOME, SHELL, USER, LOGNAME and PATH", func(*ox.Context) {
			o.given++
			o.resetEnv = true
		})
}

// numError is the error of a number: its text follows the quoted number
// in the message of setpriv.
type numError string

func (e numError) Error() string {
	return string(e)
}

// parseUnsigned reads s as strtoul of C reads it in base 10: blanks, a
// sign and digits. A minus sign negates the number modulo 2^64. A number
// above 2^64-1 fails with ERANGE.
func parseUnsigned(s string) (uint64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if t != "" && (t[0] == '+' || t[0] == '-') {
		neg = t[0] == '-'
		t = t[1:]
	}
	if t == "" {
		return 0, numError("")
	}
	var n uint64
	over := false
	for _, c := range []byte(t) {
		if c < '0' || c > '9' {
			return 0, numError("")
		}
		d := uint64(c - '0')
		if n > (1<<64-1-d)/10 {
			over = true
		}
		n = n*10 + d
	}
	if over {
		return 0, numError(": " + errOutOfRange)
	}
	if neg {
		n = -n
	}
	return n, nil
}

// idOf turns the number n into an ID, as the kernel reads a uid_t: -1
// keeps the ID.
func idOf(n uint64) int {
	if id := uint32(n); id != 1<<32-1 {
		return int(id)
	}
	return -1
}

// parseID reads a user, or a group when isGroup is true: a name of the
// database, or a number.
func parseID(inv *applet.Invocation, s string, isGroup bool) (int, error) {
	if users := inv.Host.Users; users != nil && s != "" {
		if isGroup {
			if g, err := users.LookupGroup(s, 0, false); err == nil {
				return g.GID, nil
			}
		} else if u, err := users.LookupUser(s, 0, false); err == nil {
			return u.UID, nil
		}
	}
	n, err := parseUnsigned(s)
	if err != nil {
		return 0, err
	}
	return idOf(n), nil
}

// parseGroups reads the list of --groups.
func parseGroups(inv *applet.Invocation, list string) ([]int, error) {
	gs := []int{}
	for _, name := range strings.Split(list, ",") {
		id, err := parseID(inv, name, true)
		if err != nil {
			return nil, fmt.Errorf("Invalid supplementary group id: '%s'%w", name, err)
		}
		gs = append(gs, id)
	}
	return gs, nil
}

// parsePID reads the process of --ptracer, a number from 1 to 2^31-1, as
// strtol of C reads it.
func parsePID(s string) (int, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(t, "-")
	t = strings.TrimPrefix(strings.TrimPrefix(t, "-"), "+")
	if t == "" || strings.Trim(t, "0123456789") != "" {
		return 0, numError("")
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil || neg || n < 1 || n > 1<<31-1 {
		return 0, numError(": " + errOutOfRange)
	}
	return int(n), nil
}

// parseSecurebits reads the list of --securebits, and changes the secure
// bits of the process with it.
func parseSecurebits(inv *applet.Invocation, list string) (int, error) {
	bits := 0
	if inv.Host.Privs != nil {
		if p, err := inv.Host.Privs.Privs(); err == nil {
			bits = p.Securebits
		}
	}
	for _, item := range strings.Split(list, ",") {
		if item == "" || item[0] != '+' && item[0] != '-' {
			return 0, errors.New("bad securebits string")
		}
		on, name := item[0] == '+', item[1:]
		if name == "all" {
			if on {
				return 0, errors.New("+all securebits is not allowed")
			}
			bits &^= bitsKnown
			continue
		}
		bit := -1
		for i, n := range securebitNames {
			if n == name {
				bit = i
			}
		}
		switch {
		case bit < 0:
			return 0, errors.New("unrecognized securebit")
		case 1<<bit == bitKeepCaps:
			return 0, errors.New("adjusting keep_caps does not make sense")
		case on:
			bits |= 1 << bit
		default:
			bits &^= 1 << bit
		}
	}
	return bits, nil
}

// parseCaps changes the set of capabilities set with the list list, as
// +cap or -cap with commas between them. The name all names every
// capability up to last.
func parseCaps(list string, set uint64, last int) (uint64, error) {
	for _, item := range strings.Split(list, ",") {
		if item == "" || item[0] != '+' && item[0] != '-' {
			return 0, errors.New("bad capability string")
		}
		on, name := item[0] == '+', item[1:]
		var mask uint64
		if name == "all" {
			mask = 1<<(last+1) - 1
		} else {
			n := caps.Number(name)
			if n < 0 {
				return 0, fmt.Errorf("unknown capability \"%s\"", name)
			}
			mask = 1 << n
		}
		if on {
			set |= mask
		} else {
			set &^= mask
		}
	}
	return set, nil
}

// privs returns the privileges of the process, as the program would start
// with them. In the shell, the program starts from a fork of hail, which
// has no parent death signal.
func privs(inv *applet.Invocation) (applet.Privs, error) {
	if inv.Host.Privs == nil {
		return applet.Privs{}, errors.ErrUnsupported
	}
	p, err := inv.Host.Privs.Privs()
	if err == nil && !inv.Whole {
		p.Pdeathsig = 0
	}
	return p, err
}

// exec runs the program argv with the privileges of o.
func (o *options) exec(ctx context.Context, inv *applet.Invocation, argv []string) applet.Result {
	pr := &proc.Privs{NoNewPrivs: o.nnp}
	cur, curErr := privs(inv)
	if o.initGroups {
		u, err := lookupUser(inv, o.ruid)
		if err != nil {
			return fail(inv, statusUsage, "uid %d not found, --init-groups requires an user that can be found on the system", o.ruid)
		}
		// initgroups takes the group of the user in the database, and
		// not the group of --rgid.
		o.groups = userGroups(inv, u, u.GID)
	}
	sub := *inv
	if o.resetEnv {
		sub.Env = resetEnv(inv, o, cur)
	}
	if o.selinux != "" {
		if _, err := inv.Stat("/sys/fs/selinux"); err != nil {
			return fail(inv, statusPriv, "SELinux is not running")
		}
		pr.LSM, pr.Label = "selinux", o.selinux
	} else if o.apparmor != "" {
		pr.LSM, pr.Label = "apparmor", o.apparmor
	}
	if o.hasRUID || o.hasEUID {
		pr.SetRESUID, pr.RUID, pr.EUID = true, -1, -1
		if o.hasRUID {
			pr.RUID = o.ruid
		}
		if o.hasEUID {
			pr.EUID = o.euid
		}
	}
	if o.hasRGID || o.hasEGID {
		pr.SetRESGID, pr.RGID, pr.EGID = true, -1, -1
		if o.hasRGID {
			pr.RGID = o.rgid
		}
		if o.hasEGID {
			pr.EGID = o.egid
		}
	}
	switch {
	case o.clearGroups:
		pr.SetGroups, pr.Groups = true, []int{}
	case o.groups != nil:
		pr.SetGroups, pr.Groups = true, o.groups
	}
	pr.SetSecurebits, pr.Securebits = o.hasSecurebits, o.securebits
	if o.hasBound || o.hasInh || o.hasAmbient {
		if curErr != nil {
			return fail(inv, statusPriv, "apply capabilities: %s", applet.ErrorText(curErr))
		}
		for _, c := range []struct {
			given bool
			list  string
			cur   uint64
			set   *bool
			to    *uint64
		}{
			{o.hasBound, o.bounding, cur.Bounding, &pr.SetBounding, &pr.Bounding},
			{o.hasInh, o.inh, cur.Inheritable, &pr.SetInheritable, &pr.Inheritable},
			{o.hasAmbient, o.ambient, cur.Ambient, &pr.SetAmbient, &pr.Ambient},
		} {
			if !c.given {
				continue
			}
			set, err := parseCaps(c.list, c.cur, cur.LastCap)
			if err != nil {
				return fail(inv, statusUsage, "%s", err)
			}
			*c.set, *c.to = true, set
		}
	}
	pr.SetPdeathsig = o.hasPdeathsig && !o.keepPdeathsig
	pr.Pdeathsig, pr.KeepPdeathsig = o.pdeathsig, o.keepPdeathsig
	pr.SetPtracer, pr.Ptracer = o.hasPtracer, o.ptracer
	attr := applet.ProcAttr{Replace: true}
	attr.Settings.Privs = pr
	res, err := wrap.Run(ctx, &sub, argv, attr)
	if err == nil {
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		text := applet.ErrorText(ae.Err)
		switch ae.Setting {
		case proc.SettingLabel:
			return fail(inv, statusPriv, "write failed: /proc/self/attr/exec: %s", text)
		case proc.SettingAppArmor:
			return fail(inv, statusPriv, "write failed: /proc/self/attr/apparmor/exec: %s", text)
		case proc.SettingRESUID:
			return fail(inv, statusPriv, "setresuid failed: %s", text)
		case proc.SettingCaps:
			return fail(inv, statusPriv, "reactivate capabilities: %s", text)
		case proc.SettingRESGID:
			return fail(inv, statusPriv, "setresgid failed: %s", text)
		case proc.SettingGroups:
			if o.initGroups {
				return fail(inv, statusPriv, "initgroups failed: %s", text)
			}
			return fail(inv, statusPriv, "setgroups failed: %s", text)
		case proc.SettingSecurebits:
			return fail(inv, statusPriv, "set process securebits failed: %s", text)
		case proc.SettingBounding:
			return fail(inv, statusPriv, "apply bounding set: %s", text)
		case proc.SettingInheritable:
			return fail(inv, statusPriv, "apply capabilities: %s", text)
		case proc.SettingPdeathsig:
			return fail(inv, statusPriv, "set parent death signal failed: %s", text)
		case proc.SettingPtracer:
			return fail(inv, statusPriv, "set ptracer: %s", text)
		default:
			return fail(inv, statusPriv, "setting no_new_privs failed: %s", text)
		}
	}
	inv.Errorf("failed to execute %s: %s", argv[0], applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// lookupUser finds the user uid in the database.
func lookupUser(inv *applet.Invocation, uid int) (applet.User, error) {
	if inv.Host.Users == nil {
		return applet.User{}, applet.ErrNotFound
	}
	return inv.Host.Users.LookupUser("", uid, true)
}

// userGroups returns the groups of the user u with the group gid, as
// initgroups of C gives them: gid, and each group that names u as a
// member.
func userGroups(inv *applet.Invocation, u applet.User, gid int) []int {
	gs := []int{gid}
	if gl, ok := inv.Host.Users.(applet.GroupLister); ok {
		if list, err := gl.UserGroups(u.Name, gid); err == nil {
			for _, g := range list {
				gs = append(gs, g.GID)
			}
		}
	}
	return gs
}

// resetEnv returns the environment of --reset-env: TERM, COLORTERM and
// NO_COLOR of the old one, and SHELL, HOME, USER, LOGNAME and PATH for the
// user of the new real user ID.
func resetEnv(inv *applet.Invocation, o *options, cur applet.Privs) applet.Environ {
	var env applet.Environ
	for _, kv := range inv.Env {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "TERM", "COLORTERM", "NO_COLOR":
			env = append(env, kv)
		}
	}
	uid := cur.UID
	if inv.Host.Users != nil {
		if ids, err := inv.Host.Users.IDs(); err == nil {
			uid = ids.UID
		}
	}
	u, err := lookupUser(inv, uid)
	if o.hasRUID && o.ruid >= 0 {
		if v, verr := lookupUser(inv, o.ruid); verr == nil {
			u, err = v, nil
		}
	}
	if err == nil {
		shell := u.Shell
		if shell == "" {
			shell = "/bin/sh"
		}
		env = append(env, "SHELL="+shell, "HOME="+u.Home, "USER="+u.Name, "LOGNAME="+u.Name)
		uid = u.UID
	}
	path := ""
	if uid == 0 {
		path = loginDef(inv, "ENV_SUPATH", "ENV_ROOTPATH", "/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin")
	} else {
		path = loginDef(inv, "ENV_PATH", "", "/usr/local/bin:/bin:/usr/bin")
	}
	return append(env, "PATH="+path)
}

// loginDef returns the value of the setting name of /etc/login.defs, or of
// alt, without its prefix PATH=, or def when the file sets neither.
func loginDef(inv *applet.Invocation, name, alt, def string) string {
	f, err := inv.Open("/etc/login.defs")
	if err != nil {
		return def
	}
	defer func() { _ = f.Close() }()
	vals := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		key, value, _ := strings.Cut(strings.ReplaceAll(line, "\t", " "), " ")
		value = strings.Trim(strings.TrimSpace(value), "\"")
		vals[key] = value
	}
	for _, key := range []string{name, alt} {
		if v, ok := vals[key]; ok && key != "" {
			return strings.TrimPrefix(v, "PATH=")
		}
	}
	return def
}

// dump writes the privileges of the process, with more lines at a higher
// level.
func dump(inv *applet.Invocation, level int) applet.Result {
	p, err := privs(inv)
	if err != nil {
		return fail(inv, statusUsage, "getresuid failed: %s", applet.ErrorText(err))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "uid: %d\neuid: %d\n", p.UID, p.EUID)
	if level > 2 {
		fmt.Fprintf(&b, "suid: %d\n", p.SUID)
	}
	fmt.Fprintf(&b, "gid: %d\negid: %d\n", p.GID, p.EGID)
	if level > 2 {
		fmt.Fprintf(&b, "sgid: %d\n", p.SGID)
	}
	b.WriteString("Supplementary groups: ")
	if len(p.Groups) == 0 {
		b.WriteString("[none]")
	}
	for i, g := range p.Groups {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(g))
	}
	nnp := 0
	if p.NoNewPrivs {
		nnp = 1
	}
	fmt.Fprintf(&b, "\nno_new_privs: %d\n", nnp)
	if level > 1 {
		fmt.Fprintf(&b, "Effective capabilities: %s\n", capList(p.Effective, p.LastCap))
		fmt.Fprintf(&b, "Permitted capabilities: %s\n", capList(p.Permitted, p.LastCap))
	}
	fmt.Fprintf(&b, "Inheritable capabilities: %s\n", capList(p.Inheritable, p.LastCap))
	ambient := capList(p.Ambient, p.LastCap)
	if p.NoAmbient {
		ambient = "[unsupported]"
	}
	fmt.Fprintf(&b, "Ambient capabilities: %s\n", ambient)
	fmt.Fprintf(&b, "Capability bounding set: %s\n", capList(p.Bounding, p.LastCap))
	fmt.Fprintf(&b, "Securebits: %s\n", securebitList(p.Securebits))
	sig := "[none]"
	if p.Pdeathsig != 0 {
		sig = wrap.SignalName(p.Pdeathsig)
	}
	fmt.Fprintf(&b, "Parent death signal: %s\n", sig)
	for _, lsm := range []struct{ dir, name, attr string }{
		{"/sys/fs/selinux", "SELinux label", "/proc/self/attr/current"},
		{"/sys/kernel/security/apparmor", "AppArmor profile", "/proc/self/attr/current"},
	} {
		if _, err := inv.Stat(lsm.dir); err != nil {
			continue
		}
		label := ""
		if f, err := inv.Open(lsm.attr); err == nil {
			data, _ := io.ReadAll(io.LimitReader(f, 4096))
			_ = f.Close()
			label = strings.TrimRight(string(data), "\n\x00")
		}
		fmt.Fprintf(&b, "%s: %s\n", lsm.name, label)
	}
	if _, err := io.WriteString(inv.Stdout, b.String()); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// capList writes the capabilities of set up to last, with commas between
// them, or [none].
func capList(set uint64, last int) string {
	var names []string
	for n := 0; n <= last && n < 64; n++ {
		if set&(1<<n) != 0 {
			names = append(names, capName(n))
		}
	}
	if len(names) == 0 {
		return "[none]"
	}
	return strings.Join(names, ",")
}

// securebitList writes the names of the secure bits bits, with commas
// between them, or [none].
func securebitList(bits int) string {
	if bits == 0 {
		return "[none]"
	}
	var names []string
	for i, n := range securebitNames {
		if bits&(1<<i) != 0 {
			names = append(names, n)
		}
	}
	if rest := bits &^ bitsKnown; rest != 0 {
		names = append(names, fmt.Sprintf("0x%x", rest))
	}
	return strings.Join(names, ",")
}

// listCaps writes the name of each capability that the kernel knows.
func listCaps(inv *applet.Invocation) applet.Result {
	last := len(caps.Names) - 1
	if p, err := privs(inv); err == nil {
		last = p.LastCap
	}
	var b strings.Builder
	for n := 0; n <= last; n++ {
		b.WriteString(capName(n) + "\n")
	}
	if _, err := io.WriteString(inv.Stdout, b.String()); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
