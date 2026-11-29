package syntax

import "testing"

// TestExtquote checks the rewrite of $'...' in the text of a ${...}, as
// bash 5.3 reads it with extquote, checked on 2026-11-29 with the
// posixexp7.sub test of bash and with the messages of its bad
// substitutions.
func TestExtquote(t *testing.T) {
	tests := []struct {
		text   string
		dquote bool
		want   string
	}{
		{`${$'x1'%$'t'}`, true, `${x1%'t'}`},
		{`${$'x1'%'t'}`, true, `${x1%'t'}`},
		{`${'x1'%$'t'}`, true, `${'x1'%'t'}`},
		{`${$'x1'}`, false, `${'x1'}`},
		{`${x:-$'a\tb'}`, true, "${x:-a\tb}"},
		{`${x/$'a'/$'b'}`, true, `${x/'a'/'b'}`},
		{`${x#${$'x1'%$'t'}}`, true, `${x#${x1%'t'}}`},
		{`${x#$'it''s'}`, true, `${x#'it''s'}`},
		{`${x#$'it\'s'}`, true, `${x#'it'\''s'}`},
		{`${x:-$(echo $'a')}`, true, `${x:-$(echo $'a')}`},
		{`${x}`, true, `${x}`},
	}
	for _, tt := range tests {
		if got := extquote(tt.text, tt.dquote); got != tt.want {
			t.Errorf("extquote(%q, %v) = %q, want %q", tt.text, tt.dquote, got, tt.want)
		}
	}
}

// TestExtquoteHereDoc checks the rewrite in the body of a here-document,
// where bash 5.3 prints "$'a'", "tOK", "btOK" and "$'a'" for the four
// expansions of x=notOK.
func TestExtquoteHereDoc(t *testing.T) {
	tests := []struct{ text, want string }{
		{`${u:-$'a'}`, `${u:-$'a'}`},
		{`${x#$'no'}`, `${x#'no'}`},
		{`${x/$'no'/$'b'}`, `${x/'no'/'b'}`},
		{`${u-$'a'}`, `${u-$'a'}`},
		{`${x#${$'x1'%$'t'}}`, `${x#${x1%'t'}}`},
		{`${a[1]%$'t'}`, `${a[1]%'t'}`},
		{`${#x}`, `${#x}`},
	}
	for _, tt := range tests {
		if got := extquoteHereDoc(tt.text); got != tt.want {
			t.Errorf("extquoteHereDoc(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

// TestExtquoteParse checks that "${$'x1'%$'t'}" parses as ${x1%'t'}, and
// that ${$'x1'} is the bad substitution ${'x1'}, as in bash.
func TestExtquoteParse(t *testing.T) {
	pieces := mustParseWord(t, `"${$'x1'%$'t'}"`)
	dq, ok := pieces[0].Piece.(*WordPieceDoubleQuotedSequence)
	if !ok || len(dq.Pieces) != 1 {
		t.Fatalf("pieces = %s", wordPiecesRON(pieceValues(pieces)))
	}
	pe, ok := dq.Pieces[0].Piece.(*WordPieceParameterExpansion)
	if !ok {
		t.Fatalf("piece = %s", wordPiecesRON(pieceValues(dq.Pieces)))
	}
	e, ok := pe.Expr.(*ParameterExprRemoveSmallestSuffixPattern)
	if !ok || e.Pattern == nil || *e.Pattern != `'t'` {
		t.Fatalf("expression = %#v", pe.Expr)
	}
	if n, ok := e.Parameter.(*ParameterNamed); !ok || n.Name != "x1" {
		t.Errorf("parameter = %#v", e.Parameter)
	}
	pieces = mustParseWord(t, `${$'x1'}`)
	bad, ok := pieces[0].Piece.(*WordPieceBadSubstitution)
	if !ok || bad.Text != `${'x1'}` {
		t.Errorf("pieces = %s", wordPiecesRON(pieceValues(pieces)))
	}
}
