package syntax

// This file ports src/word.rs of brush-parser.
//
// It holds the rules of the grammar of words that parse an assignment. See
// word_grammar.go.

// nameEqualsResult is the result of the rule name_equals: the target of an
// assignment, and whether the assignment adds to the value (+=).
type nameEqualsResult struct {
	name     AssignmentName
	appended bool
}

// arrayElementText is the result of the rule literal_array_element: the
// text of the key of an element, if it has one, the text of its value, and
// whether the value adds to the element.
type arrayElementText struct {
	key      string
	hasKey   bool
	value    string
	appended bool
}

// nameEqualsScalarValue parses an assignment of a scalar. Its location is
// the zero Span.
//
//	pub(crate) rule name_equals_scalar_value() -> ast::Assignment =
//	    nae:name_equals() value:assigned_scalar_value() {
//	        let (name, append) = nae;
//	        ast::Assignment { name, value, append, loc: SourceSpan::default() }
//	    }
func (p *wordParser) nameEqualsScalarValue(pos int) (Assignment, int, bool) {
	ne, next, ok := p.nameEquals(pos)
	if !ok {
		return Assignment{}, pos, false
	}
	value, end := p.assignedScalarValue(next)
	return Assignment{Name: ne.name, Value: value, Append: ne.appended}, end, true
}

// nameEquals parses the target of an assignment, and "=" or "+=".
//
//	pub(crate) rule name_equals() -> (ast::AssignmentName, bool) =
//	    name:assignment_name() append:("+"?) "=" {
//	        (name, append.is_some())
//	    }
func (p *wordParser) nameEquals(pos int) (nameEqualsResult, int, bool) {
	name, next, ok := p.assignmentName(pos)
	if !ok {
		return nameEqualsResult{}, pos, false
	}
	appended := false
	if after, ok := p.lit(next, "+"); ok {
		next, appended = after, true
	}
	end, ok := p.lit(next, "=")
	if !ok {
		return nameEqualsResult{}, pos, false
	}
	return nameEqualsResult{name: name, appended: appended}, end, true
}

// literalArrayElement parses the text of an element of an array, such as
// "[2]=b" or "a".
//
//	pub(crate) rule literal_array_element() -> (Option<String>, String) =
//	    "[" inner:$((!"]" [_])*) "]=" value:$([_]*) {
//	        (Some(inner.to_owned()), value.to_owned())
//	    } /
//	    value:$([_]+) {
//	        (None, value.to_owned())
//	    }
//
// The port departs from brush here (W29). brush reads "[2]+=b" as a value
// with no key. bash adds b to the element 2, so the port reads "]+=" as
// well as "]=", and marks the element as one that adds.
func (p *wordParser) literalArrayElement(pos int) (arrayElementText, int, bool) {
	if start, ok := p.lit(pos, "["); ok {
		end := start
		if close, ok := SubscriptEnd(p.input, pos); ok {
			// bash finds the end of the key as it finds the end of a
			// subscript, so that [\]]=x and ["]"]=x have the key "]".
			// brush ends the key at the first "]".
			end = close
		}
		for !p.peekLit(end, "]") {
			next, ok := p.anyChar(end)
			if !ok {
				break
			}
			end = next
		}
		for _, op := range []string{"]=", "]+="} {
			if valueStart, ok := p.lit(end, op); ok {
				valueEnd := p.anyStar(valueStart)
				return arrayElementText{
					key:      p.input[start:end],
					hasKey:   true,
					value:    p.input[valueStart:valueEnd],
					appended: op == "]+=",
				}, valueEnd, true
			}
		}
	}
	end, ok := p.anyChar(pos)
	if !ok {
		return arrayElementText{}, pos, false
	}
	end = p.anyStar(end)
	return arrayElementText{value: p.input[pos:end]}, end, true
}

// assignmentName parses the target of an assignment: an element of an
// array, or a variable.
//
//	rule assignment_name() -> ast::AssignmentName =
//	    aen:array_element_name() {
//	        let (name, index) = aen;
//	        ast::AssignmentName::ArrayElementName(name.to_owned(), index.to_owned())
//	    } /
//	    name:assigned_scalar_name() {
//	        ast::AssignmentName::VariableName(name.to_owned())
//	    }
func (p *wordParser) assignmentName(pos int) (AssignmentName, int, bool) {
	if name, index, end, ok := p.arrayElementName(pos); ok {
		return &AssignmentNameArrayElementName{Name: name, Index: index}, end, true
	}
	if name, end, ok := p.assignedScalarName(pos); ok {
		return &AssignmentNameVariableName{Name: name}, end, true
	}
	return nil, pos, false
}

// arrayElementName parses the name of an element of an array, such as
// a[1]. It returns the name and the text of the index.
//
//	rule array_element_name() -> (&'input str, &'input str) =
//	    name:assigned_scalar_name() "[" ai:array_index() "]" { (name, ai) }
func (p *wordParser) arrayElementName(pos int) (string, string, int, bool) {
	name, next, ok := p.assignedScalarName(pos)
	if !ok {
		return "", "", pos, false
	}
	next, ok = p.lit(next, "[")
	if !ok {
		return "", "", pos, false
	}
	index, next := p.arrayIndex(next)
	end, ok := p.lit(next, "]")
	if !ok {
		return "", "", pos, false
	}
	return name, index, end, true
}

// arrayIndex parses the index of an element of an array. It always
// matches.
//
//	rule array_index() -> &'input str =
//	    $(arithmetic_word(<"]">))
//
// The port departs from brush. As in bash, a "[" in the index needs a "]"
// of its own, so that the index of a[ i[1] ]=1 is " i[1] ". brush ends the
// index at the first "]" that does not close the name of an element right
// after it.
func (p *wordParser) arrayIndex(pos int) (string, int) {
	end := pos
	for {
		end = p.arithmeticWord(end, p.stopAt("[]", `['[' | ']']`))
		next, ok := p.lit(end, "[")
		if !ok {
			break
		}
		_, inner := p.arrayIndex(next)
		closed, ok := p.lit(inner, "]")
		if !ok {
			break
		}
		end = closed
	}
	return p.input[pos:end], end
}

// assignedScalarName parses the name of a variable.
//
//	rule assigned_scalar_name() -> &'input str =
//	    $(alpha_or_underscore() non_first_variable_char()*)
//
//	rule non_first_variable_char() -> () =
//	    ['_' | '0'..='9' | 'a'..='z' | 'A'..='Z'] {}
//
//	rule alpha_or_underscore() -> () =
//	    ['_' | 'a'..='z' | 'A'..='Z'] {}
func (p *wordParser) assignedScalarName(pos int) (string, int, bool) {
	_, next, ok := p.char(pos, isAlphaOrUnderscore, `['_' | 'a'..='z' | 'A'..='Z']`)
	if !ok {
		return "", pos, false
	}
	end := p.many0(next, isNameChar, `['_' | '0'..='9' | 'a'..='z' | 'A'..='Z']`)
	return p.input[pos:end], end, true
}

// assignedScalarValue parses the value of an assignment of a scalar, which
// is the rest of the text. It always matches.
//
//	rule assigned_scalar_value() -> ast::AssignmentValue =
//	    v:$([_]*) { ast::AssignmentValue::Scalar(ast::Word::from(v.to_owned())) }
func (p *wordParser) assignedScalarValue(pos int) (AssignmentValue, int) {
	end := p.anyStar(pos)
	return &AssignmentValueScalar{Word: NewWord(p.input[pos:end])}, end
}
