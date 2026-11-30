package interp

// This file follows src/variables.rs and src/env.rs of brush-core: the
// variables of the shell, their attributes and their scopes.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
)

// variable is a variable of the shell. A scalar holds value. An indexed
// array holds idx, and an associative array holds assoc.
type variable struct {
	// kind is the kind of value.
	kind expand.Kind
	// value is the value of a scalar.
	value string
	// idx and assoc are the elements of an array.
	idx   *indexedArray
	assoc *assocArray
	// set is false for a variable that is declared and has no value, as
	// after export x, local x or declare -a x.
	set bool
	// exported marks the variable for the environment of a child.
	exported bool
	// readonly forbids a change of the value and unset.
	readonly bool
	// integer evaluates each value that is assigned as arithmetic, as
	// declare -i asks. lower and upper change the case of each value, as
	// declare -l and declare -u ask.
	integer, lower, upper bool
	// trace is declare -t, which hail records and does not use yet.
	trace bool
	// capcase is declare -c: each value that is assigned starts with an
	// uppercase letter, and the rest is lowercase.
	capcase bool
	// nameref is declare -n: the value is the name of another variable,
	// and the shell reads and assigns that variable in its place.
	nameref bool
	// dynamic is a variable whose value the shell computes each time it
	// is read, such as RANDOM. It is 0 for any other variable.
	dynamic dynamicVar
	// reached marks a readonly name reference with no value that a
	// declaration with a value reached, which takes att_invisible from it
	// in bash. declare +r then changes nothing.
	reached bool
	// propagate marks a variable of the assignments before a command that
	// an assignment before a special builtin changed, which outlives the
	// command in the POSIX mode (popTemp).
	propagate bool
	// noassign is the noassign attribute of bash, as FUNCNAME and GROUPS
	// have: an assignment does nothing, and is no error.
	noassign bool
	// localTo is the index of the scope of a function, plus 1, for a
	// variable of the assignments before eval or source that local made
	// a local of that function (see varStore.tempLocal). It is 0 for any
	// other variable.
	localTo int
	// fromEnv marks a local that was a variable of the assignments
	// before the call of its function (see varStore.tempLocal).
	fromEnv bool
	// unseen marks a variable that the shell computes, such as RANDOM,
	// that no expansion read and no assignment set yet. bash gives such a
	// variable its first value when a script reads it, so set does not
	// list it before, and declare -p lists it with no value.
	unseen bool
}

// clone returns a deep copy of the variable.
func (v *variable) clone() *variable {
	c := *v
	if v.idx != nil {
		c.idx = v.idx.clone()
	}
	if v.assoc != nil {
		c.assoc = v.assoc.clone()
	}
	return &c
}

// scalar returns the value of a scalar, or the element 0 of an array, as
// $x gives it.
func (v *variable) scalar() (string, bool) {
	if !v.set {
		return "", false
	}
	switch v.kind {
	case expand.Indexed:
		return v.idx.get(0)
	case expand.Associative:
		return v.assoc.get("0")
	}
	return v.value, true
}

// Kind returns the kind of value. It implements [expand.Var].
func (v *variable) Kind() expand.Kind {
	return v.kind
}

// IsSet reports whether the variable has a value. It implements
// [expand.Var].
func (v *variable) IsSet() bool {
	return v.set
}

// Index returns the element at the index i. A scalar is an array with the
// one element 0. It implements [expand.Var].
func (v *variable) Index(i int64) (string, bool, bool) {
	if !v.set {
		// A negative index counts back past the start of an array that
		// has no value, as in bash.
		return "", false, i < 0 && v.kind == expand.Indexed
	}
	switch v.kind {
	case expand.Indexed:
		i, ok := v.idx.resolve(i)
		if !ok {
			return "", false, true
		}
		s, ok := v.idx.get(i)
		return s, ok, false
	case expand.Associative:
		s, ok := v.assoc.get(strconv.FormatInt(i, 10))
		return s, ok, false
	}
	if i == 0 || i == -1 {
		return v.value, true, false
	}
	return "", false, i < -1
}

