package interp

// This file follows src/interp.rs and src/variables.rs of brush-core: the
// assignments of scalars, of elements and of arrays, with the attributes
// of declare.

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// assignVar sets the variable name to value, as name=value does, or adds
// value to it, as name+=value does. The variable is the one of the
// innermost scope that holds it, or a new global one.
func (s *Shell) assignVar(name, value string, appendTo bool) error {
	if base, index, ok := splitSubscript(name); ok {
		return s.assignElementText(base, index, value, appendTo)
	}
	if base, index, ok, err := s.refElementTarget(name); ok {
		if err != nil {
			return err
		}
		return s.assignElementText(base, index, value, appendTo)
	}
	if _, ok := s.vars.ref(name); !ok {
		return &errCircular{name: name}
	}
	s.warnSelfRef(name)
	return s.setValue(s.vars.declare(name), s.refTarget(name), value, appendTo)
}

// refTarget returns the name of the variable that name refers to through
// its chain of name references, or name itself. A message names that
// variable, as bash does, as in "foo: readonly variable" for ref=x with
// declare -n ref=foo.
func (s *Shell) refTarget(name string) string {
	if target, ok := s.vars.ref(name); ok && validName(target) {
		return target
	}
	return name
}

// warnSelfRef warns of an assignment through a name reference of a
// function that refers to its own name, as local -n v=v makes, which
// assigns the variable of that name in a scope around it. bash follows the
// reference until its limit.
func (s *Shell) warnSelfRef(name string) {
	if s.localSelfRef(name) {
		s.errorf("warning: %s: maximum nameref depth (%d) exceeded", name, maxNameRefs)
	}
}

// localSelfRef reports whether name is a name reference of the function
// that runs that refers to its own name, as local -n v=v makes.
func (s *Shell) localSelfRef(name string) bool {
	sc := s.vars.localScope()
	if sc == nil {
		return false
	}
	v := sc.vars[name]
	return v != nil && v.nameref && v.set && v.value == name
}

// assignElementText sets the element of the array base at the index text
// index, as base[index]=value does.
//
// The key of an associative array can be @ or *, as in bash 5.3. With
// shopt array_expand_once on, it is index as it is, with no expansion, as
// for the builtins that assign a name that they get, such as read.
func (s *Shell) assignElementText(base, index, value string, appendTo bool) error {
	if raw := s.vars.lookupRaw(base); raw != nil && raw.nameref && !raw.set {
		// An element of a name reference with no value is the element of
		// a variable with no name, as in bash.
		return &errInvalidRef{value: ""}
	}
	v := s.vars.lookup(base)
	assoc := v != nil && v.kind == expand.Associative
	if (index == "@" || index == "*") && !assoc {
		return &badSubscript{text: base + "[" + index + "]"}
	}
	key, err := s.elementKeyOnce(v, base, index, s.expandOnce())
	if err != nil {
		return err
	}
	return s.setKey(s.vars.declare(base), base, key, value, appendTo)
}

// setValue sets the value of v, or of its element 0 when it is an array,
// with the attributes of v.
func (s *Shell) setValue(v *variable, name, value string, appendTo bool) error {
	if v.readonly {
		return &errReadonly{name: name}
	}
	if v.noassign {
		return nil
	}
	v.unseen = false
	// A name reference checks the value before declare -i evaluates it,
	// as in bash.
	if v.nameref && !appendTo && !validRefName(value) {
		return &errInvalidRef{value: value}
	}
	old, _ := v.scalar()
	value, err := s.convert(v, old, value, appendTo)
	if err != nil {
		return err
	}
	if v.nameref && !validRefName(value) {
		return &errInvalidRef{value: value}
	}
	v.setScalar(value)
	if v.dynamic != dynNone {
		s.assigned(v)
	}
	if name == "PATH" {
		// A new PATH forgets the commands that hash remembers, as in bash.
		clear(s.hash)
	}
	if strings.HasPrefix(name, "HIST") {
		s.histAssigned(name)
	}
	if name == "IGNOREEOF" {
		// A value for IGNOREEOF turns ignoreeof on, as sv_ignoreeof of
		// bash does, and starts the count of ends of input again.
		s.opts.set["ignoreeof"] = true
		s.inter.eofs = 0
	}
	if name == "OPTIND" {
		s.optindSet()
	}
	if isLocaleVar(name) {
		s.localeChanged(name)
	}
	if name == "POSIXLY_CORRECT" {
		// A value turns the POSIX mode on, as sv_strict_posix of bash
		// does.
		s.posixVarChanged()
	}
	if name == "GLOBIGNORE" {
		s.ignoreOff = s.opts.on("privileged")
	}
	return nil
}

