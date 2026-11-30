package pattern

import "testing"

func TestMatchHistIgnore(t *testing.T) {
	tests := []struct {
		list, line, previous string
		mode                 Mode
		want                 bool
	}{
		{"ls:cd *", "ls", "", 0, true},
		{"ls:cd *", "cd /tmp", "", 0, true},
		{"ls:cd *", "ls -l", "", 0, false},
		{"&", "echo hi", "echo hi", 0, true},
		{"&", "echo hi", "echo ho", 0, false},
		{"&:", "", "x", 0, false},
		{`a\:b`, "a:b", "", 0, true},
		{`a\:b`, "a", "", 0, false},
		{"+(x)", "xxx", "", 0, false},
		{"+(x)", "xxx", "", ExtGlob, true},
		{"[[:space:]]*", " secret", "", 0, true},
		{"", "anything", "", 0, false},
		{"[[:space:]]*:ls", "ls", "", 0, true},
		{"@(a|b:c)", "b:c", "", ExtGlob, true},
		// Without extglob, bash splits @(a:b|c) into @(a and b|c).
		{"@(a:b|c)", "@(a", "", 0, true},
		{"@(a:b|c)", "b|c)", "", 0, true},
		{"@(a:b|c)", "@(a", "", ExtGlob, false},
		{"x:'a:b'", "'a:b'", "", 0, true},
	}
	for _, tt := range tests {
		if got := MatchHistIgnore(tt.list, tt.line, tt.previous, tt.mode); got != tt.want {
			t.Errorf("MatchHistIgnore(%q, %q, %q, %d) = %v, want %v", tt.list, tt.line, tt.previous, tt.mode, got, tt.want)
		}
	}
}
