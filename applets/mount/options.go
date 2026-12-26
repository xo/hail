package mount

import (
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// option is one mount option, as it is between two commas.
type option struct {
	name string
	// value is the text after "=", with its quotes.
	value    string
	hasValue bool
}

func (o option) String() string {
	if o.hasValue {
		return o.name + "=" + o.value
	}
	return o.name
}

// arg returns the value without its quotes.
func (o option) arg() string {
	return strings.ReplaceAll(o.value, `"`, "")
}

// optionError is the error of an option that mount cannot read. It never
// holds the value, which can be a password.
type optionError struct {
	name string
	err  error
}

func (e *optionError) Error() string {
	if e.name == "" {
		return e.err.Error()
	}
	return "'" + e.name + "': " + applet.ErrorText(e.err)
}

func (e *optionError) Unwrap() error { return e.err }

var errOptionFormat = errors.New("an option has no name")

// splitOptions returns the options of the list s. A comma between two quotes
// is a part of a value.
func splitOptions(s string) ([]option, error) {
	var list []option
	for s != "" {
		end, quoted := len(s), false
		for i := range len(s) {
			if s[i] == '"' {
				quoted = !quoted
			} else if s[i] == ',' && !quoted {
				end = i
				break
			}
		}
		if quoted {
			// The reference drops an option without its second quote.
			return list, nil
		}
		o := s[:end]
		s = strings.TrimPrefix(s[end:], ",")
		if o == "" {
			continue
		}
		name, value, ok := strings.Cut(o, "=")
		if name == "" {
			return nil, &optionError{err: errOptionFormat}
		}
		list = append(list, option{name: name, value: value, hasValue: ok})
	}
	return list, nil
}

// joinOptions joins lists of options with a comma between them.
func joinOptions(lists ...string) string {
	return strings.Join(slices.DeleteFunc(slices.Clone(lists), func(s string) bool { return s == "" }), ",")
}

// optionKind is what mount does with a known option.
type optionKind int

const (
	// kindAttr is an attribute of the mount.
	kindAttr optionKind = iota + 1
	// kindMode is ro or rw, an attribute and an option of the file system.
	kindMode
	// kindSuper is an option of each file system.
	kindSuper
	// kindOp says what to do, such as bind.
	kindOp
	// kindPropagation changes the propagation.
	kindPropagation
	// kindUser is for mount alone. Neither the kernel nor a helper gets it.
	kindUser
	// kindHelper is for mount and for a helper, and not for the kernel.
	kindHelper
)

// knownOption is an option that mount knows. Options with the same id
// exclude each other, and the last of them counts.
type knownOption struct {
	id   string
	kind optionKind
	attr applet.MountAttr
	// off is true for an option that clears attr.
	off bool
	to  applet.PropagationChange
}

var knownOptions = map[string]knownOption{
	"ro":            {id: "ro", kind: kindMode, attr: applet.AttrReadOnly},
	"rw":            {id: "ro", kind: kindMode, attr: applet.AttrReadOnly, off: true},
	"nosuid":        {id: "suid", kind: kindAttr, attr: applet.AttrNoSUID},
	"suid":          {id: "suid", kind: kindAttr, attr: applet.AttrNoSUID, off: true},
	"nodev":         {id: "dev", kind: kindAttr, attr: applet.AttrNoDev},
	"dev":           {id: "dev", kind: kindAttr, attr: applet.AttrNoDev, off: true},
	"noexec":        {id: "exec", kind: kindAttr, attr: applet.AttrNoExec},
	"exec":          {id: "exec", kind: kindAttr, attr: applet.AttrNoExec, off: true},
	"nosymfollow":   {id: "symfollow", kind: kindAttr, attr: applet.AttrNoSymFollow},
	"symfollow":     {id: "symfollow", kind: kindAttr, attr: applet.AttrNoSymFollow, off: true},
	"nodiratime":    {id: "diratime", kind: kindAttr, attr: applet.AttrNoDirAtime},
	"diratime":      {id: "diratime", kind: kindAttr, attr: applet.AttrNoDirAtime, off: true},
	"noatime":       {id: "atime", kind: kindAttr, attr: applet.AttrNoAtime},
	"atime":         {id: "atime", kind: kindAttr, attr: applet.AttrNoAtime, off: true},
	"relatime":      {id: "relatime", kind: kindAttr, attr: applet.AttrRelAtime},
	"norelatime":    {id: "relatime", kind: kindAttr, attr: applet.AttrRelAtime, off: true},
	"strictatime":   {id: "strictatime", kind: kindAttr, attr: applet.AttrStrictAtime},
	"nostrictatime": {id: "strictatime", kind: kindAttr, attr: applet.AttrStrictAtime, off: true},

	"sync":       {id: "sync", kind: kindSuper},
	"async":      {id: "sync", kind: kindSuper},
	"dirsync":    {id: "dirsync", kind: kindSuper},
	"mand":       {id: "mand", kind: kindSuper},
	"nomand":     {id: "mand", kind: kindSuper},
	"lazytime":   {id: "lazytime", kind: kindSuper},
	"nolazytime": {id: "lazytime", kind: kindSuper},

	"bind":    {id: "bind", kind: kindOp},
	"rbind":   {id: "bind", kind: kindOp},
	"move":    {id: "move", kind: kindOp},
	"remount": {id: "remount", kind: kindOp},

	"shared":      {id: "shared", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationShared}},
	"rshared":     {id: "rshared", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationShared, Recursive: true}},
	"slave":       {id: "slave", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationSlave}},
	"rslave":      {id: "rslave", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationSlave, Recursive: true}},
	"private":     {id: "private", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationPrivate}},
	"rprivate":    {id: "rprivate", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationPrivate, Recursive: true}},
	"unbindable":  {id: "unbindable", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationUnbindable}},
	"runbindable": {id: "runbindable", kind: kindPropagation, to: applet.PropagationChange{To: applet.PropagationUnbindable, Recursive: true}},

	"defaults":   {id: "defaults", kind: kindUser},
	"auto":       {id: "auto", kind: kindUser},
	"noauto":     {id: "auto", kind: kindUser},
	"owner":      {id: "owner", kind: kindUser},
	"noowner":    {id: "owner", kind: kindUser},
	"group":      {id: "group", kind: kindUser},
	"nogroup":    {id: "group", kind: kindUser},
	"comment":    {id: "comment", kind: kindUser},
	"loop":       {id: "loop", kind: kindUser},
	"offset":     {id: "offset", kind: kindUser},
	"sizelimit":  {id: "sizelimit", kind: kindUser},
	"encryption": {id: "encryption", kind: kindUser},

	"user":       {id: "user", kind: kindHelper},
	"nouser":     {id: "user", kind: kindHelper},
	"users":      {id: "users", kind: kindHelper},
	"nousers":    {id: "users", kind: kindHelper},
	"_netdev":    {id: "_netdev", kind: kindHelper},
	"nofail":     {id: "nofail", kind: kindHelper},
	"uhelper":    {id: "uhelper", kind: kindHelper},
	"helper":     {id: "helper", kind: kindHelper},
	"silent":     {id: "silent", kind: kindHelper},
	"loud":       {id: "silent", kind: kindHelper},
	"iversion":   {id: "iversion", kind: kindHelper},
	"noiversion": {id: "iversion", kind: kindHelper},
}

