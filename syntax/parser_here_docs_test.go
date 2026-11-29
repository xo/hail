package syntax

// This file ports src/parser/tests/here_docs.rs of brush-parser.

import (
	"strings"
	"testing"
)

// TestParseHereDocBasic ports the test parse_here_doc_basic.
func TestParseHereDocBasic(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_basic", `cat <<EOF
content line 1
content line 2
EOF
`)
}

// TestParseHereDocNoTrailingNewline ports the test parse_here_doc_no_trailing_newline.
func TestParseHereDocNoTrailingNewline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_no_trailing_newline", `cat <<EOF
Something
EOF`)
}

// TestParseHereDocTabRemoval ports the test parse_here_doc_tab_removal.
func TestParseHereDocTabRemoval(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_tab_removal", "cat <<-EOF\n\tcontent with tab\nEOF\n")
}

// TestParseHereDocQuotedDelimiter ports the test parse_here_doc_quoted_delimiter.
func TestParseHereDocQuotedDelimiter(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_quoted_delimiter", `cat <<'EOF'
$variable should not expand
EOF
`)
}

// TestParseHereDocDoubleQuotedDelimiter ports the test parse_here_doc_double_quoted_delimiter.
func TestParseHereDocDoubleQuotedDelimiter(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_double_quoted_delimiter", `cat <<"EOF"
$variable should not expand
EOF
`)
}

// TestParseHereDocWithExpansion ports the test parse_here_doc_with_expansion.
func TestParseHereDocWithExpansion(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_with_expansion", `cat <<EOF
Hello $USER
Your home is $HOME
EOF
`)
}

// TestParseHereDocEmpty ports the test parse_here_doc_empty.
func TestParseHereDocEmpty(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_empty", `cat <<EOF
EOF
`)
}

// TestParseHereDocWithCommandAfter ports the test parse_here_doc_with_command_after.
func TestParseHereDocWithCommandAfter(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_with_command_after", `cat <<EOF | grep hello
hello world
goodbye world
EOF
`)
}

// TestParseHereDocWithFd ports the test parse_here_doc_with_fd.
func TestParseHereDocWithFd(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_with_fd", `command 3<<EOF
content for fd 3
EOF
`)
}

// TestParsePathologicalHereDocs ports the test
// parse_pathological_here_docs. Each script leaves an expansion open around
// a here-document, and one of them nests it in another. The parser reports
// each one as an error.
func TestParsePathologicalHereDocs(t *testing.T) {
	t.Parallel()
	inputs := []string{
		"$(cat <<EOF ${y}\nEOF",
		"echo $(echo $(cat <<EOF) x\nEOF",
		"echo $(echo $(cat <<EOF)\nbody\nEOF\n",
	}
	r := &ron{}
	r.seq(len(inputs), func(i int) {
		_, err := NewParser(strings.NewReader(inputs[i]), DefaultParserOptions()).ParseProgram()
		r.tuple("", func() { r.str(inputs[i]) }, func() {
			if err == nil {
				r.raw("Ok(())")
				return
			}
			r.tuple("Err", func() { r.str(err.Error()) })
		})
	})
	matchSnapshot(t, "brush_parser__parser__tests__here_docs__parse_pathological_here_docs", r.String())
}

// TestParseHereDocLeftOpenInNestedCommandSubstitution ports the test parse_here_doc_left_open_in_nested_command_substitution.
// The inner substitution ends before the body of the here-document, which
// comes after the line. bash accepts this, with a warning. The body goes in
// the text of the inner substitution, with its operator and tag. The outer
// substitution ends at its own closing parenthesis, after the body and the
// command after it.
func TestParseHereDocLeftOpenInNestedCommandSubstitution(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "here_docs__parse_here_doc_left_open_in_nested_command_substitution", `echo $(echo $(cat <<EOF)
body
EOF
echo more
)
`)
}
