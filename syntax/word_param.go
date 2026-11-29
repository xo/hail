package syntax

// This file ports src/word.rs of brush-parser.
//
// It holds the types of a parameter expansion: the parameter, and the
// expression that expands it.

import "strconv"

// ParameterTestType is the test of a parameter expansion such as ${x:-y}.
type ParameterTestType int

// The kinds of test.
const (
	// ParameterTestTypeUnsetOrNull tests that the parameter is unset or
	// empty, as in ${x:-y}.
	ParameterTestTypeUnsetOrNull ParameterTestType = iota
	// ParameterTestTypeUnset tests that the parameter is unset, as in
	// ${x-y}.
	ParameterTestTypeUnset
)

// String returns the name of the test in brush.
func (t ParameterTestType) String() string {
	switch t {
	case ParameterTestTypeUnsetOrNull:
		return "UnsetOrNull"
	case ParameterTestTypeUnset:
		return "Unset"
	}
	return "ParameterTestType(" + strconv.Itoa(int(t)) + ")"
}

// Parameter is a parameter of a parameter expansion. Each kind of parameter
// is a type of its own, whose name starts with Parameter. String returns the
// parameter as an expansion, such as $1 or ${x[2]}.
type Parameter interface {
	String() string
	parameter()
}

// ParameterPositional is a positional parameter, such as $1.
type ParameterPositional struct {
	// N is the number of the parameter.
	N uint32
}

// ParameterSpecial is a special parameter, such as $? or $#.
type ParameterSpecial struct {
	// Param is the special parameter.
	Param SpecialParameter
}

// ParameterNamed is a variable, such as $x.
type ParameterNamed struct {
	// Name is the name of the variable.
	Name string
}

// ParameterNamedWithIndex is an element of an array, such as ${x[2]}.
type ParameterNamedWithIndex struct {
	// Name is the name of the array.
	Name string
	// Index is the text of the index.
	Index string
}

// ParameterNamedWithAllIndices is every element of an array, as in ${x[@]}
// or ${x[*]}.
type ParameterNamedWithAllIndices struct {
	// Name is the name of the array.
	Name string
	// Concatenate tells whether the values are joined into one word, as
	// with "*".
	Concatenate bool
}

func (*ParameterPositional) parameter()          {}
func (*ParameterSpecial) parameter()             {}
func (*ParameterNamed) parameter()               {}
func (*ParameterNamedWithIndex) parameter()      {}
func (*ParameterNamedWithAllIndices) parameter() {}

// String returns the parameter as $N.
func (p *ParameterPositional) String() string {
	return "$" + strconv.FormatUint(uint64(p.N), 10)
}

// String returns the parameter as $ and its character.
func (p *ParameterSpecial) String() string { return "$" + p.Param.String() }

// String returns the parameter as ${name}.
func (p *ParameterNamed) String() string { return "${" + p.Name + "}" }

// String returns the parameter as ${name[index]}.
func (p *ParameterNamedWithIndex) String() string {
	return "${" + p.Name + "[" + p.Index + "]}"
}

// String returns the parameter as ${name[*]} or ${name[@]}.
func (p *ParameterNamedWithAllIndices) String() string {
	if p.Concatenate {
		return "${" + p.Name + "[*]}"
	}
	return "${" + p.Name + "[@]}"
}

// SpecialParameter is a special parameter. Each kind is a type of its own,
// whose name starts with SpecialParameter. String returns the character of
// the parameter, such as "?".
type SpecialParameter interface {
	String() string
	specialParameter()
}

// SpecialParameterAllPositionalParameters is every positional parameter, as
// in $@ or $*.
type SpecialParameterAllPositionalParameters struct {
	// Concatenate tells whether the values are joined into one word, as
	// with "*".
	Concatenate bool
}

// SpecialParameterPositionalParameterCount is the count of positional
// parameters, $#.
type SpecialParameterPositionalParameterCount struct{}

// SpecialParameterLastExitStatus is the exit status of the last command,
// $?.
type SpecialParameterLastExitStatus struct{}

// SpecialParameterCurrentOptionFlags is the flags of the shell options that
// are set, $-.
type SpecialParameterCurrentOptionFlags struct{}