// normalizeOptions keeps the last of the known options that exclude each
// other, and puts what user, users, owner and group stand for behind them.
func normalizeOptions(list []option) []option {
	var out []option
	for _, o := range lastOptions(list) {
		out = append(out, o)
		switch {
		case o.name == "user" && !o.hasValue, o.name == "users":
			out = append(out, option{name: "noexec"}, option{name: "nosuid"}, option{name: "nodev"})
		case o.name == "owner", o.name == "group":
			out = append(out, option{name: "nosuid"}, option{name: "nodev"})
		}
	}
	return lastOptions(out)
}

func lastOptions(list []option) []option {
	seen := make(map[string]bool)
	var out []option
	for _, o := range slices.Backward(list) {
		if k, ok := knownOptions[o.name]; ok {
			if seen[k.id] {
				continue
			}
			seen[k.id] = true
		}
		out = append(out, o)
	}
	slices.Reverse(out)
	return out
}

// hasOption reports whether list holds the option name.
func hasOption(list []option, name string) bool {
	return slices.ContainsFunc(list, func(o option) bool { return o.name == name })
}

// optionValue returns the value of the last option name of list.
func optionValue(list []option, name string) (string, bool) {
	for _, o := range slices.Backward(list) {
		if o.name == name {
			return o.arg(), true
		}
	}
	return "", false
}

