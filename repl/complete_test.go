package repl

import (
	"testing"

	"github.com/xo/hail/interp"
)

// TestRequest finds the word at the cursor, its kind and the simple command
// around it, for lines that are complete and lines that are not.
func TestRequest(t *testing.T) {
	tests := []struct {
		src  string
		line string
		word string
		kind interp.CompletionKind
	}{
		{"", "", "", interp.CompleteCommand},
		{"ec", "ec", "ec", interp.CompleteCommand},
		{"ls -l fo", "ls -l fo", "fo", interp.CompleteArgument},
		{"ls ", "ls ", "", interp.CompleteArgument},
		{"echo $HO", "echo $HO", "HO", interp.CompleteVariable},
		{"echo ${HO", "echo ${HO", "HO", interp.CompleteVariable},
		{`echo "$HO`, `echo "$HO`, "HO", interp.CompleteVariable},
		{"echo '$HO", "echo '$HO", "'$HO", interp.CompleteArgument},
		// A $ that a backslash quotes starts no name, and an escaped
		// backslash before it does not quote it.
		{`f a\$`, `f a\$`, `a\$`, interp.CompleteArgument},
		{`f a\$b`, `f a\$b`, `a\$b`, interp.CompleteArgument},
		{`f a\\$b`, `f a\\$b`, "b", interp.CompleteVariable},
		{"cat < fi", "cat < fi", "fi", interp.CompleteFile},
		{"cat >fi", "cat >fi", "fi", interp.CompleteFile},
		{"ls | gr", "gr", "gr", interp.CompleteCommand},
		{"ls | ", "", "", interp.CompleteCommand},
		{"if tr", "tr", "tr", interp.CompleteCommand},
		{"x=1 ech", "x=1 ech", "ech", interp.CompleteCommand},
		{"echo a; ec", "ec", "ec", interp.CompleteCommand},
		{"echo a && ls fo", "ls fo", "fo", interp.CompleteArgument},
		{"for x in a b; do ec", "ec", "ec", interp.CompleteCommand},
		{"echo $(ls fo", "ls fo", "fo", interp.CompleteArgument},
		{"cd 'my di", "cd 'my di", "'my di", interp.CompleteArgument},
		{"git co", "git co", "co", interp.CompleteArgument},
		{"echo one\nec", "ec", "ec", interp.CompleteCommand},
		{"echo one \\\nfo", "echo one \\\nfo", "fo", interp.CompleteArgument},
	}
	for _, tt := range tests {
		req := request(tt.src, len(tt.src))
		word := req.Line[req.Start:req.Point]
		if req.Line != tt.line || word != tt.word || req.Kind != tt.kind {
			t.Errorf("request(%q) = line %q, word %q, kind %d, want line %q, word %q, kind %d",
				tt.src, req.Line, word, req.Kind, tt.line, tt.word, tt.kind)
		}
	}
}

// TestRequestCursorInside finds the word when the cursor is inside the
// line, and keeps the rest of the simple command in the line.
func TestRequestCursorInside(t *testing.T) {
	src := "ls fo bar; echo x"
	req := request(src, len("ls fo"))
	if req.Line != "ls fo bar" || req.Line[req.Start:req.Point] != "fo" || req.Kind != interp.CompleteArgument {
		t.Errorf("request(%q, 5) = %+v", src, req)
	}
}