// SpecialParameterProcessID is the process ID of the shell, $$.
type SpecialParameterProcessID struct{}

// SpecialParameterLastBackgroundProcessID is the process ID of the last
// command that the shell started in the background, $!.
type SpecialParameterLastBackgroundProcessID struct{}

// SpecialParameterShellName is the name of the shell, $0.
type SpecialParameterShellName struct{}

func (*SpecialParameterAllPositionalParameters) specialParameter()  {}
func (*SpecialParameterPositionalParameterCount) specialParameter() {}
func (*SpecialParameterLastExitStatus) specialParameter()           {}
func (*SpecialParameterCurrentOptionFlags) specialParameter()       {}
func (*SpecialParameterProcessID) specialParameter()                {}
func (*SpecialParameterLastBackgroundProcessID) specialParameter()  {}
func (*SpecialParameterShellName) specialParameter()                {}

// String returns "*" or "@".
func (p *SpecialParameterAllPositionalParameters) String() string {
	if p.Concatenate {
		return "*"
	}
	return "@"
}

// String returns "#".
func (*SpecialParameterPositionalParameterCount) String() string { return "#" }

// String returns "?".
func (*SpecialParameterLastExitStatus) String() string { return "?" }

// String returns "-".
func (*SpecialParameterCurrentOptionFlags) String() string { return "-" }

// String returns "$".
func (*SpecialParameterProcessID) String() string { return "$" }

// String returns "!".
func (*SpecialParameterLastBackgroundProcessID) String() string { return "!" }

// String returns "0".
func (*SpecialParameterShellName) String() string { return "0" }

// ParameterExpr is the expression of a parameter expansion. Each kind of
// expression is a type of its own, whose name starts with ParameterExpr.
//
// In each type, Indirect tells whether the value of the parameter is the
// name of the parameter to expand, as in ${!x}.
type ParameterExpr interface {
	parameterExpr()
}

// ParameterExprParameter is the value of a parameter, as in ${x} or ${!x}.
type ParameterExprParameter struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
}

// ParameterExprUseDefaultValues uses a default value when the test is true,
// as in ${x:-y}.
type ParameterExprUseDefaultValues struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// TestType is the test.
	TestType ParameterTestType
	// DefaultValue is the default value, or nil.
	DefaultValue *string
}

// ParameterExprAssignDefaultValues assigns a default value when the test is
// true, as in ${x:=y}.
type ParameterExprAssignDefaultValues struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// TestType is the test.
	TestType ParameterTestType
	// DefaultValue is the default value, or nil.
	DefaultValue *string
}

// ParameterExprIndicateErrorIfNullOrUnset gives an error when the test is
// true, as in ${x:?message}.
type ParameterExprIndicateErrorIfNullOrUnset struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// TestType is the test.
	TestType ParameterTestType
	// ErrorMessage is the message of the error, or nil.
	ErrorMessage *string
}

// ParameterExprUseAlternativeValue uses another value when the test is
// false, as in ${x:+y}.
type ParameterExprUseAlternativeValue struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// TestType is the test.
	TestType ParameterTestType
	// AlternativeValue is the other value, or nil.
	AlternativeValue *string
}

// ParameterExprParameterLength is the length of the value of the parameter,
// as in ${#x}.
type ParameterExprParameterLength struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
}

// ParameterExprRemoveSmallestSuffixPattern removes the shortest suffix that
// the pattern matches, as in ${x%y}.
type ParameterExprRemoveSmallestSuffixPattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprRemoveLargestSuffixPattern removes the longest suffix that
// the pattern matches, as in ${x%%y}.
type ParameterExprRemoveLargestSuffixPattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprRemoveSmallestPrefixPattern removes the shortest prefix that
// the pattern matches, as in ${x#y}.
type ParameterExprRemoveSmallestPrefixPattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprRemoveLargestPrefixPattern removes the longest prefix that
// the pattern matches, as in ${x##y}.
type ParameterExprRemoveLargestPrefixPattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprSubstring is a part of the value of the parameter, as in
// ${x:1:2}.
type ParameterExprSubstring struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Offset is the arithmetic expression that gives the offset of the
	// part. It is not expanded.
	Offset UnexpandedArithmeticExpr
	// Length is the arithmetic expression that gives the length of the
	// part. It is not expanded. It is nil when the part runs to the end of
	// the value.
	Length *UnexpandedArithmeticExpr
}

