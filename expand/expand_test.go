package expand

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
)

// testVar is a [Var] for the tests. An indexed array keeps its indices
// sorted, as decimal text.
type testVar struct {
	kind  Kind
	keys  []string
	vals  []string
	attrs string
}

func (v *testVar) Kind() Kind  { return v.kind }
func (v *testVar) IsSet() bool { return v.keys != nil }

func (v *testVar) Index(i int64) (string, bool, bool) {
	if i < 0 && len(v.keys) > 0 {
		last, _ := strconv.ParseInt(v.keys[len(v.keys)-1], 10, 64)
		i += last + 1
		if i < 0 {
			return "", false, true
		}
	}
	s, ok := v.Key(strconv.FormatInt(i, 10))
	return s, ok, false
}

func (v *testVar) Key(k string) (string, bool) {
	for i, key := range v.keys {
		if key == k {
			return v.vals[i], true
		}
	}
	return "", false
}

func (v *testVar) Keys() []string   { return v.keys }
func (v *testVar) Values() []string { return v.vals }
func (v *testVar) Attrs() string    { return v.attrs }

// testEnv is an [Env] on maps.
type testEnv struct {
	vars   map[string]*testVar
	params []string
	home   string
}

func (e *testEnv) Param(name string) (string, bool) {
	switch name {
	case "#":
		return strconv.Itoa(len(e.params)), true
	case "?":
		return "0", true
	case "0":
		return "bash", true
	}
	v, ok := e.vars[name]
	if !ok {
		return "", false
	}
	return v.Key("0")
}

func (e *testEnv) Positional() []string { return e.params }

func (e *testEnv) Lookup(name string) Var {
	if v, ok := e.vars[name]; ok {
		return v
	}
	return nil
}

func (e *testEnv) Assign(name, value string) error {
	e.vars[name] = &testVar{keys: []string{"0"}, vals: []string{value}}
	return nil
}

func (e *testEnv) AssignElement(name, key, value string) error {
	v, ok := e.vars[name]
	if !ok {
		v = &testVar{kind: Indexed}
		e.vars[name] = v
	}
	for i, k := range v.keys {
		if k == key {
			v.vals[i] = value
			return nil
		}
	}
	v.keys = append(v.keys, key)
	v.vals = append(v.vals, value)
	return nil
}

func (e *testEnv) Names(prefix string) []string {
	var names []string
	for k := range e.vars {
		if strings.HasPrefix(k, prefix) {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return names
}

func (e *testEnv) Home(user string) (string, bool) {
	if user == "" {
		return e.home, e.home != ""
	}
	if user == "root" {
		return "/root", true
	}
	return "", false
}

func (e *testEnv) Var(name string) (string, error) {
	v, _ := e.Param(name)
	return v, nil
}

func (e *testEnv) IsAssoc(name string) bool {
	v, ok := e.vars[name]
	return ok && v.kind == Associative
}

func (e *testEnv) Element(name, key string) (string, error) {
	if v, ok := e.vars[name]; ok {
		s, _ := v.Key(key)
		return s, nil
	}
	return "", nil
}

func (e *testEnv) SetVar(name string, value int64) error {
	return e.Assign(name, strconv.FormatInt(value, 10))
}

func (e *testEnv) SetElement(name, key string, value int64) error {
	return e.AssignElement(name, key, strconv.FormatInt(value, 10))
}

// scalar returns a scalar variable.
func scalar(v string) *testVar {
	return &testVar{keys: []string{"0"}, vals: []string{v}}
}

// newConfig returns a configuration with a few variables and parameters.
func newConfig(vars map[string]string, params ...string) *Config {
	env := &testEnv{vars: map[string]*testVar{}, params: params, home: "/home/u"}
	for k, v := range vars {
		env.vars[k] = scalar(v)
	}
	return &Config{Env: env, Options: syntax.DefaultParserOptions(), PatsubReplacement: true, GlobSkipDots: true}
}

func TestFields(t *testing.T) {
	vars := map[string]string{
		"a":     "one two",
		"sp":    "  lead and trail  ",
		"empty": "",
		"star":  "*",
	}
	tests := []struct {
		word   string
		params []string
		want   []string
	}{
		{`hello`, nil, []string{"hello"}},
		{`'a  b'`, nil, []string{"a  b"}},
		{`"a  b"`, nil, []string{"a  b"}},
		{`a\ b`, nil, []string{"a b"}},
		{`$a`, nil, []string{"one", "two"}},
		{`"$a"`, nil, []string{"one two"}},
		{`x$a`, nil, []string{"xone", "two"}},
		{`$sp`, nil, []string{"lead", "and", "trail"}},
		{`$empty`, nil, nil},
		{`"$empty"`, nil, []string{""}},
		{`""`, nil, []string{""}},
		{`''`, nil, []string{""}},
		{`$unset`, nil, nil},
		{`${a}x`, nil, []string{"one", "twox"}},
		{`"$@"`, []string{"a b", "c"}, []string{"a b", "c"}},
		{`"$@"`, nil, nil},
		{`"x$@y"`, []string{"a", "b"}, []string{"xa", "by"}},
		{`$@`, []string{"a b", "c"}, []string{"a", "b", "c"}},
		{`"$*"`, []string{"a", "b"}, []string{"a b"}},
		{`$#`, []string{"a", "b"}, []string{"2"}},
		{`$1$2`, []string{"a", "b"}, []string{"ab"}},
		{`${10}`, []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "ten"}, []string{"ten"}},
		{`$'a\tb'`, nil, []string{"a\tb"}},
		{`"a\$b\"c\\d\e"`, nil, []string{`a$b"c\d\e`}},
		{`"$star"`, nil, []string{"*"}},
		{`[`, nil, []string{"["}},
		{`a]`, nil, []string{"a]"}},
		{`'{a,b}'`, nil, []string{"{a,b}"}},
		{`$0`, nil, []string{"bash"}},
	}
	for _, tt := range tests {
		cfg := newConfig(vars, tt.params...)
		got, err := Fields(cfg, tt.word)
		if err != nil {
			t.Errorf("Fields(%q): %v", tt.word, err)
			continue
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Fields(%q) = %q, want %q", tt.word, got, tt.want)
		}
	}
}

func TestSplitIFS(t *testing.T) {
	tests := []struct {
		ifs, value string
		want       []string
	}{
		{":", "a::b", []string{"a", "", "b"}},
		{":", ":a", []string{"", "a"}},
		{":", "a:", []string{"a"}},
		{":", "a::", []string{"a", ""}},
		{" :", " a : b ", []string{"a", "b"}},
		{" :", "a : : b", []string{"a", "", "b"}},
		{" :", "a :b", []string{"a", "b"}},
		{"", "a b", []string{"a b"}},
		{" \r", "a\rb", []string{"a", "b"}},
	}
	for _, tt := range tests {
		cfg := newConfig(map[string]string{"IFS": tt.ifs, "v": tt.value})
		got, err := Fields(cfg, "$v")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("IFS=%q v=%q: got %q, want %q", tt.ifs, tt.value, got, tt.want)
		}
	}
}

