package expand

import "testing"

// stackEnv is a testEnv with a directory stack.
type stackEnv struct {
	*testEnv
	stack []string
}

// StackDir implements DirStack.
func (e *stackEnv) StackDir(n int, fromBottom bool) (string, bool) {
	if fromBottom {
		n = len(e.stack) - 1 - n
	}
	if n < 0 || n >= len(e.stack) {
		return "", false
	}
	return e.stack[n], true
}

// refEnv is a testEnv whose variable r is a name reference to t.
type refEnv struct {
	*testEnv
}

// RefName implements NameRefs.
func (e *refEnv) RefName(name string) (string, bool) {
	if name == "r" {
		return "t", true
	}
	return "", false
}

func TestRegex(t *testing.T) {
	cfg := newConfig(map[string]string{"re": "a.c"})
	for word, want := range map[string]string{
		`^a.c$`: `^a.c$`,
		`"a.c"`: `a\.c`,
		`'(x)'`: `\(x\)`,
		`$re`:   `a.c`,
		`"$re"`: `a\.c`,
		`a\.b`:  `a\.b`,
		// bash quotes only the bytes that ere_char names, and none in a
		// bracket expression.
		`x"[*]"`:        `x\[\*]`,
		`["."]`:         `[.]`,
		`['[=d=]']..`:   `[[=d=]]..`,
		`[']']`:         `[]]`,
		`[^]"."]`:       `[^].]`,
		`"a"[[:alpha:]`: `a[[:alpha:]`,
	} {
		got, err := Regex(cfg, word)
		if err != nil || got != want {
			t.Errorf("Regex(%q) = %q, %v, want %q", word, got, err, want)
		}
	}
}

func TestTildeDirStack(t *testing.T) {
	cfg := newConfig(map[string]string{"PWD": "/w"})
	env := &stackEnv{testEnv: cfg.Env.(*testEnv), stack: []string{"/w", "/a", "/b"}}
	cfg.Env = env
	for word, want := range map[string]string{
		"~0": "/w", "~1": "/a", "~+2": "/b", "~-0": "/b", "~-2": "/w", "~5": "~5",
	} {
		got, err := Literal(cfg, word)
		if err != nil || got != want {
			t.Errorf("Literal(%q) = %q, %v, want %q", word, got, err, want)
		}
	}
}

func TestIndirectNameRef(t *testing.T) {
	cfg := newConfig(map[string]string{"r": "value", "t": "target"})
	cfg.Env = &refEnv{testEnv: cfg.Env.(*testEnv)}
	got, err := Literal(cfg, "${!r}")
	if err != nil || got != "t" {
		t.Errorf("${!r} = %q, %v, want the name t", got, err)
	}
}
