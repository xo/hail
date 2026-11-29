package expand

// This file follows the transformations of src/expansion.rs of brush-core,
// ${x@op}, and the quoting of values that they and declare -p share.

import (
	"strings"

	"github.com/xo/hail/syntax"
)

// transform expands ${x@op}.
func (x *expander) transform(p *pval, op syntax.ParameterTransformOp, quoted bool) error {
	if err := x.checkUnset(p); err != nil {
		return err
	}
	switch op := op.(type) {
	case *syntax.ParameterTransformOpQuoted:
		x.mapValues(p, quoted, QuoteShell)
	case *syntax.ParameterTransformOpExpandEscapeSequences:
		x.mapValues(p, quoted, syntax.ANSIC)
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
		x.mapValues(p, quoted, upperASCII)
	case *syntax.ParameterTransformOpToLowerCase:
		x.mapValues(p, quoted, lowerASCII)
	case *syntax.ParameterTransformOpCapitalizeInitial:
		x.mapValues(p, quoted, func(v string) string {
			if v == "" {
				return v
			}
			return string(upperByte(v[0])) + v[1:]
		})
	case *syntax.ParameterTransformOpToAttributeFlags:
		attrs := ""
		if p.v != nil && (p.set || p.v.IsSet() || p.v.Attrs() != "") {
			attrs = p.v.Attrs()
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
	if p.list && p.v.Kind() != Scalar {
		body := name + "=" + ArrayLiteral(p.v)
		if !p.set {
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
		k[0] == '~' || k[0] == '#' {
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

// hasControl reports whether v holds a control character.
func hasControl(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] == 0x7f {
			return true
		}
	}
	return false
}

// ansiQuote quotes v as $'...'.
func ansiQuote(v string) string {
	var b strings.Builder
	b.WriteString("$'")
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch c {
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case 0x1b:
			b.WriteString(`\E`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		default:
			if c < 0x20 || c == 0x7f {
				b.WriteString(`\` + string('0'+c>>6) + string('0'+c>>3&7) + string('0'+c&7))
				continue
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// upperASCII returns s with its ASCII letters in uppercase.
func upperASCII(s string) string {
	b := []byte(s)
	for i := range b {
		b[i] = upperByte(b[i])
	}
	return string(b)
}

// lowerASCII returns s with its ASCII letters in lowercase.
func lowerASCII(s string) string {
	b := []byte(s)
	for i := range b {
		b[i] = lowerByte(b[i])
	}
	return string(b)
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
