package interp

// This file follows declare.rs, export.rs and readonly.rs of
// brush-builtins: declare, typeset, local, export and readonly, which set
// variables with attributes.
//
// -f and -F work on functions, and -n makes a name reference
// (nameref.go). A declaration follows a name reference, unless it changes
// the attribute -n itself.

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// declBuiltin is a declaration builtin. arrays holds, for each argument,
// the assignment of an array that the builtin expands itself, or nil. The
// builtin expands an array only once it knows its kind, so that the keys
// of declare -A a=([k]=v) are not arithmetic.
type declBuiltin func(s *Shell, args []string, arrays []*syntax.Assignment) (int, error)

// declarationBuiltins are the builtins whose arguments of the form
// name=value are assignments, which are not split into fields.
var declarationBuiltins map[string]declBuiltin

func init() {
	declarationBuiltins = map[string]declBuiltin{
		"declare":  builtinDeclare,
		"typeset":  builtinDeclare,
		"local":    builtinLocal,
		"export":   builtinExport,
		"readonly": builtinReadonly,
	}
}

// declSpec describes one of the declaration builtins.
type declSpec struct {
	// name is the name of the builtin, for messages.
	name string
	// flags holds the letters of the options that it takes.
	flags string
	// usage is its usage, after "name: usage: ".
	usage string
	// implied is the attribute that the builtin gives each name, 'x' for
	// export and 'r' for readonly, or 0.
	implied byte
	// local is true for local, which works only in a function.
	local bool
}

// declOpts holds the options of one call.
type declOpts struct {
	on, off map[byte]bool
}

// without returns a copy of the options without the option c.
func (o declOpts) without(c byte) declOpts {
	n := declOpts{on: maps.Clone(o.on), off: maps.Clone(o.off)}
	delete(n.on, c)
	delete(n.off, c)
	return n
}

// builtinDeclare is declare and typeset.
func builtinDeclare(s *Shell, args []string, arrays []*syntax.Assignment) (int, error) {
	spec := declSpec{name: args[0], flags: "aAcfFgiIlnprtux",
		usage: args[0] + " [-aAfFgiIlnrtux] [name[=value] ...] or " + args[0] + " -p [-aAfFilnrtux] [name ...]"}
	return s.declare(spec, args, arrays)
}

// builtinLocal is local.
func builtinLocal(s *Shell, args []string, arrays []*syntax.Assignment) (int, error) {
	if s.vars.localScope() == nil || s.funcDepth == 0 {
		s.errorf("local: can only be used in a function")
		return 1, nil
	}
	spec := declSpec{name: "local", flags: "aAcfFgiIlnprtux", usage: "local [option] name[=value] ...", local: true}
	return s.declare(spec, args, arrays)
}

// builtinExport is export.
func builtinExport(s *Shell, args []string, arrays []*syntax.Assignment) (int, error) {
	spec := declSpec{name: "export", flags: "aAfnp", usage: "export [-fn] [name[=value] ...] or export -p [-f]", implied: 'x'}
	return s.declare(spec, args, arrays)
}

// builtinReadonly is readonly.
func builtinReadonly(s *Shell, args []string, arrays []*syntax.Assignment) (int, error) {
	spec := declSpec{name: "readonly", flags: "aAfnp", usage: "readonly [-aAf] [name[=value] ...] or readonly -p", implied: 'r'}
	return s.declare(spec, args, arrays)
}

// declare runs a declaration builtin.
func (s *Shell) declare(spec declSpec, args []string, arrays []*syntax.Assignment) (int, error) {
	opts := declOpts{on: map[byte]bool{}, off: map[byte]bool{}}
	i := 1
	for ; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if len(a) < 2 || a[0] != '-' && a[0] != '+' || arrays != nil && arrays[i] != nil {
			break
		}
		if spec.local && a == "-" || spec.name == "export" && a[0] == '+' {
			// export takes no option with "+": such a word is a name.
			break
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			if strings.IndexByte(spec.flags, c) < 0 {
				return s.usageError(spec.name, string(a[0])+string(c), spec.usage), nil
			}
			if a[0] == '-' {
				opts.on[c] = true
			} else {
				opts.off[c] = true
			}
		}
	}
	if opts.on['f'] || opts.on['F'] {
		return s.declareFuncs(spec, opts, args[i:])
	}
	if spec.name == "readonly" {
		// bash takes -n for readonly, and it changes nothing.
		delete(opts.on, 'n')
		delete(opts.off, 'n')
	}
	if spec.name == "export" && opts.on['n'] {
		opts.on['n'], opts.off['x'] = false, true
	} else if spec.implied != 0 {
		opts.on[spec.implied] = true
	}
	names := args[i:]
	if len(names) == 0 {
		return s.listDeclared(spec, opts)
	}
	if (opts.on['p'] || opts.off['p']) && spec.implied == 0 {
		return s.printDeclared(spec, names)
	}
	// export -p and readonly -p with names give the names the attribute,
	// as without -p, as in bash.
	status := 0
	if opts.on['a'] && opts.on['A'] {
		// bash reports -a, and goes on with -A.
		s.errorf("%s: -a: invalid option", spec.name)
		opts.on['a'] = false
		status = 2
	}
	pre, err := s.expandDeclArrays(spec, opts, args, i, arrays)
	if err != nil {
		return s.declFailed(err)
	}
	for n, arg := range names {
		if spec.local && arg == "-" {
			// local - keeps the options of set, and the function puts them
			// back when it returns.
			if s.savedOpts == nil {
				saved := s.opts.clone()
				s.savedOpts = &saved
			}
			continue
		}
		values, hasPre := pre[i+n]
		st, err := s.declareOne(spec, opts, arg, values, hasPre)
		if err != nil {
			return st, err
		}
		if st != 0 {
			status = st
		}
		if st != 0 && spec.implied != 0 && s.opts.on("posix") && !strings.Contains(arg, "=") && !validName(arg) {
			// In the POSIX mode, export and readonly stop at the first name
			// that is not valid, as in bash.
			break
		}
	}
	return status, nil
}

