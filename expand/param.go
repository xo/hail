package expand

// This file follows the parameter expansion of src/expansion.rs of
// brush-core: ${...} in each of its forms.

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
)

// pval is the value of a parameter, before the operator of its expansion.
type pval struct {
	// values holds the value of a scalar, or the fields of a list such as
	// $@ or ${a[@]}.
	values []string
	// list is true for $@, $*, ${a[@]} and ${a[*]}, whose values are
	// fields. concat is true for the forms with "*".
	list, concat bool
	// set is false for a parameter that is not set. A list is set when it
	// has a value.
	set bool
	// name is the parameter as bash names it in a message, such as x, a[1]
	// or $1.
	name string
	// v is the variable, or nil for a positional or special parameter.
	v Var
	// varName and key name the target of ${x:=word}. elem is true for an
	// element of an array, whose index is key.
	varName, key string
	elem         bool
	// assignable is false for a parameter that ${x:=word} cannot assign.
	assignable bool
	// indexed is true for the values of an indexed array that is set,
	// whose indices ${a[@]:offset} reads (indices).
	indexed bool
	// positional is true for $@ and $*, whose values start with $0 for
	// ${@:offset}.
	positional bool
	// scalar1 is true for ${x[@]} of a scalar x, which ${x[@]:offset}
	// slices as a string.
	scalar1 bool
	// badKey holds the subscript of an element of an associative array
	// whose key expanded to nothing, as in ${a[$unset]}.
	badKey string
	// nullIfEmpty is true for ${!ref} where ref holds a[@] or a[*]. As
	// in bash, ${!ref:-word} then tests only that the array has an
	// element, and an element that is empty is not null.
	nullIfEmpty bool
}

// indices returns the indices of the values of an indexed array. Only
// ${a[@]:offset} needs them, so lookup does not read them.
func (p *pval) indices() []int64 {
	keys := p.v.Keys()
	out := make([]int64, len(keys))
	for i, k := range keys {
		out[i], _ = strconv.ParseInt(k, 10, 64)
	}
	return out
}

// null reports whether the value is empty or not set, as ${x:-word} tests
// it.
func (p *pval) null() bool {
	return !p.set || strings.Join(p.values, " ") == ""
}

// isNull reports whether the value of p is null for a test such as
// ${x:-y}. "$*" and "${a[*]}" in double quotes are null when the elements
// joined by the first character of IFS are empty, as in bash.
func (x *expander) isNull(p *pval, quoted bool) bool {
	if p.nullIfEmpty {
		return !p.set
	}
	if quoted && p.list && p.concat {
		return !p.set || strings.Join(p.values, x.joiner()) == ""
	}
	return p.null()
}

// scalar returns the value as one string.
func (p *pval) scalar() string {
	if len(p.values) == 0 {
		return ""
	}
	if p.list {
		return strings.Join(p.values, " ")
	}
	return p.values[0]
}

// exprParts returns the parameter of an expression, and whether it is
// indirect.
func exprParts(expr syntax.ParameterExpr) (syntax.Parameter, bool) {
	switch e := expr.(type) {
	case *syntax.ParameterExprParameter:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprUseDefaultValues:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprAssignDefaultValues:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprIndicateErrorIfNullOrUnset:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprUseAlternativeValue:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprParameterLength:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprRemoveSmallestSuffixPattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprRemoveLargestSuffixPattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprRemoveSmallestPrefixPattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprRemoveLargestPrefixPattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprSubstring:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprTransform:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprUppercaseFirstChar:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprUppercasePattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprLowercaseFirstChar:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprLowercasePattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprToggleCaseFirstChar:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprToggleCasePattern:
		return e.Parameter, e.Indirect
	case *syntax.ParameterExprReplaceSubstring:
		return e.Parameter, e.Indirect
	}
	return nil, false
}