// convert returns the value that an assignment of value gives a variable
// with the attributes of v, after the value old: the value of the
// arithmetic with declare -i, in the case of declare -l or -u, and added
// to old with +=.
func (s *Shell) convert(v *variable, old, value string, appendTo bool) (string, error) {
	switch {
	case v.integer:
		n, err := arith.Eval(s, value)
		if err != nil {
			return "", err
		}
		if appendTo {
			o, err := arith.Eval(s, old)
			if err != nil {
				return "", err
			}
			n += o
		}
		value = strconv.FormatInt(n, 10)
	case appendTo:
		value = old + value
	}
	switch {
	case v.lower:
		value = strings.ToLower(value)
	case v.upper:
		value = strings.ToUpper(value)
	case v.capcase && value != "":
		value = strings.ToUpper(value[:1]) + strings.ToLower(value[1:])
	}
	return value, nil
}

// setKey sets the element of v at key: a decimal index of an indexed
// array, or a key. A scalar becomes an indexed array.
func (s *Shell) setKey(v *variable, name, key, value string, appendTo bool) error {
	if v.readonly {
		return &errReadonly{name: name}
	}
	if v.noassign {
		return nil
	}
	if v.dynamic == dynCmds {
		if err := s.restrictedHash(value); err != nil {
			// bash reports it, and the assignment does not fail.
			s.errorf("%s", err)
			return nil
		}
	}
	if v.dynamic == dynDirStack && v.kind == expand.Indexed {
		// An element of DIRSTACK is an entry of the directory stack, as
		// set_dirstack_element of bash sets it. Element 0, the working
		// directory, and an element past the stack stay as they are.
		if i, err := strconv.ParseInt(key, 10, 64); err == nil && i >= 1 && i <= int64(len(s.dirStack)) {
			s.dirStack[i-1] = value
		}
		s.updateDirStack()
		return nil
	}
	if v.dynamic == dynAliases && !validAliasName(key) {
		// bash reports a key that cannot be an alias, and the assignment
		// does not fail.
		s.errorf("`%s': invalid alias name", key)
		return nil
	}
	if v.kind == expand.Scalar {
		v.makeIndexed()
	}
	var old string
	var i int64
	if v.kind == expand.Associative {
		old, _ = v.assoc.get(key)
	} else {
		i, _ = strconv.ParseInt(key, 10, 64)
		old, _ = v.idx.get(i)
	}
	value, err := s.convert(v, old, value, appendTo)
	if err != nil {
		return err
	}
	if v.kind == expand.Associative {
		v.assoc.set(key, value)
	} else {
		v.idx.set(i, value)
	}
	v.set = true
	switch v.dynamic {
	case dynAliases:
		// An element of BASH_ALIASES is an alias, as in bash.
		s.aliases[key] = value
		s.refresh(v)
	case dynCmds:
		// An element of BASH_CMDS is a command that hash remembers.
		s.hash[key] = &hashEntry{path: value}
		s.refresh(v)
	}
	return nil
}

// badSubscript is the error of an index that counts back past the start
// of an array, or of an empty key.
type badSubscript struct {
	text string
}

// Error returns the text that bash prints after its prefix.
func (e *badSubscript) Error() string {
	return e.text + ": bad array subscript"
}

// elementKey expands the index text index of an element of v, as in
// a[index]=value: the key of an associative array, or the arithmetic of an
// indexed array, with a negative index counted back from the end.
func (s *Shell) elementKey(v *variable, name, index string) (string, error) {
	return s.elementKeyOnce(v, name, index, false)
}

// elementKeyOnce is elementKey. With once, the index does not expand: it
// is the key of an associative array as it is, and the arithmetic of an
// indexed array evaluates as it is, as with shopt array_expand_once on for
// the builtins that assign a name that they get, such as printf -v.
func (s *Shell) elementKeyOnce(v *variable, name, index string, once bool) (string, error) {
	cfg := s.expandConfig()
	if v != nil && v.kind == expand.Associative {
		key, err := index, error(nil)
		if !once {
			key, err = expand.Literal(cfg, index)
		}
		if err != nil {
			return "", err
		}
		if key == "" {
			return "", &badSubscript{text: name + "[" + index + "]"}
		}
		return key, nil
	}
	if index == "" || index == "@" || index == "*" {
		return "", &badSubscript{text: name + "[" + index + "]"}
	}
	var i int64
	var err error
	if once {
		// The subscript does not expand again, but its double quotes go,
		// as in bash, so a[" "] is a[0].
		i, err = arith.Eval(s, strings.ReplaceAll(index, `"`, ""))
	} else {
		i, err = expand.Arith(cfg, index)
	}
	if err != nil {
		return "", err
	}
	if i < 0 {
		if v == nil || v.kind == expand.Scalar && !v.set {
			return "", &badSubscript{text: name + "[" + index + "]"}
		}
		next := int64(1)
		if v.kind == expand.Indexed {
			next = v.idx.next()
		}
		if i += next; i < 0 {
			return "", &badSubscript{text: name + "[" + index + "]"}
		}
	}
	return strconv.FormatInt(i, 10), nil
}