// ParameterExprTransform transforms the value of the parameter, as in
// ${x@U}.
type ParameterExprTransform struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Op is the transformation.
	Op ParameterTransformOp
}

// ParameterExprUppercaseFirstChar changes the first character of the value
// to uppercase, as in ${x^}.
type ParameterExprUppercaseFirstChar struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern that the character must match, or nil.
	Pattern *string
}

// ParameterExprUppercasePattern changes the characters of the value that
// the pattern matches to uppercase, as in ${x^^}.
type ParameterExprUppercasePattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprLowercaseFirstChar changes the first character of the value
// to lowercase, as in ${x,}.
type ParameterExprLowercaseFirstChar struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern that the character must match, or nil.
	Pattern *string
}

// ParameterExprLowercasePattern changes the characters of the value that
// the pattern matches to lowercase, as in ${x,,}.
type ParameterExprLowercasePattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprToggleCaseFirstChar changes the case of the first character
// of the value, as in ${x~}. bash has this form, and does not document it.
// brush-parser does not read it, and the port departs from it here (W29).
type ParameterExprToggleCaseFirstChar struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern that the character must match, or nil.
	Pattern *string
}

// ParameterExprToggleCasePattern changes the case of each character of the
// value that the pattern matches, as in ${x~~}. bash has this form, and
// does not document it. brush-parser does not read it, and the port
// departs from it here (W29).
type ParameterExprToggleCasePattern struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern, or nil.
	Pattern *string
}

// ParameterExprReplaceSubstring replaces the text that the pattern matches,
// as in ${x/y/z}.
type ParameterExprReplaceSubstring struct {
	// Parameter is the parameter.
	Parameter Parameter
	// Indirect tells whether the expansion is indirect.
	Indirect bool
	// Pattern is the pattern.
	Pattern string
	// Replacement is the text that replaces the match, or nil.
	Replacement *string
	// MatchKind tells which matches are replaced.
	MatchKind SubstringMatchKind
}

// ParameterExprVariableNames is the names of the variables that start with
// a prefix, as in ${!x*} or ${!x@}.
type ParameterExprVariableNames struct {
	// Prefix is the prefix.
	Prefix string
	// Concatenate tells whether the names are joined into one word, as with
	// "*".
	Concatenate bool
}

// ParameterExprMemberKeys is the keys of an array, as in ${!x[@]} or
// ${!x[*]}.
type ParameterExprMemberKeys struct {
	// VariableName is the name of the array.
	VariableName string
	// Concatenate tells whether the keys are joined into one word, as with
	// "*".
	Concatenate bool
}

func (*ParameterExprParameter) parameterExpr()                   {}
func (*ParameterExprUseDefaultValues) parameterExpr()            {}
func (*ParameterExprAssignDefaultValues) parameterExpr()         {}
func (*ParameterExprIndicateErrorIfNullOrUnset) parameterExpr()  {}
func (*ParameterExprUseAlternativeValue) parameterExpr()         {}
func (*ParameterExprParameterLength) parameterExpr()             {}
func (*ParameterExprRemoveSmallestSuffixPattern) parameterExpr() {}
func (*ParameterExprRemoveLargestSuffixPattern) parameterExpr()  {}
func (*ParameterExprRemoveSmallestPrefixPattern) parameterExpr() {}
func (*ParameterExprRemoveLargestPrefixPattern) parameterExpr()  {}
func (*ParameterExprSubstring) parameterExpr()                   {}
func (*ParameterExprTransform) parameterExpr()                   {}
func (*ParameterExprUppercaseFirstChar) parameterExpr()          {}
func (*ParameterExprUppercasePattern) parameterExpr()            {}
func (*ParameterExprLowercaseFirstChar) parameterExpr()          {}
func (*ParameterExprLowercasePattern) parameterExpr()            {}
func (*ParameterExprToggleCaseFirstChar) parameterExpr()         {}
func (*ParameterExprToggleCasePattern) parameterExpr()           {}
func (*ParameterExprReplaceSubstring) parameterExpr()            {}
func (*ParameterExprVariableNames) parameterExpr()               {}
func (*ParameterExprMemberKeys) parameterExpr()                  {}