// param expands a parameter expansion. raw is its text in the word, and
// quoted is true inside double quotes.
func (x *expander) param(expr syntax.ParameterExpr, raw string, quoted bool) error {
	switch e := expr.(type) {
	case *syntax.ParameterExprVariableNames:
		names := x.cfg.Env.Names(e.Prefix)
		if e.Concatenate && x.emptyIFSJoin(names, "", quoted) {
			return nil
		}
		x.emitList(names, e.Concatenate, quoted)
		return nil
	case *syntax.ParameterExprMemberKeys:
		var keys []string
		if v := x.cfg.Env.Lookup(e.VariableName); v != nil && v.IsSet() {
			keys = v.Keys()
		}
		if e.Concatenate && x.emptyIFSJoin(keys, " ", quoted) {
			return nil
		}
		x.emitList(keys, e.Concatenate, quoted)
		return nil
	}
	if n, ok := x.arrayLen(expr); ok {
		x.add(strconv.Itoa(n), quoted, !quoted)
		return nil
	}
	param, indirect := exprParts(expr)
	if param == nil {
		return &BadSubstitutionError{Text: raw}
	}
	p, err := x.resolve(param, indirect, raw)
	if err != nil {
		return err
	}
	if _, length := expr.(*syntax.ParameterExprParameterLength); p.badKey != "" && !length {
		if x.cfg.ErrExit {
			return &MessageError{Msg: p.varName + ": bad array subscript"}
		}
		x.warn(p.varName + ": bad array subscript")
	}
	switch e := expr.(type) {
	case *syntax.ParameterExprParameter:
		if !indirect {
			q, err := x.refTargetValue(param, raw, quoted)
			if err != nil {
				return err
			}
			if q != nil {
				p = q
			}
		}
		if err := x.checkUnset(p); err != nil {
			return err
		}
		n := len(x.out)
		x.emit(p, quoted)
		if x.body && p.positional && p.concat {
			for i := n; i < len(x.out); i++ {
				x.out[i].star = true
			}
		}
	case *syntax.ParameterExprUseDefaultValues:
		if x.isNull(p, quoted) && (e.TestType == syntax.ParameterTestTypeUnsetOrNull || !p.set) {
			return x.word(e.DefaultValue, quoted)
		}
		x.emit(p, quoted)
	case *syntax.ParameterExprAssignDefaultValues:
		if x.isNull(p, quoted) && (e.TestType == syntax.ParameterTestTypeUnsetOrNull || !p.set) {
			return x.assignDefault(p, e.DefaultValue, quoted)
		}
		x.emit(p, quoted)
	case *syntax.ParameterExprIndicateErrorIfNullOrUnset:
		if x.isNull(p, quoted) && (e.TestType == syntax.ParameterTestTypeUnsetOrNull || !p.set) {
			msg, err := x.message(e.ErrorMessage)
			if err != nil {
				return err
			}
			return &ParameterError{
				Name: p.name, Message: msg, HasMessage: e.ErrorMessage != nil && *e.ErrorMessage != "",
				Null: e.TestType == syntax.ParameterTestTypeUnsetOrNull,
			}
		}
		x.emit(p, quoted)
	case *syntax.ParameterExprUseAlternativeValue:
		if !x.isNull(p, quoted) || e.TestType == syntax.ParameterTestTypeUnset && p.set {
			return x.word(e.AlternativeValue, quoted)
		}
		switch {
		case quoted && p.list && !p.concat && len(p.values) == 0:
			// As "${a[@]}" with no element, the expansion is no field.
			x.emptyAt = true
		case quoted:
			x.add("", true, false)
		}
	case *syntax.ParameterExprParameterLength:
		if p.badKey != "" {
			return &MessageError{Msg: p.badKey + ": bad array subscript"}
		}
		if err := x.checkLenUnset(p); err != nil {
			return err
		}
		n := len(p.values)
		if !p.list {
			n = x.charCount(p.scalar())
		}
		x.add(strconv.Itoa(n), quoted, !quoted)
	case *syntax.ParameterExprRemoveSmallestSuffixPattern:
		return x.remove(p, e.Pattern, true, false, quoted)
	case *syntax.ParameterExprRemoveLargestSuffixPattern:
		return x.remove(p, e.Pattern, true, true, quoted)
	case *syntax.ParameterExprRemoveSmallestPrefixPattern:
		return x.remove(p, e.Pattern, false, false, quoted)
	case *syntax.ParameterExprRemoveLargestPrefixPattern:
		return x.remove(p, e.Pattern, false, true, quoted)
	case *syntax.ParameterExprSubstring:
		return x.substring(p, e, quoted)
	case *syntax.ParameterExprTransform:
		return x.transform(p, e.Op, quoted)
	case *syntax.ParameterExprUppercaseFirstChar:
		return x.changeCase(p, e.Pattern, upperCase, true, quoted)
	case *syntax.ParameterExprUppercasePattern:
		return x.changeCase(p, e.Pattern, upperCase, false, quoted)
	case *syntax.ParameterExprLowercaseFirstChar:
		return x.changeCase(p, e.Pattern, lowerCase, true, quoted)
	case *syntax.ParameterExprLowercasePattern:
		return x.changeCase(p, e.Pattern, lowerCase, false, quoted)
	case *syntax.ParameterExprToggleCaseFirstChar:
		return x.changeCase(p, e.Pattern, toggleCase, true, quoted)
	case *syntax.ParameterExprToggleCasePattern:
		return x.changeCase(p, e.Pattern, toggleCase, false, quoted)
	case *syntax.ParameterExprReplaceSubstring:
		return x.replace(p, e, quoted)
	}
	return nil
}

// arrayLen returns the number of elements of ${#a[@]} or ${#a[*]}, when a
// is an array whose Var counts them, so that a loop that tests the length
// does not copy the array each time. ok is false for any other expression,
// which param expands in the general way.
func (x *expander) arrayLen(expr syntax.ParameterExpr) (int, bool) {
	e, ok := expr.(*syntax.ParameterExprParameterLength)
	if !ok || e.Indirect {
		return 0, false
	}
	q, ok := e.Parameter.(*syntax.ParameterNamedWithAllIndices)
	if !ok {
		return 0, false
	}
	v := x.cfg.Env.Lookup(q.Name)
	if v == nil || v.Kind() == Scalar {
		return 0, false
	}
	c, ok := v.(Counter)
	if !ok {
		return 0, false
	}
	if !v.IsSet() {
		// Under set -u, param reports the array that is not set.
		return 0, !x.cfg.NoUnset
	}
	return c.Len(), true
}

// checkUnset returns an [*UnsetError] for a parameter that is not set,
// under set -u. $@, $* and the arrays in their forms with "@" and "*" are
// never an error.
func (x *expander) checkUnset(p *pval) error {
	if x.cfg.NoUnset && !p.set && !p.list {
		return &UnsetError{Name: p.name}
	}
	return nil
}

// emptyIFSJoin appends the values of ${!prefix*} or ${!a[*]} outside
// double quotes, joined with sep, as one field, when IFS is set and empty.
// bash makes one field of them there, where it makes a field of each value
// of $* and ${a[*]}. It joins the names with nothing, and the keys with a
// space. It returns false, and appends nothing, in every other case.
func (x *expander) emptyIFSJoin(values []string, sep string, quoted bool) bool {
	if v, ok := x.cfg.Env.Param("IFS"); !ok || v != "" || quoted || x.literal || len(values) == 0 {
		return false
	}
	x.add(strings.Join(values, sep), false, true)
	return true
}

// checkLenUnset returns the error of ${#x[i]} and ${#x[@]} under set -u,
// as array_length_reference of bash gives it. The length of an element of
// an array that is set is never an error, even when the element is not
// set. With any other variable, or with none, ${#x[i]} is an
// [*UnsetError], and ${#x[@]} an error that abandons only the command.
// Any other length is an error as checkUnset says.
func (x *expander) checkLenUnset(p *pval) error {
	if !x.cfg.NoUnset || !p.elem && (!p.list || p.positional) {
		return x.checkUnset(p)
	}
	if p.v != nil && p.v.Kind() != Scalar && p.v.IsSet() {
		return nil
	}
	if p.elem {
		return &UnsetError{Name: p.name}
	}
	return &MessageError{Msg: p.name + ": unbound variable"}
}

