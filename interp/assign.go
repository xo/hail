package interp

// This file follows src/interp.rs and src/variables.rs of brush-core: the
// assignments of scalars, of elements and of arrays, with the attributes
// of declare.

import (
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
	if base, index, ok := s.refElement(name); ok {
		return s.assignElementText(base, index, value, appendTo)
	}
	if _, ok := s.vars.ref(name); !ok {
		return &errCircular{name: name}
	}
	return s.setValue(s.vars.declare(name), name, value, appendTo)
}

// assignElementText sets the element of the array base at the index text
// index, as base[index]=value does.
func (s *Shell) assignElementText(base, index, value string, appendTo bool) error {
	if index == "@" || index == "*" {
		return &badSubscript{text: base + "[" + index + "]"}
	}
	key, err := s.elementKey(s.vars.lookup(base), base, index)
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
	old, _ := v.scalar()
	value, err := s.convert(v, old, value, appendTo)
	if err != nil {
		return err
	}
	if v.nameref && !validRefName(value) {
		return &expand.MessageError{Msg: "`" + value + "': invalid variable name for name reference"}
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
	cfg := s.expandConfig()
	if v != nil && v.kind == expand.Associative {
		key, err := expand.Literal(cfg, index)
		if err != nil {
			return "", err
		}
		if key == "" {
			return "", &badSubscript{text: name + "[" + index + "]"}
		}
		return key, nil
	}
	if index == "" {
		return "", &badSubscript{text: name + "[" + index + "]"}
	}
	i, err := expand.Arith(cfg, index)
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
}

// expandArray expands the elements of the value of an array assignment,
// such as (a "$b" [3]=c), for the variable v. An element with no key is
// split into fields, as a word of a command is. The key of an indexed
// array is arithmetic. Every element expands before the variable changes,
// so a=(${a[@]} x) reads the old elements.
func (s *Shell) expandArray(v *variable, name string, elems []syntax.AssignmentArrayElement) ([]arrayValue, error) {
	cfg := s.expandConfig()
	assoc := v != nil && v.kind == expand.Associative
	var out []arrayValue
	for _, el := range elems {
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
		value, err := expand.Assignment(cfg, el.Value.Value)
		if err != nil {
			return nil, err
		}
		key, err := expand.Literal(cfg, el.Key.Value)
		if err != nil {
			return nil, err
		}
		if !assoc {
			if el.Key.Value == "" {
				return nil, &badSubscript{text: name + "[" + el.Key.Value + "]"}
			}
			i, err := arith.Eval(s, key)
			if err != nil {
				return nil, err
			}
			key = strconv.FormatInt(i, 10)
		} else if key == "" {
			return nil, &badSubscript{text: name + "[" + el.Key.Value + "]"}
		}
		out = append(out, arrayValue{key: key, hasKey: true, value: value, appendTo: el.Append})
	}
	return out, nil
}

// setArray gives v the elements values, as name=(...) does, or adds them
// with appendTo, as name+=(...) does. A scalar becomes an indexed array.
// An associative array takes [key]=value elements, or keys and values in
// turn, as in bash 5.1.
func (s *Shell) setArray(v *variable, name string, values []arrayValue, appendTo bool) error {
	if v.readonly {
		return &errReadonly{name: name}
	}
	if v.kind == expand.Scalar {
		if !appendTo {
			v.set = false
		}
		v.makeIndexed()
	}
	if !appendTo {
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
			i, _ = strconv.ParseInt(el.key, 10, 64)
			if i < 0 {
				r, ok := v.idx.resolve(i)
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
			return &expand.MessageError{Msg: name + ": cannot assign list to array member"}
		}
		if _, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok {
			return &expand.MessageError{Msg: assignmentNameText(a) + ": cannot assign list to array member"}
		}
		values, err := s.expandArray(s.vars.lookup(name), name, value.Elements)
		if err != nil {
			return err
		}
		v, err := target(name)
		if err != nil {
			return err
		}
		s.traceAssign(name+appendOp(a.Append), "("+traceArray(values)+")")
		return s.setArray(v, name, values, a.Append)
	case *syntax.AssignmentValueScalar:
		text, err := expand.Assignment(s.expandConfig(), value.Word.Value)
		if err != nil {
			return err
		}
		if el, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok {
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
		if base, index, ok := s.refElement(name); ok {
			s.traceAssign(name+appendOp(a.Append), text)
			return s.assignElementText(base, index, text, a.Append)
		}
		v, err := target(name)
		if err != nil {
			return err
		}
		s.traceAssign(name+appendOp(a.Append), text)
		if err := s.setValue(v, name, text, a.Append); err != nil {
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

// traceArray returns the elements of an array assignment as set -x prints
// them.
func traceArray(values []arrayValue) string {
	parts := make([]string, len(values))
	for i, v := range values {
		if v.hasKey {
			parts[i] = "[" + v.key + "]=" + traceQuote(v.value)
			continue
		}
		parts[i] = traceQuote(v.value)
	}
	return strings.Join(parts, " ")
}
