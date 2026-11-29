package syntax

// This file ports src/word.rs of brush-parser.
//
// It holds a method ron for each type of the parser of words. The method
// writes the value as the derive of serde::Serialize in brush-parser does,
// so that the tests can compare a result with the snapshots of brush-parser.

import "strconv"

// parseTestResults is the value that the snapshot tests of the parser of
// words of brush-parser hold: the input, and its pieces.
type parseTestResults struct {
	input  string
	result []WordPieceWithSource
}

// ron writes the result as a ParseTestResults of brush-parser.
func (tr parseTestResults) ron(r *ron) {
	r.strct("ParseTestResults",
		field{"input", func() { r.str(tr.input) }},
		field{"result", func() { r.pieces(tr.result) }},
	)
}

// pieces writes a Vec<WordPieceWithSource>.
func (r *ron) pieces(ps []WordPieceWithSource) {
	r.seq(len(ps), func(i int) { ps[i].ron(r) })
}

// optStr writes an Option<String>.
func (r *ron) optStr(s *string) {
	r.option(s != nil, func() { r.str(*s) })
}

// char writes a char, in single quotes.
func (r *ron) char(c rune) {
	switch c {
	case '\'':
		r.raw(`'\''`)
	case '\\':
		r.raw(`'\\'`)
	default:
		r.raw("'" + string(c) + "'")
	}
}

func (p WordPieceWithSource) ron(r *ron) {
	r.strct("WordPieceWithSource",
		field{"piece", func() { r.node(p.Piece) }},
		field{"start_index", func() { r.int(p.StartIndex) }},
		field{"end_index", func() { r.int(p.EndIndex) }},
	)
}

func (p *WordPieceText) ron(r *ron) {
	r.tuple("Text", func() { r.str(p.Text) })
}

func (p *WordPieceSingleQuotedText) ron(r *ron) {
	r.tuple("SingleQuotedText", func() { r.str(p.Text) })
}

func (p *WordPieceAnsiCQuotedText) ron(r *ron) {
	r.tuple("AnsiCQuotedText", func() { r.str(p.Text) })
}

// ron writes the piece as BadSubstitution("..."). brush has no such piece
// (W29), so no snapshot holds one.
func (p *WordPieceBadSubstitution) ron(r *ron) {
	r.tuple("BadSubstitution", func() { r.str(p.Text) })
}

// ron writes the piece as ProcessSubstitution(Read, "..."). brush has no
// such piece, so no snapshot holds one.
func (p *WordPieceProcessSubstitution) ron(r *ron) {
	r.tuple("ProcessSubstitution", func() { p.Kind.ron(r) }, func() { r.str(p.Command) })
}

// ron writes the piece as FunctionSubstitution("...", false). brush has no
// such piece (W42), so no snapshot holds one.
func (p *WordPieceFunctionSubstitution) ron(r *ron) {
	r.tuple("FunctionSubstitution", func() { r.str(p.Command) }, func() { r.boolean(p.Value) })
}

func (p *WordPieceDoubleQuotedSequence) ron(r *ron) {
	r.tuple("DoubleQuotedSequence", func() { r.pieces(p.Pieces) })
}

func (p *WordPieceGettextDoubleQuotedSequence) ron(r *ron) {
	r.tuple("GettextDoubleQuotedSequence", func() { r.pieces(p.Pieces) })
}

func (p *WordPieceTildeExpansion) ron(r *ron) {
	r.tuple("TildeExpansion", func() { r.node(p.Expr) })
}

func (p *WordPieceParameterExpansion) ron(r *ron) {
	r.tuple("ParameterExpansion", func() { r.node(p.Expr) })
}

func (p *WordPieceCommandSubstitution) ron(r *ron) {
	r.tuple("CommandSubstitution", func() { r.str(p.Command) })
}

func (p *WordPieceBackquotedCommandSubstitution) ron(r *ron) {
	r.tuple("BackquotedCommandSubstitution", func() { r.str(p.Command) })
}

func (p *WordPieceEscapeSequence) ron(r *ron) {
	r.tuple("EscapeSequence", func() { r.str(p.Text) })
}

func (p *WordPieceArithmeticExpression) ron(r *ron) {
	r.tuple("ArithmeticExpression", func() { p.Expr.ron(r) })
}

func (*TildeExprHome) ron(r *ron)          { r.unit("Home") }
func (*TildeExprWorkingDir) ron(r *ron)    { r.unit("WorkingDir") }
func (*TildeExprOldWorkingDir) ron(r *ron) { r.unit("OldWorkingDir") }

func (e *TildeExprUserHome) ron(r *ron) {
	r.tuple("UserHome", func() { r.str(e.User) })
}

func (e *TildeExprNthDirFromTopOfDirStack) ron(r *ron) {
	r.strct("NthDirFromTopOfDirStack",
		field{"n", func() { r.int(e.N) }},
		field{"plus_used", func() { r.boolean(e.PlusUsed) }},
	)
}

func (e *TildeExprNthDirFromBottomOfDirStack) ron(r *ron) {
	r.strct("NthDirFromBottomOfDirStack",
		field{"n", func() { r.int(e.N) }},
	)
}