// Key returns the element at the key k. It implements [expand.Var].
func (v *variable) Key(k string) (string, bool) {
	if !v.set {
		return "", false
	}
	if v.kind == expand.Associative {
		return v.assoc.get(k)
	}
	i, err := strconv.ParseInt(k, 10, 64)
	if err != nil {
		return "", false
	}
	s, ok, _ := v.Index(i)
	return s, ok
}

// Keys returns the indices or the keys, in order. It implements
// [expand.Var].
func (v *variable) Keys() []string {
	if !v.set {
		return nil
	}
	switch v.kind {
	case expand.Indexed:
		return v.idx.keyStrings()
	case expand.Associative:
		return v.assoc.keys()
	}
	return []string{"0"}
}

// Len returns the number of values, as len(Values()) does, without a
// copy of them. It implements [expand.Counter].
func (v *variable) Len() int {
	if !v.set {
		return 0
	}
	switch v.kind {
	case expand.Indexed:
		return len(v.idx.vals)
	case expand.Associative:
		return len(v.assoc.vals)
	}
	return 1
}

// Values returns the values, in order. It implements [expand.Var].
func (v *variable) Values() []string {
	if !v.set {
		return nil
	}
	switch v.kind {
	case expand.Indexed:
		return slices.Clone(v.idx.vals)
	case expand.Associative:
		return v.assoc.values()
	}
	return []string{v.value}
}

// Attrs returns the letters of the attributes, in the order of bash. It
// implements [expand.Var].
func (v *variable) Attrs() string {
	var b []byte
	switch v.kind {
	case expand.Indexed:
		b = append(b, 'a')
	case expand.Associative:
		b = append(b, 'A')
	}
	for _, f := range []struct {
		on bool
		c  byte
	}{
		{v.integer, 'i'}, {v.nameref, 'n'}, {v.readonly, 'r'}, {v.trace, 't'}, {v.exported, 'x'},
		{v.capcase, 'c'}, {v.lower, 'l'}, {v.upper, 'u'},
	} {
		if f.on {
			b = append(b, f.c)
		}
	}
	return string(b)
}

// makeIndexed turns the variable into an indexed array. A scalar that is
// set becomes its element 0.
func (v *variable) makeIndexed() {
	if v.kind == expand.Indexed {
		return
	}
	v.idx = &indexedArray{}
	if v.kind == expand.Scalar && v.set {
		v.idx.set(0, v.value)
	}
	v.kind, v.value = expand.Indexed, ""
}

// makeAssoc turns the variable into an associative array. A scalar that
// is set becomes its element "0".
func (v *variable) makeAssoc() {
	if v.kind == expand.Associative {
		return
	}
	// bash converts a variable with a table of the default size, and
	// makes a new one with a larger table. hail cannot tell a new
	// variable from one that was declared and has no value and no
	// attribute, as after declare x.
	if *v == (variable{}) {
		v.assoc = newAssocArray()
	} else {
		v.assoc = newAssocArraySize(defaultBuckets)
	}
	if v.kind == expand.Scalar && v.set {
		v.assoc.set("0", v.value)
	}
	v.kind, v.value = expand.Associative, ""
}

// setScalar sets the value of a scalar, or the element 0 of an array, as
// x=value does.
func (v *variable) setScalar(value string) {
	switch v.kind {
	case expand.Indexed:
		v.idx.set(0, value)
	case expand.Associative:
		v.assoc.set("0", value)
	default:
		v.value = value
	}
	v.set = true
}

// clear removes every element of an array, and keeps it set, as a=()
// does.
func (v *variable) clear() {
	switch v.kind {
	case expand.Indexed:
		v.idx = &indexedArray{}
	case expand.Associative:
		// bash makes a new table of the size of the old one.
		v.assoc = newAssocArraySize(v.assoc.nbuckets())
	}
	v.set = true
}

// scope holds the variables of one level: the global level, a function, or
// the assignments before one command.
type scope struct {
	vars map[string]*variable
	// local is true for the scope of a function, where local creates its
	// variables. The scope of the assignments before a command is not
	// local.
	local bool
	// env tells what the assignments of a scope that is not local come
	// before: a function, eval or source, or another command.
	env scopeEnv
}