// plan is what the options of a mount ask for.
type plan struct {
	// request holds the options for the kernel.
	request applet.MountRequest
	// remount, bind and move are true for these options.
	remount, bind, move bool
	// readOnly and readWrite are true for ro and rw.
	readOnly, readWrite bool
	// loop asks for a loop device, and loopDevice names it.
	loop              bool
	noLoop            bool
	loopDevice        string
	offset, sizeLimit uint64
	hasRange          bool
	// mkdir makes the target with the mode mkdirMode.
	mkdir     bool
	mkdirMode fs.FileMode
	// sourceAsGiven and targetAsGiven keep the links of the paths.
	sourceAsGiven, targetAsGiven bool
	// owner, group and mode are those that the target gets at the end.
	owner, group, mode string
	// autoTypes holds the types that the search for a type can use.
	autoTypes string
}

// propagationOnly reports whether the options change nothing but the
// propagation.
func (p *plan) propagationOnly() bool {
	r := &p.request
	return len(r.Propagation) > 0 && !p.remount && !p.bind && !p.move && len(r.Options) == 0 &&
		r.Set|r.Clear|r.SetAll|r.ClearAll == 0
}

// makePlan reads the options list.
func makePlan(list []option) (*plan, error) {
	p := &plan{}
	r := &p.request
	keepMode := false
	for _, o := range list {
		k, known := knownOptions[o.name]
		var err error
		switch {
		case !known && (strings.HasPrefix(o.name, "X-") || strings.HasPrefix(o.name, "x-")):
			err = p.setExtension(o)
		case !known:
			r.Options = append(r.Options, option{name: o.name, value: o.arg(), hasValue: o.hasValue}.String())
		case k.kind == kindMode, k.kind == kindAttr:
			super := p.setAttr(o, k)
			if k.kind == kindMode {
				p.readOnly, p.readWrite = !k.off, k.off
				if super {
					r.Options = append(r.Options, o.name)
				}
				keepMode = super && (r.Set|r.Clear|r.SetAll|r.ClearAll)&applet.AttrReadOnly == 0
			}
		case k.kind == kindSuper:
			r.Options = append(r.Options, o.name)
		case k.kind == kindPropagation:
			r.Propagation = append(r.Propagation, k.to)
		default:
			err = p.setUser(o)
		}
		if err != nil {
			return nil, &optionError{name: o.name, err: err}
		}
	}
	switch {
	case p.remount && p.bind:
		r.Op = applet.MountAttrs
	case p.remount:
		r.Op = applet.MountRemount
		// A remount sets the whole set of attributes, so one that the
		// options do not name goes away. The time of access stays.
		drop := applet.AttrReadOnly | applet.AttrNoSUID | applet.AttrNoDev | applet.AttrNoExec | applet.AttrNoSymFollow
		if keepMode {
			drop &^= applet.AttrReadOnly
		}
		r.Clear |= drop &^ r.Set
		if !p.readOnly && !p.readWrite {
			r.Options = append([]string{"rw"}, r.Options...)
		}
	case p.move:
		r.Op = applet.MountMove
	case p.bind:
		r.Op = applet.MountBind
	case p.propagationOnly():
		r.Op = applet.MountNone
	}
	return p, nil
}

// setAttr adds the attribute of the option o. It returns whether the file
// system gets the option too. The value of o can say "vfs" for the mount
// alone, "fs" for the file system alone, and "recursive" for the mounts below
// too.
func (p *plan) setAttr(o option, k knownOption) (super bool) {
	args := strings.Split(o.arg(), ",")
	r := &p.request
	if !slices.Contains(args, "fs") {
		set, unset := &r.Set, &r.Clear
		if slices.Contains(args, "recursive") {
			set, unset = &r.SetAll, &r.ClearAll
		}
		if k.attr&applet.AttrAtime != 0 && !k.off {
			// The last of the three counts.
			*set &^= applet.AttrAtime
		}
		if k.off {
			*unset |= k.attr
		} else {
			*set |= k.attr
		}
	}
	return !slices.Contains(args, "vfs")
}

