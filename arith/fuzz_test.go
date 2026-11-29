package arith

import "testing"

// FuzzEval checks that no expression panics or hangs.
func FuzzEval(f *testing.F) {
	for _, s := range []string{
		"1 + 2 * 3", "x = y = 3", "a[i++] += 2", "1 ? 2 : 3", "0 && 1/0",
		"2 ** 63", "64#@_", "((((1))))", "x++ ++", "--x", "1 << 64", "b[c[d[1]]]",
		"r", "a ? b : c ? d : e", "!~-+1", "x[", "08",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		if len(expr) > 256 {
			return
		}
		env := newEnv()
		env.vars["r"] = "r + 1"
		env.vars["s"] = expr
		_, _ = Eval(env, expr)
		_, _ = Eval(env, "s")
	})
}