func (t ParameterTestType) ron(r *ron) { r.unit(t.String()) }

func (k SubstringMatchKind) ron(r *ron) { r.unit(k.String()) }

func (p *ParameterPositional) ron(r *ron) {
	r.tuple("Positional", func() { r.raw(strconv.FormatUint(uint64(p.N), 10)) })
}

func (p *ParameterSpecial) ron(r *ron) {
	r.tuple("Special", func() { r.node(p.Param) })
}

func (p *ParameterNamed) ron(r *ron) {
	r.tuple("Named", func() { r.str(p.Name) })
}

func (p *ParameterNamedWithIndex) ron(r *ron) {
	r.strct("NamedWithIndex",
		field{"name", func() { r.str(p.Name) }},
		field{"index", func() { r.str(p.Index) }},
	)
}

func (p *ParameterNamedWithAllIndices) ron(r *ron) {
	r.strct("NamedWithAllIndices",
		field{"name", func() { r.str(p.Name) }},
		field{"concatenate", func() { r.boolean(p.Concatenate) }},
	)
}

func (p *SpecialParameterAllPositionalParameters) ron(r *ron) {
	r.strct("AllPositionalParameters",
		field{"concatenate", func() { r.boolean(p.Concatenate) }},
	)
}

func (*SpecialParameterPositionalParameterCount) ron(r *ron) { r.unit("PositionalParameterCount") }
func (*SpecialParameterLastExitStatus) ron(r *ron)           { r.unit("LastExitStatus") }
func (*SpecialParameterCurrentOptionFlags) ron(r *ron)       { r.unit("CurrentOptionFlags") }
func (*SpecialParameterProcessID) ron(r *ron)                { r.unit("ProcessId") }
func (*SpecialParameterLastBackgroundProcessID) ron(r *ron)  { r.unit("LastBackgroundProcessId") }
func (*SpecialParameterShellName) ron(r *ron)                { r.unit("ShellName") }

// paramFields returns the fields parameter and indirect, which most forms
// of ParameterExpr start with.
func paramFields(r *ron, param Parameter, indirect bool) []field {
	return []field{
		{"parameter", func() { r.node(param) }},
		{"indirect", func() { r.boolean(indirect) }},
	}
}

func (e *ParameterExprParameter) ron(r *ron) {
	r.strct("Parameter", paramFields(r, e.Parameter, e.Indirect)...)
}

func (e *ParameterExprUseDefaultValues) ron(r *ron) {
	r.strct("UseDefaultValues", append(paramFields(r, e.Parameter, e.Indirect),
		field{"test_type", func() { e.TestType.ron(r) }},
		field{"default_value", func() { r.optStr(e.DefaultValue) }},
	)...)
}

func (e *ParameterExprAssignDefaultValues) ron(r *ron) {
	r.strct("AssignDefaultValues", append(paramFields(r, e.Parameter, e.Indirect),
		field{"test_type", func() { e.TestType.ron(r) }},
		field{"default_value", func() { r.optStr(e.DefaultValue) }},
	)...)
}

func (e *ParameterExprIndicateErrorIfNullOrUnset) ron(r *ron) {
	r.strct("IndicateErrorIfNullOrUnset", append(paramFields(r, e.Parameter, e.Indirect),
		field{"test_type", func() { e.TestType.ron(r) }},
		field{"error_message", func() { r.optStr(e.ErrorMessage) }},
	)...)
}

func (e *ParameterExprUseAlternativeValue) ron(r *ron) {
	r.strct("UseAlternativeValue", append(paramFields(r, e.Parameter, e.Indirect),
		field{"test_type", func() { e.TestType.ron(r) }},
		field{"alternative_value", func() { r.optStr(e.AlternativeValue) }},
	)...)
}

func (e *ParameterExprParameterLength) ron(r *ron) {
	r.strct("ParameterLength", paramFields(r, e.Parameter, e.Indirect)...)
}

// patternExpr writes a form of ParameterExpr whose fields are parameter,
// indirect and pattern.
func patternExpr(r *ron, name string, param Parameter, indirect bool, pattern *string) {
	r.strct(name, append(paramFields(r, param, indirect),
		field{"pattern", func() { r.optStr(pattern) }},
	)...)
}