// setUser reads an option that is for mount itself.
func (p *plan) setUser(o option) (err error) {
	switch o.name {
	case "bind", "rbind":
		p.bind, p.request.Recursive = true, o.name == "rbind"
	case "move":
		p.move = true
	case "remount":
		p.remount = true
	case "loop":
		p.loop, p.loopDevice = true, o.arg()
	case "offset":
		p.hasRange = true
		p.offset, err = parseSize(o.arg())
	case "sizelimit":
		p.hasRange = true
		p.sizeLimit, err = parseSize(o.arg())
	}
	return err
}

// errNotSupported is the error of an option that this mount does not have.
var errNotSupported = errors.New("not supported by this mount")

// setExtension reads an option that starts with "X-mount.". Another option
// that starts with "X-" or "x-" is a comment.
func (p *plan) setExtension(o option) error {
	switch o.name {
	case "X-mount.mkdir", "x-mount.mkdir":
		p.mkdir, p.mkdirMode = true, 0o755
		if o.arg() != "" {
			m, err := strconv.ParseUint(o.arg(), 8, 12)
			if err != nil {
				return syscall.EINVAL
			}
			p.mkdirMode = fs.FileMode(m & 0o777)
		}
	case "X-mount.nocanonicalize":
		p.sourceAsGiven = p.sourceAsGiven || o.arg() != "target"
		p.targetAsGiven = p.targetAsGiven || o.arg() != "source"
	case "X-mount.noloop":
		p.noLoop = true
	case "X-mount.owner":
		p.owner = o.arg()
	case "X-mount.group":
		p.group = o.arg()
	case "X-mount.mode":
		if _, err := strconv.ParseUint(o.arg(), 8, 12); err != nil {
			return syscall.EINVAL
		}
		p.mode = o.arg()
	case "X-mount.auto-fstypes":
		p.autoTypes = o.arg()
	case "X-mount.subdir", "X-mount.idmap":
		return errNotSupported
	}
	return nil
}

// parseSize reads a number of bytes with a suffix such as K, MiB or GB.
func parseSize(s string) (uint64, error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.ParseUint(s[:i], 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, syscall.ERANGE
		}
		return 0, syscall.EINVAL
	}
	if s = s[i:]; s == "" {
		return n, nil
	}
	power := strings.IndexByte("KMGTPE", strings.ToUpper(s[:1])[0]) + 1
	base := uint64(1024)
	switch s[1:] {
	case "", "iB":
	case "B":
		base = 1000
	default:
		return 0, syscall.EINVAL
	}
	if power == 0 {
		return 0, syscall.EINVAL
	}
	for range power {
		if n > (1<<64-1)/base {
			return 0, syscall.ERANGE
		}
		n *= base
	}
	return n, nil
}

// helperOptions returns the options that a helper gets: ro or rw first, and
// then those that are not for mount alone.
func helperOptions(list []option) string {
	mode, rest := "rw", []string{}
	for _, o := range list {
		switch k := knownOptions[o.name]; {
		case k.kind == kindMode:
			mode = o.name
		case k.kind == kindUser, k.kind == kindPropagation, k.kind == 0 && (strings.HasPrefix(o.name, "x-") || strings.HasPrefix(o.name, "X-")):
		default:
			rest = append(rest, o.String())
		}
	}
	return strings.Join(append([]string{mode}, rest...), ",")
}

// matchOptions reports whether the options have each option of the list
// pattern, as -O asks. An option with "no" in front must not be there.
func matchOptions(have []option, pattern string) bool {
	want, err := splitOptions(pattern)
	if err != nil {
		return false
	}
	for _, w := range want {
		has := func(w option) bool {
			return slices.ContainsFunc(have, func(o option) bool {
				return o.name == w.name && (!w.hasValue || o.hasValue && o.arg() == w.arg())
			})
		}
		if rest, no := strings.CutPrefix(w.name, "no"); no && rest != "" {
			if has(option{name: rest, value: w.value, hasValue: w.hasValue}) {
				return false
			}
		} else if !has(w) {
			return false
		}
	}
	return true
}

// matchType reports whether the type fstype is in the list pattern. A list
// that starts with "no" holds the types that do not match.
func matchType(fstype, pattern string) bool {
	if pattern == "" {
		return true
	}
	rest, no := strings.CutPrefix(pattern, "no")
	if !no {
		rest = pattern
	}
	for t := range strings.SplitSeq(rest, ",") {
		if t == fstype || no && t == "no"+fstype {
			return !no
		}
	}
	return no
}