// emit appends the value of a parameter.
func (x *expander) emit(p *pval, quoted bool) {
	if p.list {
		x.emitList(p.values, p.concat, quoted)
		return
	}
	if !p.set && !quoted {
		return
	}
	x.add(p.scalar(), quoted, !quoted)
}

// emitList appends the fields of a list, such as $@ or ${a[*]}. In double
// quotes, or where the result is one string, the form with "*" joins the
// fields with the first character of IFS. Each other form makes one field
// of each value.
func (x *expander) emitList(values []string, concat, quoted bool) {
	if !concat {
		x.sawAt = true
		if x.splitList && !quoted {
			values = x.splitValues(values)
		}
	}
	if concat && (quoted || x.literal) {
		// Outside double quotes, as in the pattern of ${x#$*}, the text
		// keeps its pattern characters, and so does the joiner.
		x.add(strings.Join(values, x.joiner()), quoted, false)
		return
	}
	if len(values) == 0 && quoted {
		x.emptyAt = true
	}
	if v, ok := x.cfg.Env.Param("IFS"); ok && v != "" && v[0] != ' ' && x.rhs > 0 && !quoted && !concat && !x.literal {
		// In the unquoted word of ${x:-word} or ${x:+word}, with an IFS
		// that does not start with a space, bash does not split the
		// values of $@, and joins them with spaces. Field splitting then
		// splits the word on the spaces only when IFS holds a space.
		for i, v := range values {
			if i > 0 {
				x.add(" ", false, true)
			}
			x.add(v, true, false)
		}
		return
	}
	// Unquoted, the fields are joined with the first character of IFS
	// and split again, so an empty field between two others stays when
	// IFS holds a character that is not white space, as in bash.
	sep := ""
	if !quoted && !x.literal {
		sep = x.joiner()
		if v, ok := x.cfg.Env.Param("IFS"); concat && ok && v == "" {
			// As in bash, an unquoted $* with an empty IFS makes the
			// whole word split on spaces.
			x.splitSpaces = true
		}
	}
	for i, v := range values {
		if i > 0 {
			if sep == "" {
				x.brk()
			} else {
				x.add(sep, false, true)
			}
		}
		x.add(v, quoted, !quoted)
	}
}

// splitValues returns values, each split into fields on IFS, with the
// fields joined with spaces, as bash expands $@ in the replacement of
// ${x/pattern/text} in a word of ${x:-word} in double quotes.
func (x *expander) splitValues(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		fields := split([]chunk{{text: v, split: true}}, x.ifs(), x.cfg.charMode())
		texts := make([]string, len(fields))
		for j, f := range fields {
			texts[j] = f.text
		}
		out[i] = strings.Join(texts, " ")
	}
	return out
}

// joiner returns the text that joins the fields of "$*": the first
// character of IFS, which is a UTF-8 sequence in a UTF-8 locale, a space when IFS is not set, or nothing when IFS is
// empty.
func (x *expander) joiner() string {
	v, ok := x.cfg.Env.Param("IFS")
	switch {
	case !ok:
		return " "
	case v == "":
		return ""
	}
	return v[:charLen(v, 0, x.cfg.charMode())]
}

// refTargetValue returns the value of a name reference param that refers
// to an element, or to all the elements, of an array, when it differs from
// the value that the variable gives. bash expands $r with no braces, for
// declare -n r='a[@]', as "${a[@]}", and "${r}" in double quotes as one
// word. With set -u, an unset variable in the subscript of the element is
// an error that names that variable.
func (x *expander) refTargetValue(param syntax.Parameter, raw string, quoted bool) (*pval, error) {
	named, ok := param.(*syntax.ParameterNamed)
	if !ok {
		return nil, nil
	}
	refs, ok := x.cfg.Env.(NameRefs)
	if !ok {
		return nil, nil
	}
	target, ok := refs.RefName(named.Name)
	if !ok || !strings.HasSuffix(target, "]") {
		return nil, nil
	}
	all := strings.HasSuffix(target, "[@]") || strings.HasSuffix(target, "[*]")
	if !all && !x.cfg.NoUnset || all && quoted && strings.HasPrefix(raw, "${") {
		return nil, nil
	}
	tp, err := syntax.ParseParameter(target, x.cfg.Options)
	if err != nil {
		return nil, nil
	}
	q, err := x.lookup(tp, raw)
	if err != nil || !all {
		return nil, err
	}
	return q, nil
}

// resolve returns the value of the parameter param. With indirect, the
// value of param names the parameter to expand, as in ${!x}.
func (x *expander) resolve(param syntax.Parameter, indirect bool, raw string) (*pval, error) {
	p, err := x.lookup(param, raw)
	if err != nil || !indirect {
		return p, err
	}
	if named, ok := param.(*syntax.ParameterNamed); ok {
		// ${!ref} of a name reference gives the name that it refers to.
		if refs, ok := x.cfg.Env.(NameRefs); ok {
			if target, ok := refs.RefName(named.Name); ok {
				return &pval{values: []string{target}, set: true, name: named.Name}, nil
			}
		}
	}
	// text is the parameter as the word writes it after the "!".
	text, base := p.name, ""
	switch q := param.(type) {
	case *syntax.ParameterNamed:
		base = q.Name
	case *syntax.ParameterNamedWithIndex:
		base = q.Name
	case *syntax.ParameterNamedWithAllIndices:
		base, text = q.Name, q.Name+"[@]"
		if q.Concatenate {
			text = q.Name + "[*]"
		}
	}
	if !p.set {
		// As in bash, the name of a variable that does not exist is an
		// error, and so is an element of an array that does not exist. A
		// variable that is not set, and a positional or special parameter,
		// make a parameter that is not set.
		if base != "" && x.cfg.Env.Lookup(base) == nil {
			return nil, &MessageError{Msg: text + ": invalid indirect expansion"}
		}
		return &pval{name: "!" + text}, nil
	}
	name := p.scalar()
	target, err := syntax.ParseParameter(name, x.cfg.Options)
	if err != nil {
		return nil, &MessageError{Msg: name + ": invalid variable name"}
	}
	q, err := x.lookup(target, "${"+name+"}")
	if err == nil && !q.set {
		// set -u names the parameter that the word wrote, as !x.
		q.name = "!" + text
	}
	if _, all := target.(*syntax.ParameterNamedWithAllIndices); all && err == nil {
		q.nullIfEmpty = true
	}
	return q, err
}

