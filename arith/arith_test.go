package arith

import (
	"errors"
	"strconv"
	"testing"
)

// mapEnv is an [Env] on maps. An indexed array keeps its elements by the
// decimal text of the index.
type mapEnv struct {
	vars   map[string]string
	arrays map[string]map[string]string
	assoc  map[string]bool
}

func newEnv() *mapEnv {
	return &mapEnv{vars: map[string]string{}, arrays: map[string]map[string]string{}, assoc: map[string]bool{}}
}

func (m *mapEnv) Var(name string) (string, error) {
	if a, ok := m.arrays[name]; ok {
		return a["0"], nil
	}
	return m.vars[name], nil
}

func (m *mapEnv) IsAssoc(name string) bool { return m.assoc[name] }

func (m *mapEnv) Element(name, key string) (string, error) {
	if a, ok := m.arrays[name]; ok {
		return a[key], nil
	}
	if key == "0" {
		return m.vars[name], nil
	}
	return "", nil
}

func (m *mapEnv) SetVar(name string, v int64) error {
	if name == "ro" {
		return errors.New("ro: readonly variable")
	}
	m.vars[name] = strconv.FormatInt(v, 10)
	return nil
}

func (m *mapEnv) SetElement(name, key string, v int64) error {
	a, ok := m.arrays[name]
	if !ok {
		a = map[string]string{}
		m.arrays[name] = a
	}
	a[key] = strconv.FormatInt(v, 10)
	return nil
}

// The answers are those of bash 5.3, checked with echo $((expr)) on
// 2026-11-28.
func TestEval(t *testing.T) {
	tests := []struct {
		expr string
		want int64
	}{
		{"", 0},
		{"   ", 0},
		{"1 + 1", 2},
		{"2 * 3 + 4", 10},
		{"2 + 3 * 4", 14},
		{"(2 + 3) * 4", 20},
		{"7 / 2", 3},
		{"7 / -2", -3},
		{"-7 % 3", -1},
		{"10 % -3", 1},
		{"2 ** 10", 1024},
		{"2 ** 3 ** 2", 512},
		{"-2 ** 2", 4},
		{"2 ** 63", -9223372036854775808},
		{"2 ** 64", 0},
		{"1 << 4", 16},
		{"32 >> 2", 8},
		{"1 << 64", 1},
		{"1 << -1", -9223372036854775808},
		{"-1 >> 1", -1},
		{"5 <= 5", 1},
		{"1 < 2 > 0", 1},
		{"1 == 1 == 1", 1},
		{"3 & 5 | 2 ^ 7", 5},
		{"~0", -1},
		{"!0", 1},
		{"!10", 0},
		{"- -1", 1},
		{"--1", 1},
		{"++1", 1},
		{"!-1", 0},
		{"1+++2", 3},
		{"1 ? 2 : 3", 2},
		{"0 ? 2 : 3", 3},
		{"1 ? 2 : 3 , 4", 4},
		{"0 && 1/0", 0},
		{"1 || 1/0", 1},
		{"0 ? 1/0 : 2", 2},
		{"1 ? 2 : 1/0", 2},
		{"010", 8},
		{"0x10", 16},
		{"0X1F", 31},
		{"0x", 0},
		{"2#101", 5},
		{"16#fF", 255},
		{"36#zZ", 1295},
		{"64#@", 62},
		{"64#_", 63},
		{"64#Z", 61},
		{"9223372036854775808", -9223372036854775808},
		{"-9223372036854775808", -9223372036854775808},
		{"0x7fffffffffffffff + 1", -9223372036854775808},
		{"-(-9223372036854775807-1)", -9223372036854775808},
		{"(-9223372036854775807-1) / -1", -9223372036854775808},
		{"(-9223372036854775807-1) % -1", 0},
		{"x = y = 3", 3},
		{"unset", 0},
	}
	for _, tt := range tests {
		got, err := Eval(newEnv(), tt.expr)
		if err != nil || got != tt.want {
			t.Errorf("Eval(%q) = %d, %v, want %d", tt.expr, got, err, tt.want)
		}
	}
}

func TestEvalVariables(t *testing.T) {
	env := newEnv()
	env.vars["x"] = "3 + 4"
	env.vars["y"] = " 3 "
	env.vars["h"] = "0x10"
	env.vars["i"] = "5"
	env.arrays["a"] = map[string]string{"0": "1", "1": "2", "2": "3"}
	env.arrays["A"] = map[string]string{"k": "5"}
	env.assoc["A"] = true
	tests := []struct {
		expr string
		want int64
	}{
		{"x * 2", 14},
		{"y * 2", 6},
		{"h", 16},
		{"i++ + ++i", 12},
		{"i", 7},
		{"a[1] + a[2]", 5},
		{"a[i-6]", 2},
		{"a[1] += 10", 12},
		{"a[1]", 12},
		{"A[k] + 1", 6},
		{"A[ k ]", 0},
		{"n += 2, n *= 3, n", 6},
		{"m = 7, m /= 2", 3},
		{"q--", 0},
		{"q", -1},
	}
	for _, tt := range tests {
		got, err := Eval(env, tt.expr)
		if err != nil || got != tt.want {
			t.Errorf("Eval(%q) = %d, %v, want %d", tt.expr, got, err, tt.want)
		}
	}
}