// arrayValue is an element of the value of an array assignment, after
// expansion. key is set for an element of the form [key]=value.
type arrayValue struct {
	key    string
	hasKey bool
	value  string
	// appendTo is true for [key]+=value, which adds to the element.
	appendTo bool
	// arith is true when key is the expanded text of the index of an
	// element of an indexed array. The index evaluates as arithmetic
	// when setArray assigns the element.
	arith bool
	// text is the element as it was written, for a message.
	text string
}

// expandArray expands the elements of the value of an array assignment,
// such as (a "$b" [3]=c), for the variable v. An element with no key is
// split into fields, as a word of a command is. The key expands before
// the value. Every element expands before the variable changes, so
// a=(${a[@]} x) reads the old elements. The key of an indexed array is
// arithmetic, which setArray evaluates as it assigns each element, as
// assign_compound_array_list of bash does: in a=([0]=1+2 [a[0]]=x), the
// second index is 3.
//
// A bad element prints its error, and expandArray returns the elements
// before it with an *errBadElement. In a declaration builtin (decl), the
// message quotes an element that has no key, as bash does.
func (s *Shell) expandArray(v *variable, name string, elems []syntax.AssignmentArrayElement, decl bool) ([]arrayValue, error) {
	cfg := s.expandConfig()
	assoc := v != nil && v.kind == expand.Associative
	if assoc && len(elems) > 0 && elems[0].Key == nil && !isAssignmentText(elems[0].Value.Value) {
		return s.expandKeyValues(name, elems)
	}
	var out []arrayValue
	var bad error
	for _, el := range elems {
		if el.Key == nil && assoc {
			// bash skips an element with no key in an associative array
			// whose first element has a key.
			word := el.Value.Value
			if decl {
				word = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
			}
			s.errorf("%s: %s: must use subscript when assigning associative array", name, word)
			bad = &errBadElement{}
			continue
		}
		if el.Key == nil {
			fields, err := expand.Fields(cfg, el.Value.Value)
			if err != nil {
				return nil, err
			}
			for _, f := range fields {
				out = append(out, arrayValue{value: f})
			}
			continue
		}
		// bash reports an element with a bad key with the text of the
		// element, and assigns only the elements before it.
		op := "="
		if el.Append {
			op = "+="
		}
		text := "[" + el.Key.Value + "]" + op + el.Value.Value
		key, err := expand.Literal(cfg, el.Key.Value)
		if err != nil {
			return nil, err
		}
		value, err := expand.Assignment(cfg, el.Value.Value)
		if err != nil {
			return nil, err
		}
		if !assoc {
			switch el.Key.Value {
			case "":
				s.errorf("%s: bad array subscript", text)
				return out, &errBadElement{}
			case "@", "*":
				s.errorf("%s: cannot assign to non-numeric index", text)
				return out, &errBadElement{}
			}
		} else if key == "" {
			s.errorf("%s: bad array subscript", text)
			return out, &errBadElement{}
		}
		out = append(out, arrayValue{key: key, hasKey: true, value: value, appendTo: el.Append, text: text, arith: !assoc})
	}
	return out, bad
}

// errBadElement is the error of an element of an array assignment that
// bash rejects, as [*]=x of an indexed array. The message is printed
// already. The elements before it are assigned, and the error abandons the
// complete command, as in bash.
type errBadElement struct{}

// Error returns a text for a log. The shell printed the message.
func (*errBadElement) Error() string {
	return "bad element of an array"
}