// lookup returns the value of the parameter param. raw is its text in the
// word, which names a positional or special parameter in a message.
func (x *expander) lookup(param syntax.Parameter, raw string) (*pval, error) {
	env := x.cfg.Env
	switch q := param.(type) {
	case *syntax.ParameterPositional:
		name := strconv.FormatUint(uint64(q.N), 10)
		p := &pval{name: specialName(raw, name)}
		if q.N == 0 {
			v, ok := env.Param("0")
			p.values, p.set = []string{v}, ok
			return p, nil
		}
		if params := env.Positional(); int(q.N) <= len(params) {
			p.values, p.set = []string{params[q.N-1]}, true
		}
		return p, nil
	case *syntax.ParameterSpecial:
		if all, ok := q.Param.(*syntax.SpecialParameterAllPositionalParameters); ok {
			params := env.Positional()
			return &pval{
				values: params, list: true, concat: all.Concatenate,
				set: len(params) > 0, name: specialName(raw, q.Param.String()), positional: true,
			}, nil
		}
		v, ok := env.Param(q.Param.String())
		return &pval{values: []string{v}, set: ok, name: specialName(raw, q.Param.String())}, nil
	case *syntax.ParameterNamed:
		v, ok := env.Param(q.Name)
		return &pval{
			values: []string{v}, set: ok, name: q.Name, v: env.Lookup(q.Name),
			varName: q.Name, assignable: true,
		}, nil
	case *syntax.ParameterNamedWithIndex:
		if q.Index == "" {
			return nil, &BadSubstitutionError{Text: raw}
		}
		return x.element(q.Name, q.Index)
	case *syntax.ParameterNamedWithAllIndices:
		p := &pval{list: true, concat: q.Concatenate, name: q.Name}
		v := env.Lookup(q.Name)
		p.v = v
		if refs, ok := env.(NameRefs); ok && v == nil {
			// A name reference to an element is no array, and ${r[@]}
			// gives nothing, as in bash.
			if target, ok := refs.RefName(q.Name); ok && strings.Contains(target, "[") {
				p.scalar1 = true
				return p, nil
			}
		}
		if v == nil || v.Kind() == Scalar {
			// A scalar, or a parameter of the shell such as LINENO, is an
			// array of one element.
			val, ok := env.Param(q.Name)
			if ok {
				p.values, p.set = []string{val}, true
			}
			p.scalar1 = true
			return p, nil
		}
		if v.IsSet() {
			p.values = v.Values()
			p.set = len(p.values) > 0
			p.indexed = v.Kind() != Associative
		}
		return p, nil
	}
	return nil, &BadSubstitutionError{Text: raw}
}

// specialName returns how bash names a positional or special parameter
// in a message: as $1 when the word wrote it so, and as 1 for ${1}.
func specialName(raw, name string) string {
	if strings.HasPrefix(raw, "${") {
		return name
	}
	return "$" + name
}

// element returns the value of the element of the array name at the index
// text index, as in ${a[index]}. The index is expanded. For an indexed
// array, it is then evaluated as arithmetic.
func (x *expander) element(name, index string) (*pval, error) {
	env := x.cfg.Env
	p := &pval{name: name + "[" + index + "]", varName: name, elem: true, assignable: true}
	v := env.Lookup(name)
	p.v = v
	if v != nil && v.Kind() == Associative {
		key, err := Subscript(x.cfg, index)
		if err != nil {
			return nil, err
		}
		if key == "" {
			// bash reports an empty key, and the element is not set.
			p.badKey = "[" + index + "]"
			p.values = []string{""}
			return p, nil
		}
		p.key = key
		val, ok := v.Key(key)
		p.values, p.set = []string{val}, ok
		return p, nil
	}
	// The index of an indexed array expands as the text of arithmetic,
	// as array_expand_index of bash does: with no tilde expansion, and
	// with single quotes as text.
	i, err := Arith(x.cfg, index)
	if err != nil {
		return nil, err
	}
	p.key = strconv.FormatInt(i, 10)
	if v == nil {
		p.values = []string{""}
		return p, nil
	}
	val, ok, bad := v.Index(i)
	if bad {
		// param warns, or fails ${#a[-10]}, as bash does.
		p.badKey = "[" + index + "]"
	}
	p.values, p.set = []string{val}, ok
	return p, nil
}

// warn reports a problem that does not stop the expansion.
func (x *expander) warn(msg string) {
	if x.cfg.Warn != nil {
		x.cfg.Warn(msg)
	}
}

// word expands the word of ${x:-word} or ${x:+word} into the result, in
// the quoting of the expansion around it. In double quotes, the word is
// read as in double quotes, and its quotes are removed. Outside them, its
// text is split as the result of an expansion is.
func (x *expander) word(text *string, quoted bool) error {
	if text == nil || *text == "" {
		if quoted {
			x.add("", true, false)
		}
		return nil
	}
	var pieces []syntax.WordPieceWithSource
	var err error
	if quoted {
		kind := syntax.DoubleQuotedTextWordInDoubleQuotes
		if x.heredoc {
			kind = syntax.DoubleQuotedTextWordInHereDocOrPrompt
		}
		stripped := stripDoubleQuotes(*text, !x.heredoc)
		text = &stripped
		pieces, err = parseDoubleQuotedText(*text, kind, x.opts)
		if err != nil {
			return unparsedText(*text, x.opts, func(text string) error {
				_, err := parseDoubleQuotedText(text, kind, x.opts)
				return err
			})
		}
	} else {
		pieces, err = parseWord(*text, x.opts)
	}
	if err != nil {
		return &BadSubstitutionError{Text: *text}
	}
	n := len(x.out)
	if !quoted {
		x.rhs++
		defer func() { x.rhs-- }()
	} else {
		x.inWord++
		defer func() { x.inWord-- }()
	}
	if err := x.pieces(pieces, *text, quoted, !quoted); err != nil {
		return err
	}
	// A "$@" with no parameters in the word still leaves the field of the
	// quotes around the expansion.
	if quoted && len(x.out) == n {
		x.add("", true, false)
	}
	x.emptyAt = false
	return nil
}