// declareOne declares one name, with its value if it has one.
func (s *Shell) declareOne(spec declSpec, opts declOpts, arg string, pre []arrayValue, hasPre bool) (int, error) {
	var array *syntax.Assignment
	name, index, value, appendTo, hasValue, ok := parseDeclArg(arg)
	s.markRead(name)
	if s.expandOnce() {
		// With shopt array_expand_once on, the subscript of an associative
		// array ends at the first "]", as in declare a[x[y]=z.
		n, i, val, app, has, found := parseDeclArgFlat(arg)
		if v := s.vars.lookup(n); found && i != "" && v != nil && v.kind == expand.Associative {
			name, index, value, appendTo, hasValue, ok = n, i, val, app, has, found
		}
	}
	if i := strings.Index(arg, "[]"); i > 0 && validName(arg[:i]) && (len(arg) == i+2 || arg[i+2] == '=' || arg[i+2] == '+') {
		// An empty subscript is a bad one, as in bash.
		s.errorf("%s[]: bad array subscript", arg[:i])
		return 1, nil
	}
	if !ok || !validName(name) {
		s.markFatal(fatalAssign)
		switch {
		case spec.implied == 0 || hasValue:
			s.badAssign()
		case s.opts.on("posix") && s.declStatus == 0:
			// EX_UTILERROR of bash. EX_BADASSIGN wins over it.
			s.declStatus = 263
		}
		s.errorf("%s: `%s': not a valid identifier", spec.name, arg)
		return 1, nil
	}
	if spec.implied != 0 && index != "" {
		s.markFatal(fatalAssign)
		s.badAssign()
		s.errorf("%s: `%s[%s]': not a valid identifier", spec.name, name, index)
		return 1, nil
	}
	if (name == "BASH_SUBSHELL" || name == "LINENO") && !spec.local && s.vars.lookup(name) == nil {
		// bash computes the value of such a variable when declare finds
		// it, so that export -a BASH_SUBSHELL+=2 appends to its value.
		// hail gives it through Param, and declare needs it in the store.
		if value, ok := s.Param(name); ok {
			s.setVar(name, value)
		}
	}
	if v := s.vars.lookup(name); v != nil && v.unseen {
		// bash computes the value of a variable such as SECONDS when
		// declare, export or local finds it, and set lists it from then
		// on.
		s.refresh(v)
		v.unseen = false
	}
	if spec.name == "export" && opts.off['x'] && !hasValue && s.vars.lookup(name) == nil {
		// export -n creates no variable.
		return 0, nil
	}
	if opts.on['n'] && index != "" && !opts.on['a'] && !opts.on['A'] {
		s.errorf("%s: %s[%s]: reference variable cannot be an array", spec.name, name, index)
		return 1, nil
	}
	// refArray is a value in parentheses for a name reference, which bash
	// assigns as an array, and reports.
	refArray := false
	if opts.on['n'] {
		switch {
		case opts.on['a'] || opts.on['A']:
			// bash keeps the array, and makes no name reference.
			opts = opts.without('n')
		case hasPre:
			s.errorf("%s: %s: reference variable cannot be an array", spec.name, name)
			opts, refArray = opts.without('n'), true
		case hasValue && !appendTo && value != "" && !validRefName(value):
			// bash checks the value before it makes the variable.
			s.badAssign()
			s.errorf("%s: `%s': invalid variable name for name reference", spec.name, value)
			return 1, nil
		case hasValue && !appendTo && opts.on['i']:
			// declare -i evaluates the value, and a number is no name, so
			// the assignment fails, with no message, as in bash.
			return 1, nil
		case hasValue && selfRef(name, value) && s.funcDepth == 0:
			s.badAssign()
			s.errorf("%s: %s: nameref variable self references not allowed", spec.name, name)
			return 1, nil
		case hasValue && selfRef(name, value):
			// In a function, bash warns twice, and the reference refers
			// to the variable of the same name in a scope around it.
			s.errorf("%s: warning: %s: circular name reference", spec.name, name)
			s.errorf("warning: %s: circular name reference", name)
		}
	}
	if opts.off['n'] && !opts.on['n'] {
		// A readonly name reference with a value keeps its attribute, as
		// in ksh93 and bash.
		if raw := s.vars.lookupRaw(name); raw != nil && raw.nameref && raw.readonly && raw.set && raw.value != "" {
			s.errorf("%s: %s: readonly variable", spec.name, name)
			return 1, nil
		}
	}
	if opts.off['n'] && hasValue && index == "" && !opts.on['n'] {
		// declare +n ref=value assigns the value to the variable that ref
		// refers to, and then takes the attribute from ref, as in bash.
		if raw := s.vars.lookupRaw(name); raw != nil && raw.nameref && raw.set {
			if target, ok := s.vars.ref(name); ok && target != name {
				// The other attributes go to the variable that ref refers
				// to, before the value.
				if tv := s.vars.declare(target); !tv.readonly && validName(target) {
					applyAttrs(tv, opts.without('n'))
				}
				if err := s.assignVar(target, value, appendTo); err != nil {
					return s.declFailed(err)
				}
				raw.nameref = false
				return 0, nil
			}
		}
	}
	if hasValue && !opts.on['n'] && !opts.off['n'] {
		switch raw := s.vars.lookupRaw(name); {
		case raw == nil || !raw.nameref:
		case index != "":
			// An element of a name reference makes it an array, which
			// is no name reference, as in bash.
			s.dropRef(name)
		case raw.set && spec.implied == 0:
			// A name reference to an element assigns the element, as
			// declare_build_newname of bash does.
			if target, ok := s.vars.ref(name); ok {
				if base, idx, sub := splitSubscript(target); sub && validName(base) {
					s.dropRef(base)
					name, index = base, idx
				}
			}
		}
	}
	if spec.implied != 0 && opts.on['a'] && !opts.on['A'] && hasValue && !hasPre && !isCompound(value) && index == "" && s.funcDepth > 0 {
		if done, st, err := s.exportArrayPastLocal(spec, name, value, appendTo); done {
			return st, err
		}
	}
	var v *variable
	if tv := s.vars.commandTemp(name); tv != nil && tv.kind == expand.Scalar && index == "" &&
		(spec.implied != 0 || s.funcDepth == 0 || opts.on['g']) {
		// A declaration of a variable of the assignments before it, as in
		// x=1 export x, declares the variable that it hides, with its value
		// and its export attribute, as set_var_attribute of bash does.
		v = s.vars.bindBelowTemp(name)
		if !v.readonly {
			if !hasValue && v.kind == expand.Scalar {
				v.value, v.set = tv.value, tv.set
			}
			v.exported = v.exported || tv.exported
		}
	}
	if v == nil && opts.on['g'] && index != "" && hasValue {
		// declare -g name[i]=value assigns the element of the variable
		// that a lookup finds, even a local one, as in bash.
		v = s.vars.lookup(name)
	}
	existed := v != nil || s.vars.lookup(name) != nil
	if v == nil {
		var err error
		if v, err = s.declTarget(spec, opts, name); err != nil {
			if hasPre && s.funcDepth > 0 && len(s.frames) > 0 {
				// bash finds the error first as it expands an array in
				// parentheses (readonlyArray).
				s.errorf("%s%s", s.prevCmdPrefix(), err.Error())
			}
			s.errorf("%s: %s", spec.name, err.Error())
			if inv := (*errInvalidRef)(nil); errors.As(err, &inv) {
				// export and readonly of a reference to an element fail
				// with status 0, as in bash.
				return 0, nil
			}
			return 1, nil
		}
	}
	if opts.on['n'] {
		// bash checks the value of += only after it joins it to the old
		// value.
		if st, ok := s.checkNameRef(spec, v, name, value, hasValue && !appendTo); !ok {
			return st, nil
		}
		// As in ksh93, the attribute of a name reference turns off -i,
		// -l, -u and -c.
		v.integer, v.lower, v.upper, v.capcase = false, false, false, false
	}
	if v.readonly && v.nameref && !v.set && opts.off['r'] && !hasValue && spec.implied == 0 && v.reached {
		// +r follows a name reference with no value to nothing, and
		// changes nothing, once a declaration with a value reached it, as
		// in bash.
		return 0, nil
	}
	if v.readonly && v.nameref && !v.set && hasValue && spec.implied == 0 {
		v.reached = true
	}
	if v.readonly && (hasValue || opts.off['r'] || spec.implied == 0 && (opts.on['a'] || opts.on['A'] || opts.off['a'] || opts.off['A'])) {
		if hasPre {
			return s.readonlyArray(spec, opts, name)
		}
		if spec.implied == 0 {
			// A change of an attribute names the variable at the end of
			// a chain of name references, and an assignment names the
			// name as written, as in bash.
			msgName := name
			if !hasValue {
				msgName = s.refTarget(name)
			}
			s.badAssign()
			s.errorf("%s: %s: readonly variable", spec.name, msgName)
			return 1, nil
		}
		// export and readonly report the variable as an assignment does,
		// and export still exports it. With -a and a quoted array, they
		// name themselves.
		s.markFatal(fatalAssign)
		s.badAssign()
		if opts.on['a'] || opts.on['A'] {
			s.errorf("%s: %s: readonly variable", spec.name, name)
		} else {
			s.errorf("%s: readonly variable", name)
		}
		if spec.implied == 'x' && opts.on['x'] {
			v.exported = true
		}
		return 1, nil
	}
	if opts.off['a'] && v.kind == expand.Indexed || opts.off['A'] && v.kind == expand.Associative {
		s.errorf("%s: %s: cannot destroy array variables in this way", spec.name, name)
		return 1, nil
	}
	if !hasPre && hasValue && isCompound(value) && index != "" && !opts.on['a'] && !opts.on['A'] && !existed && s.funcDepth == 0 {
		// A quoted value in parentheses for an element of a new variable
		// is the value of the element, as in bash, which warns.
		s.errorf("warning: %s: quoted compound array assignment deprecated", arg)
	}
	if !hasPre && hasValue && isCompound(value) &&
		(opts.on['a'] || opts.on['A'] || spec.implied == 0 && index == "" && v.kind != expand.Scalar) {
		// export and readonly read a quoted value in parentheses as an
		// array only with -a or -A, as in bash.
		// A value in parentheses for an element sets the whole array.
		index = ""
		// A quoted value in parentheses is the value of an array, read
		// when the builtin runs.
		if array = s.parseCompound(name, value, appendTo); array == nil {
			s.markFatal(fatalAssign)
			s.badAssign()
			s.errorf("%s: `%s': not a valid identifier", spec.name, arg)
			return 1, nil
		}
	}
	convert := hasValue || spec.implied == 0
	switch {
	case !convert:
		// export -a and readonly -a with no value change no kind.
	case opts.on['A']:
		if v.kind == expand.Indexed {
			if spec.implied == 'x' && opts.on['x'] {
				v.exported = true
			}
			return s.convertFailed(spec, name, "indexed to associative", hasPre || array != nil)
		}
		// An array is never a name reference.
		v.makeAssoc()
		v.nameref = false
	case opts.on['a'] || (hasPre || array != nil || index != "") && v.kind == expand.Scalar:
		if v.kind == expand.Associative {
			// export still exports the variable, as in bash.
			if spec.implied == 'x' && opts.on['x'] {
				v.exported = true
			}
			return s.convertFailed(spec, name, "associative to indexed", opts.on['a'] && (hasPre || array != nil))
		}
		// A variable that the shell computes, such as RANDOM, keeps its
		// value as element 0, as in bash.
		s.refresh(v)
		v.makeIndexed()
		v.nameref = false
	}
	// emptyRef is a name reference with no value, which bash treats as a
	// new variable, and removes when the value does not fit it.
	emptyRef := v.nameref && !v.set
	applyAttrs(v, opts)
	if hasValue && appendTo && index == "" && array == nil && !hasPre && v.nameref {
		if old, _ := v.scalar(); selfRef(name, old+value) {
			if s.funcDepth == 0 {
				s.errorf("%s: nameref variable self references not allowed", name)
				return 1, nil
			}
			s.errorf("warning: %s: circular name reference", name)
		}
	}
	if hasValue {
		if err := s.declValue(spec, v, name, index, value, appendTo, array, pre, hasPre); err != nil {
			if inv := (*errInvalidRef)(nil); errors.As(err, &inv) {
				if s.funcDepth > 0 && spec.implied == 0 {
					// A local name reference reports the value as declare
					// -n does, as in bash.
					s.errorf("%s: `%s': invalid variable name for name reference", spec.name, inv.value)
				} else {
					s.errorf("%s: %s", spec.name, err.Error())
				}
				// A local of a function stays, as bash finds it and does
				// not create it.
				if emptyRef && !opts.on['n'] && (s.funcDepth == 0 || spec.implied != 0 || opts.on['g']) {
					s.vars.remove(name)
				}
				return 1, nil
			}
			return s.declFailed(err)
		}
	}
	if opts.on['r'] {
		v.readonly = true
	}
	// set -a outranks declare +x, but not export -n, as in bash. A value
	// in parentheses exports the array only without -a and -A, and only
	// for a variable that is not local, as bash does.
	local := spec.implied == 0 && s.funcDepth > 0 && !opts.on['g']
	compound := hasPre || array != nil
	if hasValue && s.opts.on("allexport") && !(opts.off['x'] && spec.name == "export") &&
		(!compound || !opts.on['a'] && !opts.on['A'] && !local) {
		v.exported = true
	}
	if name == "OPTIND" && spec.implied == 0 {
		// declare, local and typeset of OPTIND tell getopts, with a value
		// or without one, as in bash.
		s.optindSet()
	}
	if refArray {
		return 1, nil
	}
	return 0, nil
}