// scopeEnv is the kind of command that the assignments of a scope come
// before. bash merges the assignments before a function into the scope of
// the function (VC_FUNCENV), and makes those before eval and source a scope
// of their own (VC_BLTNENV). The assignments before any other command stay
// in temporary_env.
type scopeEnv int

// The kinds of scopeEnv.
const (
	envCommand scopeEnv = iota
	envFunc
	envBuiltin
)

// varStore holds the scopes of the variables. scopes[0] is the global
// scope. Lookup starts at the last scope, which gives the dynamic scope of
// bash: a function sees the locals of its caller.
type varStore struct {
	scopes []*scope
}

// newVarStore returns a store with an empty global scope.
func newVarStore() *varStore {
	return &varStore{scopes: []*scope{{vars: make(map[string]*variable)}}}
}

// clone returns a deep copy of the store, for a subshell.
func (vs *varStore) clone() *varStore {
	c := &varStore{scopes: make([]*scope, len(vs.scopes))}
	for i, sc := range vs.scopes {
		m := make(map[string]*variable, len(sc.vars))
		for k, v := range sc.vars {
			m[k] = v.clone()
		}
		c.scopes[i] = &scope{vars: m, local: sc.local, env: sc.env}
	}
	return c
}

// push adds a scope. local is true for the scope of a function.
func (vs *varStore) push(local bool) {
	vs.scopes = append(vs.scopes, &scope{vars: make(map[string]*variable), local: local})
}

// pop drops the last scope.
func (vs *varStore) pop() {
	vs.scopes = vs.scopes[:len(vs.scopes)-1]
}

// lookupRaw returns the variable name of the innermost scope that holds
// it, or nil. It does not follow a name reference.
func (vs *varStore) lookupRaw(name string) *variable {
	v, _ := vs.lookupBelow(name, len(vs.scopes))
	return v
}

// lookupBelow returns the variable name of the innermost scope below the
// scope at index below that holds it, and the index of that scope, or nil
// and -1.
func (vs *varStore) lookupBelow(name string, below int) (*variable, int) {
	for i := below - 1; i >= 0; i-- {
		if v, ok := vs.scopes[i].vars[name]; ok {
			return v, i
		}
	}
	return nil, -1
}

// maxNameRefs is the longest chain of name references that the shell
// follows, as NAMEREF_MAX of bash.
const maxNameRefs = 8

// ref follows the chain of name references from name, and returns the name
// at its end. That name can name an element, as in a[1]. ref returns name
// itself when it is no name reference, and false when the chain is
// circular.
func (vs *varStore) ref(name string) (string, bool) {
	target, _, ok := vs.resolve(name)
	return target, ok
}

// resolve follows the chain of name references from name, as ref does, and
// also returns the variable at its end, or nil when there is none or when
// the chain ends at an element. A reference to its own name, as local -n
// x=x makes in a function, refers to the variable of that name in an outer
// scope, as in bash.
func (vs *varStore) resolve(name string) (string, *variable, bool) {
	below := len(vs.scopes)
	for range maxNameRefs + 1 {
		v, i := vs.lookupBelow(name, below)
		if v == nil || !v.nameref || !v.set || v.value == "" {
			return name, v, true
		}
		next := v.value
		if strings.IndexByte(next, '[') >= 0 {
			return next, nil, true
		}
		below = len(vs.scopes)
		if next == name {
			below = i
		}
		name = next
	}
	return "", nil, false
}

// lookup returns the variable name of the innermost scope that holds it,
// or nil. It follows name references, and returns nil for a chain that is
// circular or that ends at an element of an array.
func (vs *varStore) lookup(name string) *variable {
	_, v, _ := vs.resolve(name)
	return v
}

// get returns the value of the variable name, or its element 0, and
// whether it is set.
func (vs *varStore) get(name string) (string, bool) {
	v := vs.lookup(name)
	if v == nil {
		return "", false
	}
	return v.scalar()
}

// errReadonly is the error of a change to a readonly variable.
type errReadonly struct {
	name string
}

// Error returns the text that bash prints after its prefix.
func (e *errReadonly) Error() string {
	return e.name + ": readonly variable"
}