// message expands the message of ${x:?message}. Its fields are joined with
// a space, as bash joins them.
func (x *expander) message(text *string) (string, error) {
	if text == nil || *text == "" {
		return "", nil
	}
	sub, err := expandWord(&expander{cfg: x.cfg}, *text, x.cfg.Options)
	if err != nil {
		return "", err
	}
	fields := split(sub.out, sub.ifs(), x.cfg.charMode())
	texts := make([]string, len(fields))
	for i, f := range fields {
		texts[i] = f.text
	}
	return strings.Join(texts, " "), nil
}

// patternOf expands the pattern of an expansion such as ${x#pattern}. A
// nil pattern is "".
func (x *expander) patternOf(text *string) (string, error) {
	if text == nil || *text == "" {
		return "", nil
	}
	sub, err := expandWord(&expander{cfg: x.cfg, literal: true, heredoc: x.heredoc}, x.nestedText(*text), x.nestedOptions())
	if err != nil {
		return "", err
	}
	return patternText(sub.out, x.cfg.charMode()), nil
}

// nestedText returns text, a pattern or a replacement of a ${...}, to parse
// with nestedOptions. In the body of a here-document, bash decodes a $"..."
// there that no quotes hide, as it does a $'...', and nestedText drops its
// "$".
func (x *expander) nestedText(text string) string {
	if !x.heredoc || x.cfg.Options.NoDollarQuotes || !strings.Contains(text, `$"`) {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\\' && i+1 < len(text):
			b.WriteString(text[i : i+2])
			i++
		case c == '$' && i+1 < len(text) && text[i+1] == '"':
			// The '"' comes next, as a quote.
		case c == '$' && i+1 < len(text) && (text[i+1] == '{' || text[i+1] == '('):
			end := expansionEnd(text, i)
			b.WriteString(text[i:end])
			i = end - 1
		case c == '\'' || c == '"' || c == '`':
			end := strings.IndexByte(text[i+1:], c)
			if c != '\'' {
				end = quoteEnd(text, i+1, c)
			}
			if end < 0 {
				b.WriteString(text[i:])
				return b.String()
			}
			b.WriteString(text[i : i+end+2])
			i += end + 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// quoteEnd returns the offset, from the index i of text, of the quote c
// that ends the quote that opens before i, where a backslash escapes the
// next character, or -1.
func quoteEnd(text string, i int, c byte) int {
	for j := i; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case c:
			return j - i
		}
	}
	return -1
}

// nestedOptions returns the options to parse a pattern or a replacement of
// a ${...} with. In the body of a here-document, the parser rewrote each
// $'...' of the word that no quotes hide, as extquote asks. bash leaves
// the others as a "$" and a quoted string, as it reads the word only when
// it expands it.
func (x *expander) nestedOptions() syntax.ParserOptions {
	opts := x.cfg.Options
	if x.heredoc {
		opts.NoDollarQuotes = true
	}
	return opts
}

// assignDefault assigns the word of ${x:=word} to the parameter, and
// appends the new value.
func (x *expander) assignDefault(p *pval, text *string, quoted bool) error {
	if p.list && p.v != nil && p.v.Kind() == Associative && !p.positional {
		// bash 5.3 assigns the element with the key @ or * of an
		// associative array, as in ${A[@]:=foo}.
		key := "@"
		if p.concat {
			key = "*"
		}
		p = &pval{name: p.name, v: p.v, varName: p.name, key: key, elem: true, assignable: true}
	}
	if !p.assignable || p.list {
		return &MessageError{Msg: p.assignName() + ": cannot assign in this way"}
	}
	value := ""
	if text != nil && *text != "" {
		sub := &expander{cfg: x.cfg, literal: true, opts: x.cfg.Options, assignRHS: !quoted, heredoc: x.heredoc}
		var pieces []syntax.WordPieceWithSource
		var err error
		if quoted {
			// As for the word of ${x:-word} (word).
			kind := syntax.DoubleQuotedTextWordInDoubleQuotes
			if x.heredoc {
				kind = syntax.DoubleQuotedTextWordInHereDocOrPrompt
			}
			stripped := stripDoubleQuotes(*text, !x.heredoc)
			text = &stripped
			pieces, err = parseDoubleQuotedText(*text, kind, x.cfg.Options)
			if err != nil {
				return unparsedText(*text, x.cfg.Options, func(text string) error {
					_, err := parseDoubleQuotedText(text, kind, x.cfg.Options)
					return err
				})
			}
		} else {
			pieces, err = parseWord(*text, x.cfg.Options)
		}
		if err != nil {
			return &BadSubstitutionError{Text: *text}
		}
		if err := sub.pieces(pieces, *text, quoted, false); err != nil {
			return err
		}
		value = join(sub.out)
	}
	var err error
	// A name reference that refers to nothing takes the value as the name
	// that it refers to, and the expansion gives that value, as in bash.
	pre := x.cfg.Env.Lookup(p.varName)
	unsetRef := !p.elem && pre != nil && !pre.IsSet() && strings.IndexByte(pre.Attrs(), 'n') >= 0
	if p.elem {
		err = x.cfg.Env.AssignElement(p.varName, p.key, value)
	} else {
		err = x.cfg.Env.Assign(p.varName, value)
	}
	if err != nil {
		return err
	}
	if unsetRef {
		x.emit(&pval{name: p.name, values: []string{value}, set: true}, quoted)
		return nil
	}
	// The value after the assignment can differ, as for a variable with
	// the integer attribute.
	x.emit(x.lookupKey(p), quoted)
	return nil
}

// lookupKey returns the value of the variable or of the element that p
// names, after an assignment to it.
func (x *expander) lookupKey(p *pval) *pval {
	np := &pval{name: p.name}
	v := x.cfg.Env.Lookup(p.varName)
	switch {
	case !p.elem:
		// A name reference to an element has no Var, and Param reads it.
		np.values = []string{""}
		np.values[0], np.set = x.cfg.Env.Param(p.varName)
	case v == nil:
	case v.Kind() == Associative:
		val, ok := v.Key(p.key)
		np.values, np.set = []string{val}, ok
	default:
		i, _ := strconv.ParseInt(p.key, 10, 64)
		val, ok, _ := v.Index(i)
		np.values, np.set = []string{val}, ok
	}
	return np
}