// exportArrayPastLocal runs export -a or readonly -a with the value value
// in a function, when a local variable hides the global name. bash runs it
// as declare -g -a with the attribute. That makes the global variable an
// array with the attribute, with no element when it is new. The value goes
// to element 0 of the local variable, which a lookup finds, and the local
// variable takes the attribute too. done is false when no local variable
// hides the global one.
func (s *Shell) exportArrayPastLocal(spec declSpec, name, value string, appendTo bool) (done bool, status int, err error) {
	local := s.vars.lookup(name)
	if local == nil || local == s.vars.scopes[0].vars[name] || local.nameref {
		return false, 0, nil
	}
	g := s.vars.scopes[0].vars[name]
	if g == nil {
		if g, err = s.vars.declareIn(s.vars.scopes[0], name); err != nil {
			status, err = s.declFailed(err)
			return true, status, err
		}
	}
	if g.readonly {
		return false, 0, nil
	}
	g.makeIndexed()
	g.set = true
	setAttr := func(v *variable) {
		switch spec.implied {
		case 'x':
			v.exported = true
		case 'r':
			v.readonly = true
		}
	}
	setAttr(g)
	if err := s.assignElementText(name, "0", value, appendTo); err != nil {
		status, err = s.declFailed(err)
		return true, status, err
	}
	setAttr(local)
	return true, 0, nil
}