// set sets the value of the variable name in the innermost scope that holds
// it, or in the global scope, with no attribute applied. It returns the
// variable.
func (vs *varStore) set(name, value string) (*variable, error) {
	v := vs.declare(name)
	if v.readonly {
		return nil, &errReadonly{name: name}
	}
	v.setScalar(value)
	return v, nil
}

// setIn sets the variable name in the scope sc, as an assignment before a
// command or local does.
func (vs *varStore) setIn(sc *scope, name, value string, set bool) (*variable, error) {
	v, err := vs.declareIn(sc, name)
	if err != nil {
		return nil, err
	}
	if set {
		v.setScalar(value)
	}
	return v, nil
}

// declareIn returns the variable name of the scope sc, and creates it with
// no value when sc does not hold it. A new variable of a function that
// hides a readonly variable is an error, as in bash.
func (vs *varStore) declareIn(sc *scope, name string) (*variable, error) {
	if target, old, _ := vs.resolve(name); old != nil && old.readonly {
		// A local can hide a readonly local of a function that called
		// this one, as in bash, but not a readonly global.
		if _, i := vs.lookupBelow(target, len(vs.scopes)); i == 0 || !sc.local {
			return nil, &errReadonly{name: name}
		}
	}
	v, ok := sc.vars[name]
	if !ok {
		v = &variable{}
		sc.vars[name] = v
	}
	return v, nil
}

// declare returns the variable name, and creates it with no value in the
// global scope when no scope holds it. It follows name references. A chain
// that is circular, or that ends at an element, gives the variable name
// itself.
func (vs *varStore) declare(name string) *variable {
	target, v, ok := vs.resolve(name)
	if v != nil {
		return v
	}
	if !ok || strings.IndexByte(target, '[') >= 0 {
		target = name
		if v = vs.lookupRaw(name); v != nil {
			return v
		}
	}
	v = &variable{}
	vs.scopes[0].vars[target] = v
	return v
}

// unset removes the variable name from the innermost scope that holds it.
// A local variable of the function that runs stays declared, with no value
// and no attribute, so that it still hides the variable of its caller, as
// in bash.
func (vs *varStore) unset(name string) error {
	if target, ok := vs.ref(name); ok && strings.IndexByte(target, '[') < 0 {
		name = target
	}
	return vs.unsetRaw(name)
}

// unsetRaw removes the variable name as unset does, without following a
// name reference, as unset -n does.
func (vs *varStore) unsetRaw(name string) error {
	return vs.unbind(name, false, false)
}

// unsetLocal removes the variable name as unset does with shopt
// localvar_unset on: a local of any function that runs, not only of the
// innermost one, stays declared with no value, as in bash.
func (vs *varStore) unsetLocal(name string) error {
	if target, ok := vs.ref(name); ok && strings.IndexByte(target, '[') < 0 {
		name = target
	}
	return vs.unbind(name, false, true)
}

// unbindForce removes the variable name as unsetRaw does, even when it is
// readonly, as unbind_variable_noref of bash does for getopts.
func (vs *varStore) unbindForce(name string) {
	_ = vs.unbind(name, true, false)
}

// unbind removes the variable name as unsetRaw does. With force, a
// readonly variable goes too. With anyLocal, a local of any function stays
// declared with no value, as one of the innermost function does.
func (vs *varStore) unbind(name string, force, anyLocal bool) error {
	for i := len(vs.scopes) - 1; i >= 0; i-- {
		v, ok := vs.scopes[i].vars[name]
		if !ok {
			continue
		}
		if v.readonly && !force {
			return &errReadonly{name: name}
		}
		owner := -1
		switch {
		case vs.scopes[i].local:
			owner = i
		case v.localTo > 0:
			owner = v.localTo - 1
		}
		if owner >= 0 && (anyLocal || owner == vs.localIndex()) {
			// A local that hides an assignment before the call of the
			// function keeps the export attribute that it took from it,
			// as in bash.
			_, j := vs.lookupBelow(name, i)
			exported := v.exported && (v.fromEnv || j > 0 && !vs.scopes[j].local)
			vs.scopes[i].vars[name] = &variable{exported: exported, localTo: v.localTo, fromEnv: v.fromEnv}
			return nil
		}
		delete(vs.scopes[i].vars, name)
		return nil
	}
	return nil
}

