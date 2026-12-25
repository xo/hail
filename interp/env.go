package interp

// This file follows src/env.rs and src/wellknownvars.rs of brush-core: how
// expansion and arithmetic read and change the variables of the shell.
// Shell implements expand.Env, and with it arith.Env.

import (
	"bufio"
	"bytes"
	"io/fs"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/expand"
	"github.com/xo/hail/vfs"
)

// The shell gives expansion and arithmetic its variables.
var _ expand.Env = (*Shell)(nil)

// Lookup returns the variable name, or nil. It implements [expand.Env].
func (s *Shell) Lookup(name string) expand.Var {
	s.markRead(name)
	_, v, ok := s.vars.resolve(name)
	switch {
	case !ok:
		// Param warns of the circular chain. Expansion reads both, and
		// bash warns once.
		return nil
	case v != nil:
		v.unseen = false
		if v.dynamic != dynRandom && v.dynamic != dynSRandom {
			// Param computed the value of RANDOM for this expansion
			// already. Another refresh takes the next number.
			s.refresh(v)
		}
		return v
	}
	// A reference to an element, as in declare -n r=a[1], is no array:
	// ${r[@]} and ${!r[@]} give nothing, as in bash. $r reads the element
	// through Param.
	return nil
}

// Assign sets the variable name to value, as name=value does, with the
// attributes of the variable. It implements [expand.Env].
func (s *Shell) Assign(name, value string) error {
	return s.assignVar(name, value, false)
}

// AssignElement sets the element of the array name at key to value. key is
// a decimal index for an indexed array. It implements [expand.Env].
func (s *Shell) AssignElement(name, key, value string) error {
	v := s.vars.declare(name)
	if v.readonly {
		return &errReadonly{name: name}
	}
	return s.setKey(v, name, key, value, false)
}