// badAssign records an error of an assignment in a declaration builtin,
// for which bash returns EX_BADASSIGN, 260 (declStatus).
func (s *Shell) badAssign() {
	s.declStatus = 260
}

// declTarget returns the variable that a declaration of name changes: a
// variable of the function for local, and for declare in a function
// without -g, and otherwise the variable that a lookup finds, or a new
// global one.
func (s *Shell) declTarget(spec declSpec, opts declOpts, name string) (*variable, error) {
	if !opts.on['n'] && !opts.off['n'] {
		// A declaration of a name reference declares the variable that it
		// refers to, when the reference is in the scope that the
		// declaration changes.
		var raw *variable
		local := false
		switch sc := s.vars.localScope(); {
		case spec.implied == 0 && !opts.on['g'] && sc != nil && s.funcDepth > 0:
			raw, local = sc.vars[name], true
		case opts.on['g']:
			raw = s.vars.scopes[0].vars[name]
		default:
			raw = s.vars.lookupRaw(name)
		}
		if raw != nil && raw.nameref && raw.set {
			target, ok := s.vars.ref(name)
			if opts.on['g'] {
				// -g follows the global name reference, not a local one
				// of the same name.
				target, ok = raw.value, true
			}
			if ok && target != name {
				if base, _, sub := splitSubscript(target); sub {
					// export and readonly refuse a reference to an element.
					// declare makes its array an array, as for declare
					// a[0], as in bash.
					if spec.implied != 0 {
						return nil, &errInvalidRef{value: target}
					}
					v := s.vars.declare(base)
					if v.kind == expand.Scalar && !v.readonly && !opts.on['A'] {
						v.makeIndexed()
					}
					return v, nil
				}
				switch {
				case !validName(target):
				case local || opts.on['g']:
					// In a function, declare makes the variable that the
					// reference refers to a local one, as
					// declare_transform_name of bash does. -g makes it a
					// global one.
					name = target
				default:
					return s.vars.declare(target), nil
				}
			}
		}
	}
	if spec.implied == 0 && !opts.on['g'] {
		if sc := s.vars.localScope(); sc != nil && s.funcDepth > 0 {
			if v := s.vars.tempLocal(name); v != nil {
				return v, nil
			}
			outer := s.vars.lookup(name)
			_, exists := sc.vars[name]
			temp := s.vars.inTemp(name)
			v, err := s.vars.declareIn(sc, name)
			switch {
			case err != nil || exists || outer == nil:
			case opts.on['I'] || s.opts.shopt["localvar_inherit"]:
				// -I gives the new local the value and the attributes of
				// the variable that it hides, but not -n.
				*v = *outer.clone()
				v.readonly, v.nameref = false, false
			default:
				// A local takes the export attribute of the variable that
				// it hides, and the value of a variable of the assignments
				// before the call of the function, as in bash.
				v.exported = outer.exported
				if temp && outer.kind == expand.Scalar {
					v.value, v.set = outer.value, outer.set
				}
			}
			return v, err
		}
	}
	if opts.on['g'] {
		if v, ok := s.vars.scopes[0].vars[name]; ok {
			return v, nil
		}
		return s.vars.declareIn(s.vars.scopes[0], name)
	}
	if opts.on['n'] || opts.off['n'] {
		if v := s.vars.lookupRaw(name); v != nil {
			return v, nil
		}
		return s.vars.declareIn(s.vars.scopes[0], name)
	}
	return s.vars.declare(name), nil
}