// mapValues applies f to each value of p, and appends the result.
func (x *expander) mapValues(p *pval, quoted bool, f func(string) string) {
	if !p.set && !p.list {
		if quoted {
			x.add("", true, false)
		}
		return
	}
	out := &pval{list: p.list, concat: p.concat, set: p.set, values: make([]string, len(p.values))}
	for i, v := range p.values {
		out.values[i] = f(v)
	}
	x.emit(out, quoted)
}

// remove expands ${x#pattern}, ${x##pattern}, ${x%pattern} and
// ${x%%pattern}.
func (x *expander) remove(p *pval, text *string, suffix, longest, quoted bool) error {
	if err := x.checkUnset(p); err != nil {
		return err
	}
	pat, err := x.patternOf(text)
	if err != nil {
		return err
	}
	cp := pattern.Compile(pat, x.cfg.patternMode())
	x.mapValues(p, quoted, func(v string) string {
		if suffix {
			if i, ok := cp.MatchSuffix(v, longest); ok {
				return v[:i]
			}
			return v
		}
		if n, ok := cp.MatchPrefix(v, longest); ok {
			return v[n:]
		}
		return v
	})
	return nil
}

// changeCase expands ${x^pattern}, ${x^^pattern}, ${x,pattern},
// ${x,,pattern}, ${x~pattern} and ${x~~pattern}. conv changes the case of
// each character that the pattern matches, or of the first character only
// with first. A nil or empty pattern matches any character.
func (x *expander) changeCase(p *pval, text *string, op caseOp, first, quoted bool) error {
	if err := x.checkUnset(p); err != nil {
		return err
	}
	pat, err := x.patternOf(text)
	if err != nil {
		return err
	}
	var cp *pattern.Pattern
	if pat != "" {
		cp = pattern.Compile(pat, x.cfg.patternMode())
	}
	x.mapValues(p, quoted, func(v string) string {
		return x.mapCase(v, op, first, cp)
	})
	return nil
}

// caseOp is a change of case.
type caseOp int

// The changes of case.
const (
	upperCase caseOp = iota
	lowerCase
	toggleCase
)

// mapCase changes the case of the characters of v that match cp, or of
// each character with a nil cp. With first, it changes the first
// character only. In a UTF-8 locale, a character is a UTF-8 sequence, and
// its case changes as Unicode says, as in bash. Otherwise, a character is
// a byte, and only ASCII letters change.
func (x *expander) mapCase(v string, op caseOp, first bool, cp *pattern.Pattern) string {
	var b strings.Builder
	for i := 0; i < len(v); {
		size := charLen(v, i, x.cfg.charMode())
		c := v[i : i+size]
		if (!first || i == 0) && (cp == nil || cp.Match(c)) {
			c = changeCharCase(c, op, x.cfg.charMode())
		}
		b.WriteString(c)
		i += size
	}
	return b.String()
}

// changeCharCase changes the case of the character c: one byte, or one
// character of the mode chars.
func changeCharCase(c string, op caseOp, chars pattern.Mode) string {
	if len(c) == 1 {
		conv := toggleByte
		switch op {
		case upperCase:
			conv = upperByte
		case lowerCase:
			conv = lowerByte
		}
		return string([]byte{conv(c[0])})
	}
	r, _ := pattern.DecodeRune(c, chars)
	switch {
	case r == utf8.RuneError:
		return c
	case op == upperCase || op == toggleCase && unicode.IsLower(r):
		r = unicode.ToUpper(r)
	case op == lowerCase || op == toggleCase && unicode.IsUpper(r):
		r = unicode.ToLower(r)
	default:
		return c
	}
	if b, ok := pattern.AppendRune(nil, r, chars); ok {
		return string(b)
	}
	return c
}

// upperByte returns the uppercase of an ASCII letter.
func upperByte(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - ('a' - 'A')
	}
	return c
}

// toggleByte returns the lowercase of an uppercase ASCII letter, and the
// uppercase of a lowercase one.
func toggleByte(c byte) byte {
	if u := upperByte(c); u != c {
		return u
	}
	return lowerByte(c)
}

// lowerByte returns the lowercase of an ASCII letter.
func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// replacement is the text of ${x/pattern/text}, read for the "&" of
// patsub_replacement: each part is text, or the match.
type replacement struct {
	parts []replacementPart
}

// replacementPart is a part of a replacement.
type replacementPart struct {
	text  string
	match bool
}

// expand returns the replacement for the match m.
func (r *replacement) expand(m string) string {
	var b strings.Builder
	for _, p := range r.parts {
		if p.match {
			b.WriteString(m)
		} else {
			b.WriteString(p.text)
		}
	}
	return b.String()
}

// replacementOf expands the text of ${x/pattern/text}. An unquoted "&"
// stands for the match, with patsub_replacement.
func (x *expander) replacementOf(text *string) (*replacement, error) {
	r := &replacement{}
	if text == nil || *text == "" {
		return r, nil
	}
	sub, err := expandWord(&expander{cfg: x.cfg, literal: true, splitList: x.inWord > 0, heredoc: x.heredoc}, x.nestedText(*text), x.nestedOptions())
	if err != nil {
		return nil, err
	}
	for _, c := range sub.out {
		switch {
		case c.brk:
			r.parts = append(r.parts, replacementPart{text: " "})
		case c.quoted || !x.cfg.PatsubReplacement:
			r.parts = append(r.parts, replacementPart{text: c.text})
		default:
			// A backslash before "&" or "\" makes it text, and goes.
			var b strings.Builder
			for i := 0; i < len(c.text); i++ {
				ch := c.text[i]
				switch {
				case ch == '\\' && i+1 < len(c.text) && (c.text[i+1] == '&' || c.text[i+1] == '\\'):
					i++
					b.WriteByte(c.text[i])
				case ch == '&':
					r.parts = append(r.parts, replacementPart{text: b.String()}, replacementPart{match: true})
					b.Reset()
				default:
					b.WriteByte(ch)
				}
			}
			r.parts = append(r.parts, replacementPart{text: b.String()})
		}
	}
	return r, nil
}

