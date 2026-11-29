package expand

import (
	"errors"
	"slices"
	"testing"
)

// TestSubst checks that expansion takes the output of Config.Subst, splits
// it outside double quotes, and tells a backquoted substitution apart.
func TestSubst(t *testing.T) {
	var calls []string
	cfg := newConfig(nil)
	cfg.Subst = func(command string, backquoted bool) (string, error) {
		if backquoted {
			command = "`" + command + "`"
		}
		calls = append(calls, command)
		return "a  b", nil
	}
	tests := []struct {
		word string
		want []string
	}{
		{`$(cmd)`, []string{"a", "b"}},
		{`"$(cmd)"`, []string{"a  b"}},
		{"`cmd`", []string{"a", "b"}},
		{`x$(cmd)y`, []string{"xa", "by"}},
		{`${u:-$(cmd)}`, []string{"a", "b"}},
	}
	for _, tt := range tests {
		calls = nil
		got, err := Fields(cfg, tt.word)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("Fields(%q) = %q, %v, want %q", tt.word, got, err, tt.want)
		}
	}
	calls = nil
	if _, err := Fields(cfg, "`b`$(c)"); err != nil || !slices.Equal(calls, []string{"`b`", "c"}) {
		t.Errorf("calls = %q, %v", calls, err)
	}
	stop := errors.New("stop")
	cfg.Subst = func(string, bool) (string, error) { return "", stop }
	if _, err := Fields(cfg, "a$(cmd)"); !errors.Is(err, stop) {
		t.Errorf("Fields with a failing Subst = %v, want %v", err, stop)
	}
	cfg.Subst = nil
	var unsupported *UnsupportedError
	if _, err := Fields(cfg, "$(cmd)"); !errors.As(err, &unsupported) {
		t.Errorf("Fields with no Subst = %v, want an *UnsupportedError", err)
	}
}
