package expand

// This file follows the transformations of src/expansion.rs of brush-core,
// ${x@op}, and the quoting of values that they and declare -p share.

import (
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/syntax"
)

// transform expands ${x@op}.
func (x *expander) transform(p *pval, op syntax.ParameterTransformOp, quoted bool) error {
	switch op.(type) {
	case *syntax.ParameterTransformOpToAttributeFlags, *syntax.ParameterTransformOpToAssignmentLogic:
		// For ${a@a} and ${a@A}, bash counts an array as set when it has
		// an element, even when it has no element 0.
		if p.v != nil && p.v.Kind() != Scalar && len(p.v.Keys()) > 0 {
			break
		}
		if err := x.checkUnset(p); err != nil {
			return err
		}
	default:
		if err := x.checkUnset(p); err != nil {
			return err
		}
	}
	switch op := op.(type) {
	case *syntax.ParameterTransformOpQuoted:
		x.mapValues(p, quoted, QuoteShell)
	case *syntax.ParameterTransformOpExpandEscapeSequences:
		enc := x.cfg.codeset()
		x.mapValues(p, quoted, func(v string) string { return syntax.ANSICWith(v, enc) })
	case *syntax.ParameterTransformOpPromptExpand:
		if x.cfg.Prompt == nil {
			x.mapValues(p, quoted, promptEscapes)
			break
		}
		var err error
		x.mapValues(p, quoted, func(v string) string {
			if err != nil {
				return v
			}
			var out string
			out, err = x.cfg.Prompt(v)
			return out
		})
		if err != nil {
			return err
		}
	case *syntax.ParameterTransformOpToUpperCase:
		x.mapValues(p, quoted, func(v string) string { return x.mapCase(v, upperCase, false, nil) })
	case *syntax.ParameterTransformOpToLowerCase:
		x.mapValues(p, quoted, func(v string) string { return x.mapCase(v, lowerCase, false, nil) })
	case *syntax.ParameterTransformOpCapitalizeInitial:
		x.mapValues(p, quoted, func(v string) string { return x.mapCase(v, upperCase, true, nil) })
	case *syntax.ParameterTransformOpToAttributeFlags:
		attrs := ""
		if p.v != nil && (p.set || p.v.IsSet() || p.v.Attrs() != "") {
			attrs = p.v.Attrs()
		}
		if p.list && attrs != "" && !p.v.IsSet() {
			// A variable with attributes and no value has one field, as
			// in bash.
			x.add(attrs, quoted, !quoted)
			return nil
		}
		if p.list {
			out := make([]string, len(p.values))
			for i := range out {
				out[i] = attrs
			}
			x.emitList(out, p.concat, quoted)
			return nil
		}
		x.add(attrs, quoted, !quoted)
	case *syntax.ParameterTransformOpToAssignmentLogic:
		x.assignmentLogic(p, quoted)
	case *syntax.ParameterTransformOpPossiblyQuoteWithArraysExpanded:
		x.keysAndValues(p, op.SeparateWords, quoted)
	}
	return nil
}

// assignmentLogic expands ${x@A}: an assignment, or a declare command, that
// sets the parameter to its value.
func (x *expander) assignmentLogic(p *pval, quoted bool) {
	if p.positional {
		// ${@@A} is the set command that sets the positional parameters.
		if len(p.values) == 0 {
			x.emptyAt = x.emptyAt || quoted
			return
		}
		words := []string{"set", "--"}
		for _, v := range p.values {
			words = append(words, QuoteShell(v))
		}
		if p.concat || !quoted {
			x.add(strings.Join(words, " "), quoted, !quoted)
			return
		}
		x.emitList(words, false, quoted)
		return
	}
	if p.v == nil || !p.set && p.v.Attrs() == "" {
		if quoted {
			x.add("", true, false)
		}
		return
	}
	attrs := p.v.Attrs()
	name := p.varName
	if name == "" {
		name = p.name
	}
	name = x.refTarget(name)
	if p.list && p.v.Kind() != Scalar {
		body := name + "=" + ArrayLiteral(p.v)
		if !p.v.IsSet() {
			body = name
		}
		if p.concat || !quoted {
			x.add("declare -"+attrs+" "+body, quoted, !quoted)
			return
		}
		x.emitList([]string{"declare", "-" + attrs, body}, false, quoted)
		return
	}
	text := name + "=" + QuoteShell(p.scalar())
	if !p.set {
		text = name
	}
	if attrs != "" {
		text = "declare -" + attrs + " " + text
	}
	x.add(text, quoted, !quoted)
}

// refTarget returns the variable that the name reference name refers to,
// through each name reference on the way, or name when it is no name
// reference. ${ref@A} names the variable that ref refers to, as in bash.
func (x *expander) refTarget(name string) string {
	refs, ok := x.cfg.Env.(NameRefs)
	if !ok {
		return name
	}
	for range 16 {
		target, ok := refs.RefName(name)
		if !ok || strings.ContainsRune(target, '[') {
			break
		}
		name = target
	}
	return name
}

