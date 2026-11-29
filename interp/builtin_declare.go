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
	spec := declSpec{name: "readonly", flags: "aAfp", usage: "readonly [-aAf] [name[=value] ...] or readonly -p", implied: 'r'}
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
	if spec.name == "export" && opts.on['n'] {
		opts.on['n'], opts.off['x'] = false, true
	} else if spec.implied != 0 {
		opts.on[spec.implied] = true
	}
	names := args[i:]
	if len(names) == 0 {
		return s.listDeclared(spec, opts)
	}
	if opts.on['p'] || opts.off['p'] {
		return s.printDeclared(spec, names)
	}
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
	}
	return status, nil
}

// declareOne declares one name, with its value if it has one.
func (s *Shell) declareOne(spec declSpec, opts declOpts, arg string, pre []arrayValue, hasPre bool) (int, error) {
	var array *syntax.Assignment
	name, index, value, appendTo, hasValue, ok := parseDeclArg(arg)
	if !ok || !validName(name) {
		s.markFatal(fatalAssign)
		s.errorf("%s: `%s': not a valid identifier", spec.name, arg)
		return 1, nil
	}
	if spec.implied != 0 && index != "" {
		s.markFatal(fatalAssign)
		s.errorf("%s: `%s[%s]': not a valid identifier", spec.name, name, index)
		return 1, nil
	}
	if spec.name == "export" && opts.off['x'] && !hasValue && s.vars.lookup(name) == nil {
		// export -n creates no variable.
		return 0, nil
	}
	if opts.on['n'] {
		switch {
		case opts.on['a'] || opts.on['A']:
			// bash keeps the array, and makes no name reference.
			opts = opts.without('n')
		case opts.on['i']:
			s.errorf("%s: %s: nameref and integer attributes are not compatible", spec.name, name)
			opts = opts.without('n').without('i')
		case hasValue && value == name && s.funcDepth == 0:
			s.errorf("%s: %s: nameref variable self references not allowed", spec.name, name)
			return 1, nil
		}
	}
	v, err := s.declTarget(spec, opts, name)
	if err != nil {
		s.errorf("%s: %s", spec.name, err.Error())
		return 1, nil
	}
	if opts.on['n'] {
		if st, ok := s.checkNameRef(spec, v, name, value, hasValue); !ok {
			return st, nil
		}
	}
	if v.readonly && (hasValue || opts.off['r'] || spec.implied == 0 && (opts.on['a'] || opts.on['A']) ||
		spec.name == "export" && opts.off['x']) {
		if spec.implied == 0 {
			s.errorf("%s: %s: readonly variable", spec.name, name)
			return 1, nil
		}
		// export and readonly report the variable as an assignment does,
		// and export still exports it.
		s.markFatal(fatalAssign)
		s.errorf("%s: readonly variable", name)
		if spec.implied == 'x' && opts.on['x'] {
			v.exported = true
		}
		return 1, nil
	}
	if opts.off['a'] && v.kind == expand.Indexed || opts.off['A'] && v.kind == expand.Associative {
		s.errorf("%s: %s: cannot destroy array variables in this way", spec.name, name)
		return 1, nil
	}
	if !hasPre && hasValue && isCompound(value) &&
		(opts.on['a'] || opts.on['A'] || v.kind != expand.Scalar) {
		// A value in parentheses for an element sets the whole array.
		index = ""
		// A quoted value in parentheses is the value of an array, read
		// when the builtin runs.
		if array = s.parseCompound(name, value, appendTo); array == nil {
			s.markFatal(fatalAssign)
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
			s.errorf("%s: %s: cannot convert indexed to associative array", spec.name, name)
			return 1, nil
		}
		v.makeAssoc()
	case opts.on['a'] || (hasPre || array != nil || index != "") && v.kind == expand.Scalar:
		if v.kind == expand.Associative {
			s.errorf("%s: %s: cannot convert associative to indexed array", spec.name, name)
			return 1, nil
		}
		v.makeIndexed()
	}
	applyAttrs(v, opts)
	if hasValue {
		if err := s.declValue(spec, v, name, index, value, appendTo, array, pre, hasPre); err != nil {
			return s.declFailed(err)
		}
	}
	if opts.on['r'] {
		v.readonly = true
	}
	if hasValue && s.opts.on("allexport") && !opts.off['x'] {
		v.exported = true
	}
	if name == "OPTIND" && spec.implied == 0 {
		// declare, local and typeset of OPTIND tell getopts, with a value
		// or without one, as in bash.
		s.optindSet()
	}
	return 0, nil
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
		switch sc := s.vars.localScope(); {
		case spec.implied == 0 && !opts.on['g'] && sc != nil && s.funcDepth > 0:
			raw = sc.vars[name]
		case opts.on['g']:
			raw = s.vars.scopes[0].vars[name]
		default:
			raw = s.vars.lookupRaw(name)
		}
		if raw != nil && raw.nameref && raw.set {
			if target, ok := s.vars.ref(name); ok && target != name {
				if base, _, sub := splitSubscript(target); sub {
					// A reference to an element declares its array.
					target = base
				}
				if validName(target) {
					return s.vars.declare(target), nil
				}
			}
		}
	}
	if spec.implied == 0 && !opts.on['g'] {
		if sc := s.vars.localScope(); sc != nil && s.funcDepth > 0 {
			outer := s.vars.lookup(name)
			_, exists := sc.vars[name]
			v, err := s.vars.declareIn(sc, name)
			if err == nil && opts.on['I'] && !exists && outer != nil {
				// -I gives the new local the value and the attributes of
				// the variable that it hides.
				*v = *outer.clone()
				v.readonly = false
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
	if !hasValue {
		if !v.set || v.nameref {
			return 0, true
		}
		value = v.value
	}
	if !validRefName(value) {
		s.errorf("%s: `%s': invalid variable name for name reference", spec.name, value)
		return 1, false
	}
	return 0, true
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
		values, err := s.expandArray(v, name, av.Elements)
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
		key, err := s.elementKey(v, name, index)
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
		if opts.on['A'] {
			probe = &variable{kind: expand.Associative}
		}
		values, err := s.expandArray(probe, name, av.Elements)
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
		end := strings.IndexByte(arg[i:], ']')
		if end < 0 {
			return arg, "", "", false, false, false
		}
		end += i
		name, index, head = arg[:i], arg[i+1:end], arg[end+1:]
		if index == "" {
			return name, "", "", false, false, false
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
	return s.printVars(spec.name, func(v *variable) bool {
		attrs := v.Attrs()
		for _, c := range want {
			if strings.IndexByte(attrs, c) >= 0 {
				return true
			}
		}
		return len(want) == 0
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
	for _, name := range names {
		b.WriteString(s.declareLine(name, sc.vars[name]))
	}
	return s.writeOut("local", b.String())
}

// printDeclared prints the variables names as declare -p does.
func (s *Shell) printDeclared(spec declSpec, names []string) (int, error) {
	status := 0
	var b strings.Builder
	for _, name := range names {
		v := s.vars.lookupRaw(name)
		if v == nil {
			s.errorf("%s: %s: not found", spec.name, name)
			status = 1
			continue
		}
		b.WriteString(s.declareLine(name, v))
	}
	if st, err := s.writeOut(spec.name, b.String()); st != 0 || err != nil {
		return st, err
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

// printVars prints the variables that keep selects, sorted by name, in the
// form of declare -p, as export -p and readonly -p do.
func (s *Shell) printVars(cmd string, keep func(*variable) bool) (int, error) {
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
		b.WriteString(s.declareLine(name, vars[name]))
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
	status := 0
	var b strings.Builder
	for _, name := range names {
		fn := s.funcs[name]
		if fn == nil {
			if spec.implied != 0 {
				s.errorf("%s: %s: not a function", spec.name, name)
			}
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
		b.WriteString(fn.def.String() + "\n")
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