// replace expands ${x/pattern/text} and its kin.
func (x *expander) replace(p *pval, e *syntax.ParameterExprReplaceSubstring, quoted bool) error {
	if err := x.checkUnset(p); err != nil {
		return err
	}
	text := e.Pattern
	if (e.MatchKind == syntax.SubstringMatchKindPrefix || e.MatchKind == syntax.SubstringMatchKindSuffix) && strings.HasPrefix(text, "~") {
		// bash reads the # or the % of ${x/#pattern/text} as the start of
		// the pattern, so a tilde after it does not start the word and
		// stays a tilde.
		text = `\` + text
	}
	pat, err := x.patternOf(&text)
	if err != nil {
		return err
	}
	rep, err := x.replacementOf(e.Replacement)
	if err != nil {
		return err
	}
	cp := pattern.Compile(pat, x.cfg.MatchMode())
	if fixedLengthTooLong(pat) {
		// The pattern matches nothing, as in bash (see fixedLengthTooLong).
		x.mapValues(p, quoted, func(v string) string { return v })
		return nil
	}
	x.mapValues(p, quoted, func(v string) string {
		return replaceIn(v, pat, cp, rep, e.MatchKind)
	})
	return nil
}

// fixedLengthTooLong reports whether the pattern pat of ${x/pattern/text}
// holds a bracket expression that starts with "!" or "^" and then "]", as
// [^]] does, and no "*" and no extended glob. umatchlen of bash finds the
// length of the text that such a pattern matches. It ends the bracket
// expression at that "]", and so counts one character too many. bash then
// tries only texts of that length, and the pattern never matches. ${x#[^]]}
// and ${x%[^]]} do not count the length, and match.
func fixedLengthTooLong(pat string) bool {
	broken := false
	for i := 0; i < len(pat); i++ {
		switch c := pat[i]; {
		case c == '\\':
			i++
		case c == '*':
			return false
		case strings.IndexByte("?+@!", c) >= 0 && i+1 < len(pat) && pat[i+1] == '(':
			return false
		case c == '[' && i+2 < len(pat) && (pat[i+1] == '!' || pat[i+1] == '^') && pat[i+2] == ']':
			broken = true
		}
	}
	return broken
}

// replaceIn replaces the matches of the pattern cp, whose text is pat, in
// v, as bash does. Of the matches that start at one offset, the longest
// wins. With an empty pattern, only the forms with # and % insert the
// text.
func replaceIn(v, pat string, cp *pattern.Pattern, rep *replacement, kind syntax.SubstringMatchKind) string {
	switch kind {
	case syntax.SubstringMatchKindPrefix:
		if n, ok := cp.MatchPrefix(v, true); ok {
			return rep.expand(v[:n]) + v[n:]
		}
		return v
	case syntax.SubstringMatchKindSuffix:
		if i, ok := cp.MatchSuffix(v, true); ok {
			return v[:i] + rep.expand(v[i:])
		}
		return v
	}
	if pat == "" {
		return v
	}
	if v == "" {
		// A pattern that matches the empty value replaces it, as in bash.
		if cp.Match("") {
			return rep.expand("")
		}
		return v
	}
	var b strings.Builder
	i := 0
	for i < len(v) {
		start, end, ok := cp.Find(v, i)
		if !ok || start >= len(v) && start == end {
			break
		}
		b.WriteString(v[i:start])
		b.WriteString(rep.expand(v[start:end]))
		if end == start {
			// An empty match moves on by one character, which it keeps.
			end = cp.Next(v, start)
			b.WriteString(v[start:end])
		}
		i = end
		if kind == syntax.SubstringMatchKindFirstOccurrence {
			break
		}
	}
	b.WriteString(v[i:])
	return b.String()
}

// nameArithError puts the name of the parameter p before an error of the
// arithmetic of ${x:offset:length}, as bash does. Another error, such as a
// bad substitution in the offset, is returned as it is.
func nameArithError(p syntax.Parameter, err error) error {
	var ae *arith.Error
	if !errors.As(err, &ae) {
		return err
	}
	var name string
	switch q := p.(type) {
	case *syntax.ParameterPositional:
		name = strconv.FormatUint(uint64(q.N), 10)
	case *syntax.ParameterSpecial:
		name = q.Param.String()
	case *syntax.ParameterNamed:
		name = q.Name
	case *syntax.ParameterNamedWithIndex:
		name = q.Name + "[" + q.Index + "]"
	case *syntax.ParameterNamedWithAllIndices:
		name = q.Name + "[@]"
		if q.Concatenate {
			name = q.Name + "[*]"
		}
	default:
		name = p.String()
	}
	return &ArithNameError{Name: name, Err: err}
}

// substring expands ${x:offset:length}. Of a list, it takes the fields
// from the offset. The offset and the length are not evaluated when the
// parameter is not set.
func (x *expander) substring(p *pval, e *syntax.ParameterExprSubstring, quoted bool) error {
	if err := x.checkUnset(p); err != nil {
		return err
	}
	// $@ with no positional parameters still holds $0 at the offset 0.
	if !p.set && !p.positional {
		if quoted && !p.list {
			x.add("", true, false)
		}
		if p.list && quoted {
			x.emptyAt = true
		}
		return nil
	}
	off, err := Arith(x.cfg, e.Offset.Value)
	if err != nil {
		return nameArithError(e.Parameter, err)
	}
	length, hasLen := int64(0), e.Length != nil
	if hasLen {
		if length, err = Arith(x.cfg, e.Length.Value); err != nil {
			return nameArithError(e.Parameter, err)
		}
	}
	if !p.list || p.scalar1 {
		s := p.scalar()
		// at holds the offset in bytes of each character, and of the end.
		var at []int
		if chars := x.cfg.charMode(); chars != 0 && !isASCII(s) {
			for i := 0; i < len(s); i += charLen(s, i, chars) {
				at = append(at, i)
			}
			at = append(at, len(s))
		}
		n := int64(len(s))
		if at != nil {
			n = int64(len(at) - 1)
		}
		if off < 0 {
			off += n
		}
		if off < 0 || off > n {
			x.add("", quoted, !quoted)
			return nil
		}
		end := n
		if hasLen {
			if length < 0 {
				end = n + length
				if end < off {
					return &MessageError{Msg: e.Length.Value + ": substring expression < 0"}
				}
			} else if off+length < n {
				end = off + length
			}
		}
		if at != nil {
			off, end = int64(at[off]), int64(at[end])
		}
		x.add(s[off:end], quoted, !quoted)
		return nil
	}
	// An offset past the end gives no field, even with a negative length,
	// which is an error otherwise. The end is the count of the
	// parameters with $0 for $@, the highest index of an indexed array,
	// and the count of the elements of an associative array.
	all, start := p.values, int64(-1)
	switch {
	case p.positional:
		all = append([]string{x.dollarZero()}, p.values...)
		if off < 0 {
			off += int64(len(all))
		}
		if off >= 0 && off <= int64(len(all)) {
			start = off
		}
	case p.indexed && len(p.values) > 0:
		// As in bash, n wraps around to the lowest integer when the
		// highest index is the highest integer. A negative offset then
		// gives no field.
		keys := p.indices()
		last := keys[len(keys)-1]
		if off < 0 {
			if off += last + 1; off > last+1 {
				off = -1
			}
		}
		if off >= 0 && off <= last {
			start = int64(len(keys))
			for i, k := range keys {
				if k >= off {
					start = int64(i)
					break
				}
			}
		}
	case p.v != nil && p.v.Kind() == Associative:
		// As in bash, assoc_subrange starts one element before the
		// offset, so that the offsets 0 and 1 both start at the first
		// element. A negative offset counts back from one past the
		// count of the elements. It takes one element for the length 0.
		n := int64(len(all))
		if off < 0 {
			off += n + 1
		}
		if off >= 0 && off <= n {
			start = max(off-1, 0)
		}
		if hasLen && length == 0 {
			length = 1
		}
	default:
		if off < 0 {
			off += int64(len(all))
		}
		if off >= 0 && off <= int64(len(all)) {
			start = off
		}
	}
	var values []string
	if start >= 0 {
		if hasLen && length < 0 {
			return &MessageError{Msg: e.Length.Value + ": substring expression < 0"}
		}
		values = all[start:]
		if hasLen && int64(len(values)) > length {
			values = values[:length]
		}
	}
	if x.assignRHS && p.concat && !quoted {
		stripped := make([]string, len(values))
		for i, v := range values {
			stripped[i] = removeQuoteMarks(v)
		}
		values = stripped
	}
	x.emitList(values, p.concat, quoted)
	return nil
}

// The bytes that bash uses inside a word to mark quoted text: CTLESC
// before a quoted byte, and CTLNUL for a quoted empty string.
const (
	ctlEsc = '\x01'
	ctlNul = '\x7f'
)

// removeQuoteMarks removes the quote marks of bash from s, as the removal of
// quotes of bash removes them from a word: a CTLESC keeps the byte after it
// and goes, and a CTLNUL goes.
func removeQuoteMarks(s string) string {
	if strings.IndexByte(s, ctlEsc) < 0 && strings.IndexByte(s, ctlNul) < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ctlEsc:
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case ctlNul:
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// charCount returns the number of characters of s: of bytes, or of the
// characters of a UTF-8 or a Big5 locale, where each byte that starts no
// valid character counts as one, as in bash.
func (x *expander) charCount(s string) int {
	return pattern.RuneCount(s, x.cfg.charMode())
}

// isASCII reports whether s holds only ASCII characters.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// dollarZero returns $0.
func (x *expander) dollarZero() string {
	v, _ := x.cfg.Env.Param("0")
	return v
}

// formatInt returns n in decimal.
func formatInt(n int64) string {
	return strconv.FormatInt(n, 10)
}

// assignName returns how bash names a parameter that ${x:=word} cannot
// assign: $1 for a positional parameter, even when the word wrote ${1}.
func (p *pval) assignName() string {
	if p.varName == "" && !strings.HasPrefix(p.name, "$") {
		return "$" + p.name
	}
	return p.name
}

// stripDoubleQuotes returns text, the word of ${x:-word} in double quotes,
// in the body of a here-document or in a prompt, without its double
// quotes, as string_extract_double_quoted of bash does with SX_STRIPDQ
// before it expands the word. So "${u:-x"$y"y}" expands $yy. A backslash
// stays, except between a pair of the quotes before a character that it
// does not escape in double quotes. The text of a $(...), a ${...} and a
// `...` stays as it is.
//
// bash parses a word in double quotes when it reads the script (dquote).
// It then decodes a $'...', which stays here for the parser, and drops the
// "$" of a $"...". bash reads the word in a here-document or a prompt only
// when it expands it, so a $"x" there becomes $x, which expands as a
// parameter.
func stripDoubleQuotes(text string, dquote bool) string {
	if strings.IndexByte(text, '"') < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	inQuotes := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case dquote && !inQuotes && strings.HasPrefix(text[i:], "$'"):
			end := ansiCEnd(text, i+2)
			b.WriteString(text[i:end])
			i = end - 1
		case dquote && !inQuotes && strings.HasPrefix(text[i:], `$"`):
			inQuotes = true
			i++
		case c == '\\' && i+1 < len(text):
			next := text[i+1]
			if !inQuotes || strings.IndexByte("$`\"\\\n", next) >= 0 {
				b.WriteByte('\\')
			}
			b.WriteByte(next)
			i++
		case c == '`' || c == '$' && i+1 < len(text) && (text[i+1] == '(' || text[i+1] == '{'):
			end := expansionEnd(text, i)
			b.WriteString(text[i:end])
			i = end - 1
		case c == '"':
			inQuotes = !inQuotes
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// ansiCEnd returns the index after the quote that closes the $'...' whose
// text starts at the index i of text, or the length of text.
func ansiCEnd(text string, i int) int {
	for ; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '\'':
			return i + 1
		}
	}
	return len(text)
}