// checkNameRef checks that the variable v can become the name reference
// name, as declare -n asks, with the value value when hasValue is true.
// It prints the error of bash and returns false when it cannot.
func (s *Shell) checkNameRef(spec declSpec, v *variable, name, value string, hasValue bool) (int, bool) {
	if v.kind != expand.Scalar {
		s.errorf("%s: %s: reference variable cannot be an array", spec.name, name)
		return 1, false
	}
	if hasValue && value == "" {
		// bash finds an empty value as it assigns it.
		s.errorf("%s: `': not a valid identifier", spec.name)
		return 1, false
	}
	check := value
	if !hasValue && v.set && !v.nameref {
		check = v.value
	}
	if (hasValue || v.set && !v.nameref) && !validRefName(check) {
		s.errorf("%s: `%s': invalid variable name for name reference", spec.name, check)
		return 1, false
	}
	if v.readonly {
		// An existing readonly variable cannot become a name reference.
		s.errorf("%s: %s: readonly variable", spec.name, name)
		return 1, false
	}
	return 0, true
}

// readonlyArray reports the assignment of an array in parentheses, as in
// declare r=(1), to the readonly variable name. bash makes the assignment
// as it expands the words, before the builtin runs. The error abandons the
// complete command. In a function, it names the command that ran before,
// as in bash (prevCmdPrefix).
// declare in a function reports it a second time, and goes on.
func (s *Shell) readonlyArray(spec declSpec, opts declOpts, name string) (int, error) {
	inFunc := s.funcDepth > 0 && len(s.frames) > 0
	switch {
	case inFunc && spec.implied == 0:
		s.errorf("%s%s: readonly variable", s.prevCmdPrefix(), name)
		s.errorf("%s: %s: readonly variable", spec.name, name)
		return 1, nil
	case inFunc && (opts.on['a'] || opts.on['A']):
		s.errorf("%s%s: readonly variable", s.prevCmdPrefix(), name)
	default:
		s.errorf("%s: readonly variable", name)
	}
	s.markFatal(fatalAssign)
	s.badAssign()
	s.status = 1
	return 1, &discardError{status: 1}
}

// convertFailed reports a declaration that cannot change the kind of the
// array name, as in declare -A a for an indexed array a. how is "indexed
// to associative" or the reverse. With compound, for an array written in
// parentheses after -a or -A, bash finds the error as it expands the
// words, before declare runs: at the top level, it abandons the complete
// command, and in a function, it reports the error a second time, after
// the name of the command that ran before (prevCmdPrefix).
func (s *Shell) convertFailed(spec declSpec, name, how string, compound bool) (int, error) {
	msg := name + ": cannot convert " + how + " array"
	if !compound {
		s.errorf("%s: %s", spec.name, msg)
		return 1, nil
	}
	if s.funcDepth == 0 || len(s.frames) == 0 {
		s.errorf("%s", msg)
		s.status = 1
		return 1, &discardError{status: 1}
	}
	s.errorf("%s%s", s.prevCmdPrefix(), msg)
	s.errorf("%s: %s", spec.name, msg)
	return 1, nil
}

// selfRef reports whether value, the value of the name reference name,
// refers to name itself, as check_selfref of bash finds it: as name, or as
// an element of name.
func selfRef(name, value string) bool {
	if value == name {
		return true
	}
	base, _, ok := splitSubscript(value)
	return ok && base == name
}

// applyAttrs turns the attributes of opts on and off. -l and -u each turn
// the other off, as in bash.
func applyAttrs(v *variable, opts declOpts) {
	set := func(field *bool, c byte) {
		if opts.on[c] {
			*field = true
		}
		if opts.off[c] {
			*field = false
		}
	}
	set(&v.integer, 'i')
	set(&v.lower, 'l')
	set(&v.upper, 'u')
	set(&v.exported, 'x')
	set(&v.trace, 't')
	set(&v.capcase, 'c')
	set(&v.nameref, 'n')
	switch {
	case opts.on['l']:
		v.upper, v.capcase = false, false
	case opts.on['u']:
		v.lower, v.capcase = false, false
	case opts.on['c']:
		v.lower, v.upper = false, false
	}
}

// isCompound reports whether value is in parentheses, as the value of an
// array is.
func isCompound(value string) bool {
	return len(value) >= 2 && value[0] == '(' && value[len(value)-1] == ')'
}