// remove removes the variable name from the innermost scope that holds it,
// even when it is readonly, as unbind_variable_noref of bash does.
func (vs *varStore) remove(name string) {
	if _, i := vs.lookupBelow(name, len(vs.scopes)); i >= 0 {
		delete(vs.scopes[i].vars, name)
	}
}

// inTemp reports whether the variable name that a lookup finds is one of
// the assignments before a command, in a scope that is not local and not
// global.
func (vs *varStore) inTemp(name string) bool {
	_, i := vs.lookupBelow(name, len(vs.scopes))
	return i > 0 && !vs.scopes[i].local
}

// commandTemp returns the variable name of the assignments before the
// command that runs, as in x=1 export x, or nil.
func (vs *varStore) commandTemp(name string) *variable {
	n := len(vs.scopes) - 1
	if top := vs.scopes[n]; n > 0 && !top.local {
		return top.vars[name]
	}
	return nil
}

// bindBelowTemp returns the variable name that a lookup finds below the
// scope of the assignments before the command that runs, and creates it in
// the global scope when there is none, as bind_variable of bash does when
// export or readonly gets the name of such an assignment.
func (vs *varStore) bindBelowTemp(name string) *variable {
	if v, _ := vs.lookupBelow(name, len(vs.scopes)-1); v != nil {
		return v
	}
	v := &variable{}
	vs.scopes[0].vars[name] = v
	return v
}

// localIndex returns the index of the innermost scope of a function, or
// -1 outside a function.
func (vs *varStore) localIndex() int {
	for i := len(vs.scopes) - 1; i > 0; i-- {
		if vs.scopes[i].local {
			return i
		}
	}
	return -1
}

// tempLocal returns the variable name of the assignments before a
// command that local makes a local of the function that runs, as
// make_local_variable of bash does, or nil. A variable of the assignments
// before the call of the function moves to the scope of the function. A
// variable of the assignments before eval or source in the function stays
// in its scope, and becomes a local of the function there: after the
// eval, the local of the function before it is back. Any other variable
// gives nil, and local makes a new one.
func (vs *varStore) tempLocal(name string) *variable {
	l := vs.localIndex()
	if l < 0 {
		return nil
	}
	v, i := vs.lookupBelow(name, len(vs.scopes))
	switch {
	case v == nil:
		return nil
	case i > l && vs.scopes[i].env == envBuiltin:
		v.localTo = l + 1
		return v
	case i == l-1 && vs.scopes[i].env == envFunc:
		delete(vs.scopes[i].vars, name)
		vs.scopes[l].vars[name] = v
		v.fromEnv = true
		return v
	}
	return nil
}

// localScope returns the innermost scope of a function, or nil outside a
// function.
func (vs *varStore) localScope() *scope {
	for i := len(vs.scopes) - 1; i > 0; i-- {
		if vs.scopes[i].local {
			return vs.scopes[i]
		}
	}
	return nil
}

// visible returns the variables that a lookup finds, by name: each name with
// the variable of its innermost scope.
func (vs *varStore) visible() map[string]*variable {
	m := make(map[string]*variable)
	for _, sc := range vs.scopes {
		for k, v := range sc.vars {
			m[k] = v
		}
	}
	return m
}

// environ returns the exported scalars that are set, as "name=value"
// strings sorted by name, for the environment of a child. An array is not
// exported, as in bash.
func (vs *varStore) environ() []string {
	var env []string
	seen := make(map[string]bool)
	for i := len(vs.scopes) - 1; i >= 0; i-- {
		for k, v := range vs.scopes[i].vars {
			// A variable with no value, such as a local that was declared
			// or unset, does not hide the variable of an outer scope from
			// the environment, as in bash.
			if seen[k] || !v.set {
				continue
			}
			seen[k] = true
			if v.exported && v.kind == expand.Scalar {
				env = append(env, k+"="+v.value)
			}
		}
	}
	slices.Sort(env)
	return env
}

// validName reports whether s is a valid name of a variable: a letter or an
// underscore, then letters, digits and underscores.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