// expandKeyValues expands the elements of the value of an assignment of
// an associative array whose first element has no key, as in
// (k1 v1 k2 v2), as bash 5.1 and later do. The words are keys and values
// in turn, and none is split into fields. An element with a key is a word
// like any other. An empty key prints an error, and its pair is skipped.
func (s *Shell) expandKeyValues(name string, elems []syntax.AssignmentArrayElement) ([]arrayValue, error) {
	cfg := s.expandConfig()
	words := make([]string, len(elems))
	for i, el := range elems {
		words[i] = el.Value.Value
		if el.Key != nil {
			op := "="
			if el.Append {
				op = "+="
			}
			words[i] = "[" + el.Key.Value + "]" + op + el.Value.Value
		}
	}
	var out []arrayValue
	for i := 0; i < len(words); i += 2 {
		key, err := expand.Literal(cfg, words[i])
		if err != nil {
			return nil, err
		}
		var value string
		if i+1 < len(words) {
			if value, err = expand.Assignment(cfg, words[i+1]); err != nil {
				return nil, err
			}
		}
		if key == "" {
			s.errorf("%s: bad array subscript", words[i])
			continue
		}
		out = append(out, arrayValue{key: key, hasKey: true, value: value})
	}
	return out, nil
}

// dropCtlesc returns the key of an element of an indexed array, after its
// first expansion, as its arithmetic expands it again. bash marks a quoted
// character inside a word with the byte \001 before it, CTLESC, and its
// second expansion reads a \001 in the key in the same way: it drops the
// \001 and keeps the character after it.
func dropCtlesc(key string) string {
	if strings.IndexByte(key, '\001') < 0 {
		return key
	}
	var b strings.Builder
	for i := 0; i < len(key); i++ {
		if key[i] == '\001' && i+1 < len(key) {
			i++
		}
		b.WriteByte(key[i])
	}
	return b.String()
}

// isAssignmentText reports whether text has the form of an assignment, a
// name and then "=" or "+=", as a word that bash marks W_ASSIGNMENT.
func isAssignmentText(text string) bool {
	i := strings.IndexByte(text, '=')
	if i <= 0 {
		return false
	}
	name := strings.TrimSuffix(text[:i], "+")
	if j := strings.IndexByte(name, '['); j > 0 && strings.HasSuffix(name, "]") {
		name = name[:j]
	}
	return validName(name)
}

// setArray gives v the elements values, as name=(...) does, or adds them
// with appendTo, as name+=(...) does. A scalar becomes an indexed array.
// An associative array takes [key]=value elements, or keys and values in
// turn, as in bash 5.1.
func (s *Shell) setArray(v *variable, name string, values []arrayValue, appendTo bool) error {
	if v.readonly {
		return &errReadonly{name: name}
	}
	if v.noassign {
		return nil
	}
	if v.kind == expand.Scalar {
		if !appendTo {
			v.set = false
		}
		v.makeIndexed()
	}
	// old is the table of an associative array before name=(...) empties
	// it. As in bash 5.1 and later, [key]+=value there adds to the value
	// of the key in that table, and not to the value that an element
	// before it gave, so that a=([k]=1 [k]+=2) gives the old value of k
	// and 2.
	var old *assocArray
	if !appendTo {
		if v.kind == expand.Associative {
			old = v.assoc
		}
		v.clear()
	}
	v.set = true
	if v.kind == expand.Associative {
		for i := 0; i < len(values); i++ {
			el := values[i]
			key, value := el.key, el.value
			if !el.hasKey {
				key, value = el.value, ""
				if i+1 < len(values) {
					i++
					value = values[i].value
				}
			}
			if el.appendTo && old != nil {
				prev, _ := old.get(key)
				v.assoc.set(key, prev)
			}
			if err := s.setKey(v, name, key, value, el.appendTo); err != nil {
				return err
			}
		}
		return nil
	}
	next, overflow := v.idx.next(), false
	for _, el := range values {
		i := next
		if !el.hasKey && overflow {
			return &badSubscript{text: name + "[" + strconv.FormatInt(math.MinInt64, 10) + "]"}
		}
		if el.hasKey {
			var err error
			if i, err = s.arrayIndex(el); err != nil {
				return err
			}
			if i < 0 {
				r, ok := v.idx.resolve(i)
				if !ok && el.text != "" {
					s.errorf("%s: bad array subscript", el.text)
					return &errBadElement{}
				}
				if !ok {
					return &badSubscript{text: name + "[" + el.key + "]"}
				}
				i = r
			}
		}
		if err := s.setKey(v, name, strconv.FormatInt(i, 10), el.value, el.appendTo); err != nil {
			return err
		}
		next, overflow = i+1, i == math.MaxInt64
	}
	return nil
}

// arrayIndex returns the index of the element el of an indexed array.
// The text of an index that expanded with the element expands again as
// arithmetic, as in bash, unless shopt array_expand_once is on.
func (s *Shell) arrayIndex(el arrayValue) (int64, error) {
	if !el.arith {
		i, _ := strconv.ParseInt(el.key, 10, 64)
		return i, nil
	}
	if s.expandOnce() {
		return arith.Eval(s, el.key)
	}
	return expand.Arith(s.expandConfig(), dropCtlesc(el.key))
}