// Names returns the names of the variables that start with prefix and are
// set, sorted. It implements [expand.Env].
func (s *Shell) Names(prefix string) []string {
	var names []string
	for name, v := range s.vars.visible() {
		if strings.HasPrefix(name, prefix) && v.set {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Home returns the home directory of the user named name, or $HOME for "".
// With HOME unset, ~ gives the home directory of the user of the process,
// as in bash. It implements [expand.Env].
//
// The shell reads /etc/passwd through its namespace (D23), and not through
// the C library, so a user that only a directory service such as LDAP
// knows has no home directory here. On macOS it also asks for the users of
// Open Directory. A system with no /etc/passwd, such as Windows or a browser,
// knows only $HOME.
func (s *Shell) Home(name string) (string, bool) {
	if name == "" {
		if v, ok := s.vars.get("HOME"); ok {
			return v, true
		}
		if v, ok := s.vars.get("USERPROFILE"); ok && s.fam.win {
			// Windows has no /etc/passwd. Its home of the user is
			// USERPROFILE, in the form of the shell (D36).
			return s.fam.msys.Shell(v), true
		}
		ids, ok := s.ids()
		if !ok {
			return "", false
		}
		return s.passwdHome("", strconv.Itoa(ids.UID))
	}
	return s.passwdHome(name, "")
}

// passwdHome returns the home directory of the entry of /etc/passwd with
// the user name, or with the user ID uid when name is "".
func (s *Shell) passwdHome(name, uid string) (string, bool) {
	return s.passwdField(name, uid, 5)
}

// passwdField returns the field n of the entry of the user name, or of the
// user ID uid when name is "". The entry comes from /etc/passwd, and on macOS
// also from Open Directory, which holds most users there (W227).
func (s *Shell) passwdField(name, uid string, n int) (string, bool) {
	if v, ok := s.passwdFile(name, uid, n); ok || runtime.GOOS != "darwin" {
		return v, ok
	}
	if s.fam.users != nil || s.ns != vfs.Namespace(vfs.OS()) {
		// The shell has users of its own, and not those of the system.
		return "", false
	}
	id, err := strconv.Atoi(uid)
	if err != nil && name == "" {
		return "", false
	}
	u, err := applet.SystemHost().Users.LookupUser(name, id, name == "")
	if err != nil {
		return "", false
	}
	v := [...]string{0: u.Name, 2: strconv.Itoa(u.UID), 3: strconv.Itoa(u.GID), 4: u.Gecos, 5: u.Home, 6: u.Shell}[n]
	return v, v != ""
}

// passwdFile returns the field n of the entry of /etc/passwd with the user
// name, or with the user ID uid when name is "".
func (s *Shell) passwdFile(name, uid string, n int) (string, bool) {
	fsys, file, err := s.ns.Resolve("/etc/passwd")
	if err != nil {
		return "", false
	}
	data, err := fs.ReadFile(fsys, file)
	if err != nil {
		return "", false
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) < 7 {
			continue
		}
		if (name != "" && f[0] == name || name == "" && f[2] == uid) && n < len(f) {
			return f[n], f[n] != ""
		}
	}
	return "", false
}

// Var returns the value of the variable name for arithmetic. A variable
// that is not set is "", or an error under set -u. It implements
// [arith.Env].
func (s *Shell) Var(name string) (string, error) {
	v, ok := s.Param(name)
	if !ok && s.opts.on("nounset") {
		return "", &expand.UnsetError{Name: name}
	}
	return v, nil
}

// ExpandIndex expands the index of an element of an indexed array in
// arithmetic, as bash 5.3 does: as in double quotes, with the double quotes
// removed, so that a["$i"] is a[1] when i is 1. The text of ((...)),
// $((...)) and the other arithmetic quoted its subscripts when it expanded
// (see expand.ArithText), so that this expansion gives the value of the
// first one, as in bash. With shopt array_expand_once on, the index of an
// expression of let, which was a word, does not expand again. The brackets
// of an index inside the index lose the quotes of the first expansion, so
// that $x + a[b[1]] reads b[1]. bash 5.3.0 kept them and failed, which its
// patch 3 fixed. It implements [arith.IndexExpander].
func (s *Shell) ExpandIndex(index string) (string, error) {
	if s.arithCmd == "let" && s.expandOnce() {
		return index, nil
	}
	return expand.IndexText(s.expandConfig(), index)
}

// ExpandKey expands the key of an element of an associative array in
// arithmetic, as ExpandIndex does for an index, but as a word with no
// field splitting, as expand_subscript_string of bash does. It implements
// [arith.KeyExpander].
func (s *Shell) ExpandKey(key string) (string, error) {
	if s.arithCmd == "let" && s.expandOnce() {
		return key, nil
	}
	return expand.Subscript(s.expandConfig(), key)
}

// expandOnce reports whether shopt array_expand_once is on. bash 5.3 gives
// the option the name assoc_expand_once too.
func (s *Shell) expandOnce() bool {
	return s.opts.shopt["array_expand_once"]
}

// Warn prints a problem of arithmetic that does not stop it, with the name
// of the command, such as "((", before it when command is true and the
// command is (( or let. It implements [arith.Warner].
func (s *Shell) Warn(msg string, command bool) {
	if command && s.arithCmd != "" {
		msg = s.arithCmd + ": " + msg
	}
	s.errorf("%s", msg)
}

// IsAssoc reports whether name is an associative array. It implements
// [arith.Env].
func (s *Shell) IsAssoc(name string) bool {
	v := s.vars.lookup(name)
	return v != nil && v.kind == expand.Associative
}

// Element returns the element of the array name at key, for arithmetic.
// An index that counts back past the start of the array prints an error
// and gives "", as in bash. Under set -u, as in bash, a variable that is
// not set is an error that names the variable, and an element that is
// missing from a variable that is set is "". It implements [arith.Env].
func (s *Shell) Element(name, key string) (string, error) {
	v := s.vars.lookup(name)
	if v == nil || !v.IsSet() {
		if s.opts.on("nounset") {
			return "", &expand.UnsetError{Name: name}
		}
		return "", nil
	}
	if v.kind == expand.Associative {
		val, _ := v.Key(key)
		return val, nil
	}
	i, _ := strconv.ParseInt(key, 10, 64)
	val, _, bad := v.Index(i)
	if bad {
		s.errorf("%s: bad array subscript", name)
		return "", nil
	}
	return val, nil
}

// SetVar sets the variable name to the number value. It implements
// [arith.Env].
func (s *Shell) SetVar(name string, value int64) error {
	return s.assignVar(name, strconv.FormatInt(value, 10), false)
}

// SetElement sets the element of the array name at key to the number
// value. It implements [arith.Env].
func (s *Shell) SetElement(name, key string, value int64) error {
	v := s.vars.declare(name)
	if v.readonly {
		return &errReadonly{name: name}
	}
	if v.kind != expand.Associative {
		i, _ := strconv.ParseInt(key, 10, 64)
		if v.kind == expand.Indexed {
			r, ok := v.idx.resolve(i)
			if !ok {
				s.errorf("%s[%s]: bad array subscript", name, key)
				return nil
			}
			key = strconv.FormatInt(r, 10)
		}
	}
	return s.setKey(v, name, key, strconv.FormatInt(value, 10), false)
}