// SubstringMatchKind tells which matches of a pattern a replacement
// replaces.
type SubstringMatchKind int

// The kinds of match.
const (
	// SubstringMatchKindPrefix matches at the start of the value, as in
	// ${x/#y/z}.
	SubstringMatchKindPrefix SubstringMatchKind = iota
	// SubstringMatchKindSuffix matches at the end of the value, as in
	// ${x/%y/z}.
	SubstringMatchKindSuffix
	// SubstringMatchKindFirstOccurrence matches the first match in the
	// value, as in ${x/y/z}.
	SubstringMatchKindFirstOccurrence
	// SubstringMatchKindAnywhere matches every match in the value, as in
	// ${x//y/z}.
	SubstringMatchKindAnywhere
)

// String returns the name of the kind in brush.
func (k SubstringMatchKind) String() string {
	switch k {
	case SubstringMatchKindPrefix:
		return "Prefix"
	case SubstringMatchKindSuffix:
		return "Suffix"
	case SubstringMatchKindFirstOccurrence:
		return "FirstOccurrence"
	case SubstringMatchKindAnywhere:
		return "Anywhere"
	}
	return "SubstringMatchKind(" + strconv.Itoa(int(k)) + ")"
}

// ParameterTransformOp is the transformation of ${x@op}. Each kind is a type
// of its own, whose name starts with ParameterTransformOp.
type ParameterTransformOp interface {
	parameterTransformOp()
}

// ParameterTransformOpCapitalizeInitial changes the first character to
// uppercase, ${x@u}.
type ParameterTransformOpCapitalizeInitial struct{}

// ParameterTransformOpExpandEscapeSequences expands the escapes as $'...'
// does, ${x@E}.
type ParameterTransformOpExpandEscapeSequences struct{}

// ParameterTransformOpPossiblyQuoteWithArraysExpanded quotes the value, and
// gives the keys and the values of an array, ${x@K} or ${x@k}.
type ParameterTransformOpPossiblyQuoteWithArraysExpanded struct {
	// SeparateWords tells whether each key and each value is a word of its
	// own, as with "k".
	SeparateWords bool
}

// ParameterTransformOpPromptExpand expands the value as a prompt, ${x@P}.
type ParameterTransformOpPromptExpand struct{}

// ParameterTransformOpQuoted quotes the value, ${x@Q}.
type ParameterTransformOpQuoted struct{}

// ParameterTransformOpToAssignmentLogic gives an assignment or a declare
// command that sets the parameter, ${x@A}.
type ParameterTransformOpToAssignmentLogic struct{}

// ParameterTransformOpToAttributeFlags gives the flags of the attributes of
// the parameter, ${x@a}.
type ParameterTransformOpToAttributeFlags struct{}

// ParameterTransformOpToLowerCase changes the value to lowercase, ${x@L}.
type ParameterTransformOpToLowerCase struct{}

// ParameterTransformOpToUpperCase changes the value to uppercase, ${x@U}.
type ParameterTransformOpToUpperCase struct{}

func (*ParameterTransformOpCapitalizeInitial) parameterTransformOp()               {}
func (*ParameterTransformOpExpandEscapeSequences) parameterTransformOp()           {}
func (*ParameterTransformOpPossiblyQuoteWithArraysExpanded) parameterTransformOp() {}
func (*ParameterTransformOpPromptExpand) parameterTransformOp()                    {}
func (*ParameterTransformOpQuoted) parameterTransformOp()                          {}
func (*ParameterTransformOpToAssignmentLogic) parameterTransformOp()               {}
func (*ParameterTransformOpToAttributeFlags) parameterTransformOp()                {}
func (*ParameterTransformOpToLowerCase) parameterTransformOp()                     {}
func (*ParameterTransformOpToUpperCase) parameterTransformOp()                     {}
