package interp

// This file follows the name references of src/env.rs and
// src/variables.rs of brush-core: a variable with the attribute of
// declare -n holds the name of another variable, and the shell reads and
// assigns that variable in its place.

import (
	"strings"

	"github.com/xo/hail/expand"
)

// getVar returns the value of the variable name, as $name gives it. It
// follows name references, and computes the value of a variable such as
// RANDOM.
func (s *Shell) getVar(name string) (string, bool) {
	s.markRead(name)
	if s.localSelfRef(name) {
		// bash warns, and reads the variable of the name in a scope
		// around the function.
		s.circularRef(name)
	}
	target, v, ok := s.vars.resolve(name)
	switch {
	case !ok:
		s.circularRef(name)
		return "", false
	case target != name && isSpecialVar(target):
		// A reference to $_ or LINENO reads the parameter of the shell,
		// even when a variable of that name exists.
		return s.Param(target)
	case v != nil:
		v.unseen = false
		s.refresh(v)
		return v.scalar()
	case target != name:
		if base, index, ok := splitSubscript(target); ok {
			return s.element(base, index)
		}
		if !validName(target) || isSpecialVar(target) {
			return s.Param(target)
		}
	}
	return "", false
}

// isSpecialVar reports whether name is a variable that the shell gives
// through Param and not through its store, such as LINENO.
func isSpecialVar(name string) bool {
	switch name {
	case "LINENO", "_", "BASH_SUBSHELL", "SHELLOPTS", "BASHOPTS":
		return true
	}
	return false
}

// element returns the element of the array base at the index text index,
// for a name reference to an element such as a[1].
func (s *Shell) element(base, index string) (string, bool) {
	v := s.vars.lookup(base)
	if v == nil || !v.set {
		return "", false
	}
	if index == "@" || index == "*" {
		values := v.Values()
		return strings.Join(values, " "), len(values) > 0
	}
	// The subscript of the reference expands each time the shell reads
	// it, as in bash.
	if v.kind == expand.Associative {
		key, err := expand.Subscript(s.expandConfig(), index)
		if err != nil {
			return "", false
		}
		return v.Key(key)
	}
	i, err := expand.Arith(s.expandConfig(), index)
	if err != nil {
		return "", false
	}
	val, ok, _ := v.Index(i)
	return val, ok
}

// circularRef warns of a chain of name references that comes back to
// itself, as bash does.
func (s *Shell) circularRef(name string) {
	s.errorf("warning: %s: circular name reference", name)
}

// refElement returns the array and the index of the element that the name
// reference name ends at, as a[1] for declare -n r=a[1].
func (s *Shell) refElement(name string) (base, index string, ok bool) {
	target, found := s.vars.ref(name)
	if !found || target == name {
		return "", "", false
	}
	return splitSubscript(target)
}

// validRefName reports whether value can be the value of a name reference:
// the name of a variable, or of an element of an array.
func validRefName(value string) bool {
	if base, _, ok := splitSubscript(value); ok {
		return validName(base)
	}
	return validName(value)
}

// RefName returns the value of the name reference name, the name that it
// refers to, as ${!name} gives it. It implements [expand.NameRefs].
//
// For a chain of references, it is the name at the end of the chain, as
// in bash.
func (s *Shell) RefName(name string) (string, bool) {
	v := s.vars.lookupRaw(name)
	if v == nil || !v.nameref || !v.set {
		return "", false
	}
	if target, ok := s.vars.ref(name); ok {
		return target, true
	}
	return v.value, true
}

// errInvalidRef is the error of an assignment of a value to a name
// reference that refers to nothing, when the value is not a name that it
// can refer to, as in declare -n r; r=/.
type errInvalidRef struct {
	value string
}

// Error returns the text that bash prints after its prefix.
func (e *errInvalidRef) Error() string {
	return "`" + e.value + "': not a valid identifier"
}

// arrayRef prepares the name reference name, if it is one, for a builtin
// that makes an array of name, such as mapfile and read -a, as
// find_or_make_array_variable of bash does. A reference with no value
// loses its attribute, with a warning. A reference whose value is not the
// name of a variable is an error, and arrayRef returns false.
func (s *Shell) arrayRef(name string) bool {
	v := s.vars.lookupRaw(name)
	switch {
	case v == nil || !v.nameref:
	case !v.set:
		s.errorf("warning: %s: removing nameref attribute", name)
		v.nameref = false
	case s.vars.lookup(name) != nil:
	case !validName(v.value):
		s.errorf("%s`%s': not a valid identifier", s.cmdPrefix(), v.value)
		return false
	}
	return true
}

// dropRef takes the attribute and the value from the name reference name,
// with a warning, as bash does when an array is assigned to a name that a
// name reference holds, as in declare -n r; r[1]=x. A name reference
// cannot be an array.
func (s *Shell) dropRef(name string) {
	v := s.vars.lookupRaw(name)
	if v == nil || !v.nameref {
		return
	}
	s.errorf("warning: %s: removing nameref attribute", name)
	v.nameref, v.value, v.set = false, "", false
}

// refElementTarget returns the array and the index of the element that
// the name reference name ends at, for an assignment through it. A
// reference of a function to an element of its own name, as local -n
// a=a[0] makes, refers to nothing, and is an error. When the array is
// itself a name reference, it loses that attribute (dropRef).
func (s *Shell) refElementTarget(name string) (base, index string, ok bool, err error) {
	base, index, ok = s.refElement(name)
	if !ok {
		return "", "", false, nil
	}
	if raw := s.vars.lookupRaw(name); base == name && raw != nil && raw.value == base+"["+index+"]" {
		return "", "", true, &errInvalidRef{value: raw.value}
	}
	s.dropRef(base)
	return base, index, true, nil
}

// cmdPrefix returns the name of the simple command that runs and ": ", as
// builtin_error of bash prints it before an error such as "`/': not a
// valid identifier", or "" when no command with a name runs.
func (s *Shell) cmdPrefix() string {
	if s.cmdName == "" {
		return ""
	}
	return s.cmdName + ": "
}

// prevCmdPrefix returns the name of the command that was current before the
// simple command that runs and ": ", or "". bash prints it before an error
// that it finds as it expands the words of a command, before the command
// takes the name. It is the name of the function at the start of the body
// of a function, and nothing after a builtin or a function ran.
func (s *Shell) prevCmdPrefix() string {
	if s.prevCmdName == "" {
		return ""
	}
	return s.prevCmdName + ": "
}

// errCircular is the error of an assignment through a chain of name
// references that is circular. bash warns, and the assignment fails with
// status 1.
type errCircular struct {
	name string
}

// Error returns the warning of bash.
func (e *errCircular) Error() string {
	return "warning: " + e.name + ": circular name reference"
}