func TestEvalErrors(t *testing.T) {
	env := newEnv()
	env.vars["bad"] = "1+"
	tests := []struct {
		expr string
		want string
	}{
		{" 1 + ", `1 + : arithmetic syntax error: operand expected (error token is "+ ")`},
		{"1/0", `1/0: division by 0 (error token is "0")`},
		{" 1 / 0  ", `1 / 0  : division by 0 (error token is "0  ")`},
		{"3 % 0", `3 % 0: division by 0 (error token is "0")`},
		{"(1", "(1: missing `)' (error token is \"1\")"},
		{"1)", `1): arithmetic syntax error in expression (error token is ")")`},
		{"1 2", `1 2: arithmetic syntax error in expression (error token is "2")`},
		{"a b", `a b: arithmetic syntax error in expression (error token is "b")`},
		{" 07 + 08 ", `07 + 08: value too great for base (error token is "08")`},
		{"2#3", `2#3: value too great for base (error token is "2#3")`},
		{"65#1", `65#1: invalid arithmetic base (error token is "65#1")`},
		// A base after a leading 0, or a second base, is an invalid number,
		// as in arith.tests of the tests of bash.
		{"0#4", `0#4: invalid number (error token is "0#4")`},
		{"2#110#11", `2#110#11: invalid number (error token is "2#110#11")`},
		{"0x1#2", `0x1#2: invalid number (error token is "0x1#2")`},
		{"10#", `10#: invalid integer constant (error token is "10#")`},
		{"1e3", `1e3: value too great for base (error token is "1e3")`},
		{"1 ? 2", "1 ? 2: `:' expected for conditional expression (error token is \"2\")"},
		{"1 ? : 2", `1 ? : 2: expression expected (error token is ": 2")`},
		{"1 = 2", `1 = 2: attempted assignment to non-variable (error token is "= 2")`},
		{"(x)=1", `(x)=1: attempted assignment to non-variable (error token is "=1")`},
		{"-x=1", `-x=1: attempted assignment to non-variable (error token is "=1")`},
		{"x ? 1 : 2 = 3", `x ? 1 : 2 = 3: attempted assignment to non-variable (error token is "= 3")`},
		{"x++ ++", `x++ ++: arithmetic syntax error: operand expected (error token is "+")`},
		{"--x++ ", `--x++ : ++: assignment requires lvalue (error token is "++ ")`},
		{"++x--", `++x--: --: assignment requires lvalue (error token is "--")`},
		{"2**-1", `2**-1: exponent less than 0 (error token is "1")`},
		{"x**=3", `x**=3: arithmetic syntax error: operand expected (error token is "=3")`},
		{"$", `$: arithmetic syntax error: operand expected (error token is "$")`},
		{"1 $", `1 $: arithmetic syntax error: invalid arithmetic operator (error token is "$")`},
		{"1.5", `1.5: arithmetic syntax error: invalid arithmetic operator (error token is ".5")`},
		{"1 :", `1 :: arithmetic syntax error in expression (error token is ":")`},
		{"x[", `x[: bad array subscript (error token is "x[")`},
		{"x[1/0]", `1/0: division by 0 (error token is "0")`},
		{"x[a b]", `a b: arithmetic syntax error in expression (error token is "b")`},
		{"--", `--: arithmetic syntax error: operand expected (error token is "-")`},
		{"x--y", `x--y: arithmetic syntax error in expression (error token is "y")`},
		{"bad", `1+: arithmetic syntax error: operand expected (error token is "+")`},
		{"ro = 1", `ro: readonly variable`},
	}
	for _, tt := range tests {
		_, err := Eval(env, tt.expr)
		if err == nil || err.Error() != tt.want {
			t.Errorf("Eval(%q) error = %v, want %s", tt.expr, err, tt.want)
		}
	}
}

// TestSubscriptOnce evaluates the index of an element once for x[i]++,
// ++x[i] and x[i] op= v, as bash 5.3 does: i=0; ((a[i++]++)) leaves i at 1.
func TestSubscriptOnce(t *testing.T) {
	tests := []struct {
		expr string
		i    string
		elem string
	}{
		{"a[i++]++", "1", "1"},
		{"++a[i++]", "1", "1"},
		{"a[i++] += 5", "1", "5"},
		{"a[i++] = 3", "1", "3"},
		{"a[i++]--", "1", "-1"},
	}
	for _, tt := range tests {
		env := newEnv()
		env.vars["i"] = "0"
		if _, err := Eval(env, tt.expr); err != nil {
			t.Errorf("%q: %v", tt.expr, err)
			continue
		}
		if got := env.vars["i"]; got != tt.i {
			t.Errorf("%q: i = %s, want %s", tt.expr, got, tt.i)
		}
		if got := env.arrays["a"]["0"]; got != tt.elem {
			t.Errorf("%q: a[0] = %q, want %q", tt.expr, got, tt.elem)
		}
	}
}
