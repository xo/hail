package arith

// This test evaluates a variable 1024 levels deep. A test of TinyGo runs
// on a goroutine, which needs -stack-size=8MB for that (D28).

import "testing"

func TestRecursionLimit(t *testing.T) {
	env := newEnv()
	env.vars["ra"] = "rb"
	env.vars["rb"] = "ra"
	_, err := Eval(env, "ra")
	want := `rb: expression recursion level exceeded (error token is "rb")`
	if err == nil || err.Error() != want {
		t.Errorf("Eval(ra) error = %v, want %s", err, want)
	}
}