// keysAndValues expands ${a[@]@K} and ${a[@]@k}: the key and the value of
// each element. @K makes one string, with each value quoted. @k makes a
// field of each key and each value.
func (x *expander) keysAndValues(p *pval, separate, quoted bool) {
	if !p.list || p.v == nil || p.v.Kind() == Scalar {
		x.mapValues(p, quoted, QuoteShell)
		return
	}
	keys, values := p.v.Keys(), p.v.Values()
	if separate {
		var out []string
		for i, k := range keys {
			out = append(out, k, values[i])
		}
		x.emitList(out, p.concat, quoted)
		return
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(' ')
		}
		if p.v.Kind() == Associative {
			k = QuoteKey(k)
		}
		b.WriteString(k + " " + QuoteDouble(values[i]))
	}
	if p.v.Kind() == Associative && len(keys) > 0 {
		b.WriteByte(' ')
	}
	x.add(b.String(), quoted, !quoted)
}

// ArrayLiteral returns the value of the array v as declare -p prints it,
// such as ([0]="a" [1]="b"). An associative array has a space before its
// ")", as in bash.
func ArrayLiteral(v Var) string {
	keys, values := v.Keys(), v.Values()
	var b strings.Builder
	b.WriteByte('(')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(' ')
		}
		if v.Kind() == Associative {
			k = QuoteKey(k)
		}
		b.WriteString("[" + k + "]=" + QuoteDouble(values[i]))
	}
	if v.Kind() == Associative && len(keys) > 0 {
		b.WriteByte(' ')
	}
	b.WriteByte(')')
	return b.String()
}

// QuoteKey quotes the key of an associative array as bash prints it: as
// it is, unless it holds a character that is special to the shell.
func QuoteKey(k string) string {
	if k == "" || k == "@" || strings.ContainsAny(k, " \t\n'\"\\|&;()<>!{}*[?]^$`") ||
		k[0] == '~' || k[0] == '#' || hasControl(k) {
		return QuoteDouble(k)
	}
	return k
}

// QuoteDouble quotes a value as declare -p prints it: in double quotes,
// or as an ANSI-C quote when it holds a control character.
func QuoteDouble(v string) string {
	if hasControl(v) {
		return ansiQuote(v)
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(v); i++ {
		if strings.IndexByte("\"\\$`", v[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(v[i])
	}
	b.WriteByte('"')
	return b.String()
}

// QuoteShell quotes a value as ${x@Q} gives it: in single quotes, or as an
// ANSI-C quote when it holds a control character.
func QuoteShell(v string) string {
	switch {
	case hasControl(v):
		return ansiQuote(v)
	case v == "'":
		return `\'`
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// hasControl reports whether v holds a byte that bash prints in $'...':
// a control character of ASCII or of Latin-1, or a byte that is not a
// part of a valid UTF-8 sequence.
func hasControl(v string) bool {
	for i := 0; i < len(v); {
		r, size := utf8.DecodeRuneInString(v[i:])
		if isControl(r, size) {
			return true
		}
		i += size
	}
	return false
}

// isControl reports whether the rune r, of size bytes, is a control
// character or a byte that is not valid UTF-8.
func isControl(r rune, size int) bool {
	return r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 || r == utf8.RuneError && size == 1
}

// QuoteANSI quotes v as $'...', as ansic_quote of bash does. Each byte of
// a control character, and each byte that is not valid UTF-8, is an octal
// escape.
func QuoteANSI(v string) string {
	return ansiQuote(v)
}

// ansiQuote quotes v as $'...'. Each byte of a control character, and each
// byte that is not valid UTF-8, is an octal escape, as in bash.
func ansiQuote(v string) string {
	var b strings.Builder
	b.WriteString("$'")
	for i := 0; i < len(v); {
		r, size := utf8.DecodeRuneInString(v[i:])
		c := v[i]
		switch {
		case c == '\a':
			b.WriteString(`\a`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == 0x1b:
			b.WriteString(`\E`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\v':
			b.WriteString(`\v`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\'':
			b.WriteString(`\'`)
		case isControl(r, size):
			for _, c := range []byte(v[i : i+size]) {
				b.WriteString(`\` + string('0'+c>>6) + string('0'+c>>3&7) + string('0'+c&7))
			}
		default:
			b.WriteString(v[i : i+size])
		}
		i += size
	}
	b.WriteByte('\'')
	return b.String()
}

// promptEscapes expands the escapes of a prompt that do not depend on the
// terminal or the time, for ${x@P}: \a, \e, \n, \r, \\, \$, and \[ and \],
// which it removes. It is the fallback when Config.Prompt is nil.
func promptEscapes(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'a':
			b.WriteByte('\a')
		case 'e':
			b.WriteByte(0x1b)
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		case '$':
			b.WriteByte('$')
		case '[', ']':
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