func TestLiteral(t *testing.T) {
	cfg := newConfig(map[string]string{"a": "one  two"}, "x", "y")
	for word, want := range map[string]string{
		`$a`:    "one  two",
		`"$@"`:  "x y",
		`a\ b`:  "a b",
		`'$a'`:  "$a",
		`pre$1`: "prex",
	} {
		got, err := Literal(cfg, word)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("Literal(%q) = %q, want %q", word, got, want)
		}
	}
}

func TestErrors(t *testing.T) {
	cfg := newConfig(nil)
	cfg.NoUnset = true
	_, err := Fields(cfg, "$nope")
	var unset *UnsetError
	if !errors.As(err, &unset) || err.Error() != "nope: unbound variable" {
		t.Errorf("got %v, want an unbound variable", err)
	}
	if _, err := Fields(cfg, `"$@"`); err != nil {
		t.Errorf(`"$@" with set -u: %v`, err)
	}
	tests := []struct {
		word, want string
	}{
		{"$1", "$1: unbound variable"},
		{"${1}", "1: unbound variable"},
		{"${a[1]}", "a[1]: unbound variable"},
		{"${#u}", "u: unbound variable"},
		{"${u:?}", "u: parameter null or not set"},
		{"${u?}", "u: parameter not set"},
		{"${u:?the $HOME}", "u: the h"},
		{"${!u}", "u: invalid indirect expansion"},
		{"${1:=x}", "$1: cannot assign in this way"},
		{"$((1/0))", `1/0: division by 0 (error token is "0")`},
		{"${x!}", "${x!}: bad substitution"},
		{"a${x y}b", "${x y}: bad substitution"},
		{"${!$}", "${!$}: bad substitution"},
		{"${u:-${y!}}", "${y!}: bad substitution"},
		{`"a${x!}b"`, "${x!}: bad substitution"},
		{"$(echo)", "$(echo): hail does not support command substitution yet"},
		{"`echo`", "`echo`: hail does not support command substitution yet"},
	}
	for _, tt := range tests {
		cfg := newConfig(map[string]string{"HOME": "h"})
		cfg.NoUnset = true
		_, err := Fields(cfg, tt.word)
		if err == nil || err.Error() != tt.want {
			t.Errorf("Fields(%q): got %v, want %s", tt.word, err, tt.want)
		}
	}
}

func TestPatternAndMatch(t *testing.T) {
	cfg := newConfig(map[string]string{"p": "a*"})
	tests := []struct {
		word, s string
		want    bool
	}{
		{`a*`, "abc", true},
		{`"a*"`, "abc", false},
		{`"a*"`, "a*", true},
		{`$p`, "axx", true},
		{`"$p"`, "axx", false},
		{`?b`, "ab", true},
		{`[a-c]x`, "bx", true},
		{`[!a-c]x`, "bx", false},
		{`[[:digit:]]*`, "1a", true},
		{`a\*`, "a*", true},
		{`a\*`, "ab", false},
		{`*.txt`, "dir/f.txt", true},
		{`[`, "[", true},
		{`*`, "", true},
		{`a|b`, "a|b", true},
		{`"("*`, "(x", true},
	}
	for _, tt := range tests {
		p, err := Pattern(cfg, tt.word)
		if err != nil {
			t.Fatal(err)
		}
		if got := pattern.Match(p, tt.s, pattern.ExtGlob); got != tt.want {
			t.Errorf("Match(%q from %q, %q) = %v, want %v", p, tt.word, tt.s, got, tt.want)
		}
	}
}
