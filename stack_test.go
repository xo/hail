//go:build unix && (!tinygo || linux)

package main

import (
	"strings"
	"testing"
	"time"
)

// TestGoroutineStack runs a deep recursion in each kind of goroutine that
// hail starts, and checks that hail reaches the limit of bash or of hail
// and prints its error. Under TinyGo, each goroutine has a stack of fixed
// size, and a build without -stack-size=8MB crashes here (D28).
func TestGoroutineStack(t *testing.T) {
	const (
		recursion = `b: expression recursion level exceeded (error token is "b")`
		fork      = "fork: Resource temporarily unavailable"
		nesting   = "f: maximum function nesting level exceeded (1000)"
	)
	tests := []struct {
		name, script, stdout, stderr string
	}{
		{"arithmetic in a pipeline stage", `a=b; b=a; echo $((a)) | cat`, "", recursion},
		{"arithmetic in a job", `a=b; b=a; echo $((a)) & wait`, "", recursion},
		{"arithmetic in a process substitution", `a=b; b=a; cat <(echo $((a)))`, "", recursion},
		{"arithmetic in a coprocess", `a=b; b=a; coproc { echo $((a)); }; wait`, "", recursion},
		{"command substitution in a pipeline stage", `f() { echo $(f); }; f | cat`, "\n", fork},
		{"command substitution in a job", `f() { x=$(f); }; f & wait`, "", fork},
		{"subshells in a pipeline stage", `f() { (f); }; f | cat`, "", fork},
		{"functions in a pipeline stage", `f() { if (($1 < 1000)); then f $(($1 + 1)); else echo $1; fi; }; f 0 | cat`, "1000\n", ""},
		{"FUNCNEST in a pipeline stage", `FUNCNEST=1000; f() { f; }; f | cat`, "", nesting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, st := runHail(t, 60*time.Second, "-c", tt.script)
			if st.Signal != nil {
				t.Fatalf("hail ended on %v. A build of TinyGo needs -stack-size=8MB (D28). stderr: %.300q", st.Signal, stderr)
			}
			if stdout != tt.stdout || !strings.Contains(stderr, tt.stderr) {
				t.Errorf("hail = %q, %.300q, want %q and a stderr that holds %q", stdout, stderr, tt.stdout, tt.stderr)
			}
		})
	}
}