func (e *ParameterExprRemoveSmallestSuffixPattern) ron(r *ron) {
	patternExpr(r, "RemoveSmallestSuffixPattern", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprRemoveLargestSuffixPattern) ron(r *ron) {
	patternExpr(r, "RemoveLargestSuffixPattern", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprRemoveSmallestPrefixPattern) ron(r *ron) {
	patternExpr(r, "RemoveSmallestPrefixPattern", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprRemoveLargestPrefixPattern) ron(r *ron) {
	patternExpr(r, "RemoveLargestPrefixPattern", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprUppercaseFirstChar) ron(r *ron) {
	patternExpr(r, "UppercaseFirstChar", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprUppercasePattern) ron(r *ron) {
	patternExpr(r, "UppercasePattern", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprLowercaseFirstChar) ron(r *ron) {
	patternExpr(r, "LowercaseFirstChar", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprLowercasePattern) ron(r *ron) {
	patternExpr(r, "LowercasePattern", e.Parameter, e.Indirect, e.Pattern)
}

// ron writes the form as ToggleCaseFirstChar. brush has no such form (W29),
// so no snapshot holds one.
func (e *ParameterExprToggleCaseFirstChar) ron(r *ron) {
	patternExpr(r, "ToggleCaseFirstChar", e.Parameter, e.Indirect, e.Pattern)
}

// ron writes the form as ToggleCasePattern. brush has no such form (W29), so
// no snapshot holds one.
func (e *ParameterExprToggleCasePattern) ron(r *ron) {
	patternExpr(r, "ToggleCasePattern", e.Parameter, e.Indirect, e.Pattern)
}

func (e *ParameterExprSubstring) ron(r *ron) {
	r.strct("Substring", append(paramFields(r, e.Parameter, e.Indirect),
		field{"offset", func() { e.Offset.ron(r) }},
		field{"length", func() { r.option(e.Length != nil, func() { e.Length.ron(r) }) }},
	)...)
}

func (e *ParameterExprTransform) ron(r *ron) {
	r.strct("Transform", append(paramFields(r, e.Parameter, e.Indirect),
		field{"op", func() { r.node(e.Op) }},
	)...)
}

func (e *ParameterExprReplaceSubstring) ron(r *ron) {
	r.strct("ReplaceSubstring", append(paramFields(r, e.Parameter, e.Indirect),
		field{"pattern", func() { r.str(e.Pattern) }},
		field{"replacement", func() { r.optStr(e.Replacement) }},
		field{"match_kind", func() { e.MatchKind.ron(r) }},
	)...)
}

func (e *ParameterExprVariableNames) ron(r *ron) {
	r.strct("VariableNames",
		field{"prefix", func() { r.str(e.Prefix) }},
		field{"concatenate", func() { r.boolean(e.Concatenate) }},
	)
}

func (e *ParameterExprMemberKeys) ron(r *ron) {
	r.strct("MemberKeys",
		field{"variable_name", func() { r.str(e.VariableName) }},
		field{"concatenate", func() { r.boolean(e.Concatenate) }},
	)
}

func (*ParameterTransformOpCapitalizeInitial) ron(r *ron)     { r.unit("CapitalizeInitial") }
func (*ParameterTransformOpExpandEscapeSequences) ron(r *ron) { r.unit("ExpandEscapeSequences") }
func (*ParameterTransformOpPromptExpand) ron(r *ron)          { r.unit("PromptExpand") }
func (*ParameterTransformOpQuoted) ron(r *ron)                { r.unit("Quoted") }
func (*ParameterTransformOpToAssignmentLogic) ron(r *ron)     { r.unit("ToAssignmentLogic") }
func (*ParameterTransformOpToAttributeFlags) ron(r *ron)      { r.unit("ToAttributeFlags") }
func (*ParameterTransformOpToLowerCase) ron(r *ron)           { r.unit("ToLowerCase") }
func (*ParameterTransformOpToUpperCase) ron(r *ron)           { r.unit("ToUpperCase") }

func (o *ParameterTransformOpPossiblyQuoteWithArraysExpanded) ron(r *ron) {
	r.strct("PossiblyQuoteWithArraysExpanded",
		field{"separate_words", func() { r.boolean(o.SeparateWords) }},
	)
}

// braceExpression writes a BraceExpression, which is a Vec of members.
func (r *ron) braceExpression(e BraceExpression) {
	r.seq(len(e), func(i int) { r.node(e[i]) })
}

// braceExpressionOrTexts writes a Vec<BraceExpressionOrText>.
func (r *ron) braceExpressionOrTexts(ps []BraceExpressionOrText) {
	r.seq(len(ps), func(i int) { r.node(ps[i]) })
}

func (e *BraceExpressionOrTextExpr) ron(r *ron) {
	r.tuple("Expr", func() { r.braceExpression(e.Expr) })
}

func (t *BraceExpressionOrTextText) ron(r *ron) {
	r.tuple("Text", func() { r.str(t.Text) })
}

func (m *BraceExpressionMemberNumberSequence) ron(r *ron) {
	r.strct("NumberSequence",
		field{"start", func() { r.raw(strconv.FormatInt(m.Start, 10)) }},
		field{"end", func() { r.raw(strconv.FormatInt(m.End, 10)) }},
		field{"increment", func() { r.raw(strconv.FormatInt(m.Increment, 10)) }},
		field{"zero_padded_width", func() {
			r.option(m.ZeroPaddedWidth != nil, func() { r.int(*m.ZeroPaddedWidth) })
		}},
	)
}

func (m *BraceExpressionMemberCharSequence) ron(r *ron) {
	r.strct("CharSequence",
		field{"start", func() { r.char(m.Start) }},
		field{"end", func() { r.char(m.End) }},
		field{"increment", func() { r.raw(strconv.FormatInt(m.Increment, 10)) }},
	)
}

func (m *BraceExpressionMemberChild) ron(r *ron) {
	r.tuple("Child", func() { r.braceExpressionOrTexts(m.Children) })
}