// parseCompound reads the text value, in parentheses, as the value of an
// array, as bash does for declare -a a='(1 2)'. It returns nil when the
// text does not parse.
func (s *Shell) parseCompound(name, value string, appendTo bool) *syntax.Assignment {
	op := "="
	if appendTo {
		op = "+="
	}
	prog, err := syntax.NewParser(strings.NewReader(name+op+value), s.parserOptions()).ParseProgram()
	if err != nil || len(prog.CompleteCommands) != 1 {
		return nil
	}
	items := prog.CompleteCommands[0].Items
	if len(items) != 1 || len(items[0].AndOrList.Additional) > 0 || len(items[0].AndOrList.First.Seq) != 1 {
		return nil
	}
	simple, ok := items[0].AndOrList.First.Seq[0].(*syntax.CommandSimple)
	if !ok || simple.Command.WordOrName != nil || simple.Command.Prefix == nil || len(simple.Command.Prefix.Items) != 1 {
		return nil
	}
	item, ok := simple.Command.Prefix.Items[0].(*syntax.CommandPrefixOrSuffixItemAssignmentWord)
	if !ok {
		return nil
	}
	if _, ok := item.Assignment.Value.(*syntax.AssignmentValueArray); !ok {
		return nil
	}
	return &item.Assignment
}

// declValue assigns the value of a declaration to v: the elements pre of
// an array that the declaration wrote in parentheses, the array that a
// quoted value in parentheses gives, or a scalar. export and readonly
// trace an assignment of a scalar for set -x, as bash does.
func (s *Shell) declValue(spec declSpec, v *variable, name, index, value string, appendTo bool, array *syntax.Assignment, pre []arrayValue, hasPre bool) error {
	if array != nil {
		av, ok := array.Value.(*syntax.AssignmentValueArray)
		if !ok {
			return nil
		}
		values, err := s.expandArray(v, name, av.Elements, true)
		if bad := (*errBadElement)(nil); errors.As(err, &bad) {
			if serr := s.setArray(v, name, values, appendTo); serr != nil {
				return serr
			}
			return err
		}
		if ae := (*arith.Error)(nil); errors.As(err, &ae) && !appendTo {
			// bash empties the array before an element fails.
			_ = s.setArray(v, name, nil, false)
		}
		if err != nil {
			return err
		}
		return s.setArray(v, name, values, appendTo)
	}
	if hasPre {
		return s.setArray(v, name, pre, appendTo)
	}
	if spec.implied != 0 {
		s.traceAssign(name, value)
	}
	if index != "" {
		// The subscript expanded with the argument, and expands again,
		// as in bash, unless shopt array_expand_once is on.
		key, err := s.elementKeyOnce(v, name, index, s.expandOnce())
		if err != nil {
			return err
		}
		return s.setKey(v, name, key, value, appendTo)
	}
	return s.setValue(v, name, value, appendTo)
}

// expandDeclArrays expands the arrays in parentheses of the arguments of a
// declaration builtin, from args[first] on, before any name is declared,
// and traces them for set -x, each on a line of its own, and then the
// command with the name of each array alone, as bash does. A key is a key
// of an associative array with -A or for such an array, and arithmetic
// otherwise. The map holds the elements by the index of the argument.
func (s *Shell) expandDeclArrays(spec declSpec, opts declOpts, args []string, first int, arrays []*syntax.Assignment) (map[int][]arrayValue, error) {
	pre := make(map[int][]arrayValue)
	if slices.IndexFunc(arrays, func(a *syntax.Assignment) bool { return a != nil }) < 0 {
		// The command traced itself already, as it has no array.
		return pre, nil
	}
	if n := len(s.vars.scopes) - 1; n > 0 && s.vars.scopes[n] == s.cmdTemp {
		// bash expands the words of an array before the assignments
		// before the command take effect, as in IFS=: declare -a a=($x).
		top := s.vars.scopes[n]
		s.vars.scopes = s.vars.scopes[:n]
		defer func() { s.vars.scopes = append(s.vars.scopes, top) }()
	}
	traced := slices.Clone(args)
	for n := first; n < len(args); n++ {
		a := arrays[n]
		if a == nil {
			continue
		}
		av, ok := a.Value.(*syntax.AssignmentValueArray)
		if !ok {
			continue
		}
		name := a.Name.BaseName()
		probe := s.vars.lookup(name)
		inherit := opts.on['I'] || s.opts.shopt["localvar_inherit"]
		if sc := s.vars.localScope(); sc != nil && s.funcDepth > 0 && spec.implied == 0 && !opts.on['g'] && (sc.vars[name] != nil || !inherit) {
			// In a function, the declaration makes a local, which is not
			// the variable of a caller that a lookup finds, unless it
			// inherits the attributes of that variable.
			probe = sc.vars[name]
		}
		switch {
		case opts.on['A']:
			probe = &variable{kind: expand.Associative}
		case opts.on['a']:
			probe = &variable{kind: expand.Indexed}
		}
		values, err := s.expandArray(probe, name, av.Elements, true)
		if err != nil {
			return nil, err
		}
		pre[n] = values
		op := "="
		if a.Append {
			op = "+="
		}
		if s.opts.on("xtrace") {
			s.traceLine(name + op + "(" + traceArrayQuoted(values) + ")")
		}
		traced[n] = name
	}
	s.trace(traced)
	return pre, nil
}

// declFailed reports an error of the value of a declaration. An error of
// expansion or of arithmetic abandons the command, as in bash.
func (s *Shell) declFailed(err error) (int, error) {
	s.badAssign()
	if be := (*errBadElement)(nil); errors.As(err, &be) {
		// The message is printed, and the command is abandoned.
		s.status = 1
		return 1, &discardError{status: 1}
	}
	var ro *errReadonly
	var bad *badSubscript
	if errors.As(err, &ro) || errors.As(err, &bad) {
		s.errorf("%s", err.Error())
		return 1, nil
	}
	return 1, s.expandFailed(err)
}

