//go:build unix && (!tinygo || linux)

package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestHelpText runs --help and an option that hail does not take, under
// the names hail and bash. Under the name bash, a build with the tag
// gnubash writes the texts of GNU bash. Any other build or name writes the
// help of ox (D38).
func TestHelpText(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := append(os.Environ(), asHail+"=1")
	for _, name := range []string{"hail", "bash"} {
		t.Run(name, func(t *testing.T) {
			stdout, _, st := runProgram(t, 10*time.Second, self, env, name, "--help")
			gnu := name == "bash" && gnuUsage != nil
			switch {
			case st.Code != 0:
				t.Errorf("%s --help: status %d", name, st.Code)
			case gnu && !strings.HasPrefix(stdout, "GNU bash, version ") && !strings.Contains(stdout, "\nUsage:\t"+name+" [GNU long option]"):
				t.Errorf("%s --help does not give the help of bash: %q", name, stdout)
			case !gnu && !strings.HasPrefix(stdout, name+" a shell that runs bash scripts\n\nUsage:\n  "+name+" [flags] [args]\n"):
				t.Errorf("%s --help does not give the help of ox: %q", name, stdout)
			case stdout != helpText(name):
				t.Errorf("%s --help = %q, want %q", name, stdout, helpText(name))
			}
			_, stderr, st := runProgram(t, 10*time.Second, self, env, name, "-z")
			if want := name + ": -z: invalid option\n" + usageText(name); stderr != want || st.Code != 2 {
				t.Errorf("%s -z: status %d, stderr %q, want 2, %q", name, st.Code, stderr, want)
			}
		})
	}
}