// assignTo runs the assignment a on the variable that target returns. A
// scalar value goes to the variable, or to its element for a[i]=value. A
// value in parentheses gives an array. target creates the variable in the
// scope that the assignment belongs to.
func (s *Shell) assignTo(a *syntax.Assignment, target func(name string) (*variable, error)) error {
	name := a.Name.BaseName()
	if _, ok := s.vars.ref(name); !ok {
		return &errCircular{name: name}
	}
	switch value := a.Value.(type) {
	case *syntax.AssignmentValueArray:
		if _, _, ok := s.refElement(name); ok {
			// A list cannot go to the element that a name reference
			// refers to, and bash names the element.
			target, _ := s.vars.ref(name)
			return &errInvalidRef{value: target}
		}
		if _, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok {
			return &expand.MessageError{Msg: assignmentNameText(a) + ": cannot assign list to array member"}
		}
		values, err := s.expandArray(s.vars.lookup(name), name, value.Elements, false)
		if bad := (*errBadElement)(nil); errors.As(err, &bad) {
			v, terr := target(name)
			if terr != nil {
				return terr
			}
			if serr := s.setArray(v, s.refTarget(name), values, a.Append); serr != nil {
				return serr
			}
			return err
		}
		if ae := (*arith.Error)(nil); errors.As(err, &ae) && !a.Append {
			// bash empties the array before an element fails.
			if v, terr := target(name); terr == nil {
				_ = s.setArray(v, name, nil, false)
			}
		}
		if err != nil {
			return err
		}
		v, err := target(name)
		if err != nil {
			return err
		}
		s.traceAssignList(name+appendOp(a.Append), value)
		err = s.setArray(v, s.refTarget(name), values, a.Append)
		if ro := (*errReadonly)(nil); errors.As(err, &ro) {
			// bash names the name reference, as in r=(1) where r refers
			// to a readonly array.
			ro.name = name
		}
		return err
	case *syntax.AssignmentValueScalar:
		text, err := expand.AssignmentStatement(s.expandConfig(), value.Word.Value)
		if err != nil {
			return err
		}
		if el, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok {
			// An element of a name reference with no value, or of one
			// that refers to an element, is an element of no variable.
			if raw := s.vars.lookupRaw(name); raw != nil && raw.nameref && !raw.set {
				return &errInvalidRef{value: ""}
			}
			if _, _, ok := s.refElement(name); ok {
				target, _ := s.vars.ref(name)
				return &errInvalidRef{value: target}
			}
			key, err := s.elementKey(s.vars.lookup(name), name, el.Index)
			if err != nil {
				return err
			}
			v, err := target(name)
			if err != nil {
				return err
			}
			s.traceAssign(name+"["+key+"]"+appendOp(a.Append), text)
			return s.setKey(v, name, key, text, a.Append)
		}
		if base, index, ok, err := s.refElementTarget(name); ok {
			s.traceAssign(name+appendOp(a.Append), text)
			if err != nil {
				return err
			}
			return s.assignElementText(base, index, text, a.Append)
		}
		v, err := target(name)
		if err != nil {
			return err
		}
		s.traceAssign(name+appendOp(a.Append), text)
		s.warnSelfRef(name)
		if err := s.setValue(v, s.refTarget(name), text, a.Append); err != nil {
			return err
		}
		s.checkTraceFd(name, text)
	}
	return nil
}

// appendOp returns "+" for an assignment with +=, which set -x prints
// before its "=".
func appendOp(appendTo bool) string {
	if appendTo {
		return "+"
	}
	return ""
}

// assignmentNameText returns the target of an assignment as it was
// written, such as a[1].
func assignmentNameText(a *syntax.Assignment) string {
	if el, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok {
		return el.Name + "[" + el.Index + "]"
	}
	return a.Name.BaseName()
}

// traceArrayQuoted returns the elements of an array of a declaration
// builtin as set -x prints them: each value in single quotes.
func traceArrayQuoted(values []arrayValue) string {
	parts := make([]string, len(values))
	for i, v := range values {
		q := "'" + strings.ReplaceAll(v.value, "'", `'\''`) + "'"
		if v.hasKey {
			q = "['" + strings.ReplaceAll(v.key, "'", `'\''`) + "']=" + q
		}
		parts[i] = q
	}
	return strings.Join(parts, " ")
}