// parseDeclArg splits an argument of a declaration builtin into a name, an
// index for name[index]=value, and a value. hasValue is false for an
// argument with no "=". ok is false for an index that is empty or that
// text follows.
func parseDeclArg(arg string) (name, index, value string, appendTo, hasValue, ok bool) {
	head := arg
	if i := strings.IndexByte(arg, '['); i > 0 && !strings.Contains(arg[:i], "=") {
		// The subscript ends as skipsubscript of bash finds it, and an
		// "=", a "+=" or the end of the argument comes after it.
		end, found := syntax.SubscriptEnd(arg, i)
		if !found {
			return arg, "", "", false, false, false
		}
		name, index, head = arg[:i], arg[i+1:end], arg[end+1:]
		if index == "" {
			return name, "", "", false, false, false
		}
		if head != "" && !strings.HasPrefix(head, "=") && !strings.HasPrefix(head, "+=") {
			return arg, "", "", false, false, false
		}
	}
	var before string
	before, value, hasValue = strings.Cut(head, "=")
	if hasValue {
		if b, cut := strings.CutSuffix(before, "+"); cut {
			before, appendTo = b, true
		}
	}
	if index != "" {
		return name, index, value, appendTo, hasValue, before == ""
	}
	return before, "", value, appendTo, hasValue, true
}

// parseDeclArgFlat is parseDeclArg, but the subscript ends at the first
// "]", with no regard to quotes or to the brackets inside it.
func parseDeclArgFlat(arg string) (name, index, value string, appendTo, hasValue, ok bool) {
	i := strings.IndexByte(arg, '[')
	if i <= 0 || strings.Contains(arg[:i], "=") {
		return parseDeclArg(arg)
	}
	end := strings.IndexByte(arg[i:], ']')
	if end < 0 || end == 1 {
		return arg, "", "", false, false, false
	}
	end += i
	name, index, head := arg[:i], arg[i+1:end], arg[end+1:]
	before, value, hasValue := strings.Cut(head, "=")
	if hasValue {
		if b, cut := strings.CutSuffix(before, "+"); cut {
			before, appendTo = b, true
		}
	}
	return name, index, value, appendTo, hasValue, before == ""
}

// listDeclared prints the variables, for a declaration builtin with no
// name: with -p or an attribute, each variable that has the attributes,
// as declare -p prints it, and otherwise each variable as set prints it.
func (s *Shell) listDeclared(spec declSpec, opts declOpts) (int, error) {
	var want []byte
	for _, c := range []byte("aAcilnrtux") {
		if opts.on[c] {
			want = append(want, c)
		}
	}
	if spec.local {
		return s.printLocals()
	}
	if len(want) == 0 && !opts.on['p'] && spec.implied == 0 {
		return s.printSet()
	}
	// As set_or_show_attributes of bash, -a lists only indexed arrays and
	// -A only associative ones, and then a variable needs one of the
	// other attributes.
	kind := expand.Scalar
	switch {
	case opts.on['a']:
		kind = expand.Indexed
	case opts.on['A']:
		kind = expand.Associative
	}
	var rest []byte
	for _, c := range want {
		if c != 'a' && c != 'A' {
			rest = append(rest, c)
		}
	}
	posix := s.opts.on("posix") && len(want) > 0
	return s.printVarsAs(spec.name, posix, func(v *variable) bool {
		if kind != expand.Scalar && v.kind != kind {
			return false
		}
		attrs := v.Attrs()
		for _, c := range rest {
			if strings.IndexByte(attrs, c) >= 0 {
				return true
			}
		}
		return len(rest) == 0
	})
}

// printLocals prints the variables of the function that runs, as local
// with no name does.
func (s *Shell) printLocals() (int, error) {
	sc := s.vars.localScope()
	if sc == nil {
		return 0, nil
	}
	names := make([]string, 0, len(sc.vars))
	for name := range sc.vars {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	if s.savedOpts != nil {
		// local - saved the options of set, and local -p shows it.
		b.WriteString("local -\n")
	}
	for _, name := range names {
		b.WriteString(s.declareLine(name, sc.vars[name]))
	}
	return s.writeOut("local", b.String())
}

// printDeclared prints the variables names as declare -p does.
func (s *Shell) printDeclared(spec declSpec, names []string) (int, error) {
	status := 0
	for _, name := range names {
		s.markRead(name)
		v := s.vars.lookupRaw(name)
		if sc := s.vars.localScope(); spec.local && sc != nil {
			// local -p shows only the locals of the function.
			v = sc.vars[name]
		}
		if v == nil {
			s.errorf("%s: %s: not found", spec.name, name)
			status = 1
			continue
		}
		// Each line goes out before the message of the next name, as in
		// bash.
		if st, err := s.writeOut(spec.name, s.declareLine(name, v)); st != 0 || err != nil {
			return st, err
		}
	}
	return status, nil
}

// declareLine returns the line of declare -p for the variable v, after it
// computes the value of a variable such as RANDOM.
func (s *Shell) declareLine(name string, v *variable) string {
	s.refresh(v)
	return declareLine(name, v)
}

// declareLine returns the line of declare -p for the variable v.
func declareLine(name string, v *variable) string {
	attrs := v.Attrs()
	if attrs == "" {
		attrs = "-"
	}
	line := "declare -" + attrs + " " + name
	if v.set {
		if v.kind == expand.Scalar {
			line += "=" + expand.QuoteDouble(v.value)
		} else {
			line += "=" + expand.ArrayLiteral(v)
		}
	}
	return line + "\n"
}

// printVarsAs prints the variables that keep selects, sorted by name, in
// the form of declare -p, as export -p and readonly -p do. With posix, each
// line starts with the name of the command, as these print in the POSIX
// mode of bash, with -a or -A for an array and no other attribute.
func (s *Shell) printVarsAs(cmd string, posix bool, keep func(*variable) bool) (int, error) {
	vars := s.vars.visible()
	names := make([]string, 0, len(vars))
	for name, v := range vars {
		if keep(v) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		// A list shows the arrays that the shell computes, such as
		// DIRSTACK, as they stand, as in bash.
		line := declareLine(name, s.listed(name, vars[name]))
		switch v := vars[name]; {
		case v.unseen:
			// A variable that the shell computes, which no script read
			// yet, has no value in bash.
			c := *v
			c.set, c.value, c.dynamic = false, "", dynNone
			line = declareLine(name, &c)
		case v.kind == expand.Scalar:
			line = s.declareLine(name, v)
		}
		if posix {
			// Swap "declare -attrs" for the command and -a or -A.
			_, rest, _ := strings.Cut(strings.TrimPrefix(line, "declare "), " ")
			prefix := cmd + " "
			switch vars[name].kind {
			case expand.Indexed:
				prefix += "-a "
			case expand.Associative:
				prefix += "-A "
			}
			line = prefix + rest
		}
		b.WriteString(line)
	}
	return s.writeOut(cmd, b.String())
}

// declareFuncs runs a declaration builtin with -f or -F, which works on
// functions: it lists them, prints them, or changes their attributes.
func (s *Shell) declareFuncs(spec declSpec, opts declOpts, names []string) (int, error) {
	nodefs := opts.on['F']
	if spec.name == "export" {
		opts.on['x'] = !opts.on['n']
		opts.off['x'] = opts.on['n']
	}
	if spec.implied == 'r' {
		opts.on['r'] = true
	}
	changes := false
	for _, c := range []byte("rtx") {
		if (opts.on[c] || opts.off[c]) && !(spec.implied == c && len(names) == 0) {
			changes = true
		}
	}
	if len(names) == 0 {
		var b strings.Builder
		for _, name := range s.funcNames() {
			fn := s.funcs[name]
			if !fn.matches(opts, spec) {
				continue
			}
			s.printFunc(&b, name, fn, nodefs, true)
		}
		return s.writeOut(spec.name, b.String())
	}
	// A function takes no attribute of a variable such as -a, as
	// declare_invalid_opts of bash finds.
	for _, c := range []byte("niAa") {
		if opts.on[c] && spec.implied == 0 {
			s.errorf("%s: -%c: invalid option", spec.name, c)
			return 1, nil
		}
	}
	status := 0
	var b strings.Builder
	for _, name := range names {
		if spec.implied == 0 && strings.Contains(name, "=") {
			s.errorf("%s: cannot use `-f' to make functions", spec.name)
			status = 1
			continue
		}
		fn := s.funcs[name]
		if fn != nil && fn.readonly && opts.off['r'] {
			s.errorf("%s: %s: readonly function", spec.name, name)
			status = 1
			continue
		}
		if fn == nil {
			switch {
			case spec.implied != 0:
				s.errorf("%s: %s: not a function", spec.name, name)
			case opts.on['p']:
				// declare -f -p reports a name that is no function, as
				// sh_notfound of bash does. declare -f alone does not.
				s.errorf("%s: %s: not found", spec.name, name)
			}
			status = 1
			continue
		}
		if opts.on['x'] && strings.ContainsAny(name, "=/") {
			// No environment can carry a function whose name holds "="
			// or "/", as exportable_function_name of bash finds.
			s.errorf("%s: %s: cannot export", spec.name, name)
			status = 1
			continue
		}
		if changes {
			// A subshell shares the functions of its parent, so a change
			// goes to a copy.
			c := *fn
			fn = &c
			s.funcs[name] = fn
			set := func(field *bool, c byte) {
				if opts.on[c] {
					*field = true
				}
				if opts.off[c] {
					*field = false
				}
			}
			set(&fn.exported, 'x')
			set(&fn.trace, 't')
			if opts.on['r'] {
				fn.readonly = true
			}
			continue
		}
		if nodefs {
			if opts.on['p'] {
				b.WriteString("declare -" + fn.attrs() + " " + name + "\n")
				continue
			}
			if s.opts.shopt["extdebug"] {
				// shopt extdebug adds where the function was defined.
				b.WriteString(name + " " + strconv.Itoa(fn.line()) + " " + fn.file() + "\n")
				continue
			}
			b.WriteString(name + "\n")
			continue
		}
		s.printFunc(&b, name, fn, false, opts.on['p'])
	}
	if st, err := s.writeOut(spec.name, b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// matches reports whether the function has every attribute that a listing
// of declare -f asks for, such as -x.
func (fn *function) matches(opts declOpts, spec declSpec) bool {
	attrs := fn.attrs()
	// A function has no attribute of a variable, such as -a or -i, so a
	// listing that asks for one lists no function, as in bash.
	for _, c := range []byte("aAcilnu") {
		if opts.on[c] {
			return false
		}
	}
	for _, c := range []byte("rtx") {
		if opts.on[c] && strings.IndexByte(attrs, c) < 0 {
			return false
		}
	}
	return true
}

// printFunc writes the function name as declare -f prints it: its
// definition, unless nodefs is true, and a line of declare with its
// attributes, when nodefs is true or when it has an attribute and attrs is
// true.
func (s *Shell) printFunc(b *strings.Builder, name string, fn *function, nodefs, attrs bool) {
	if !nodefs {
		b.WriteString(s.funcText(name, fn) + "\n")
	}
	if nodefs || attrs && fn.attrs() != "f" {
		b.WriteString("declare -" + fn.attrs() + " " + name + "\n")
	}
}

// funcNames returns the names of the functions, sorted.
func (s *Shell) funcNames() []string {
	names := make([]string, 0, len(s.funcs))
	for name := range s.funcs {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
