// Package tmuxtest builds a test program that calls functions of C tmux, for
// the packages that port them (D108).
package tmuxtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// Build compiles test/oracle/NAME.c and links it with every object of the
// reference in test/.oracle/current. It skips the test when the reference is
// not there.
func Build(t testing.TB, name string) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current"))
	if err != nil {
		t.Fatalf("finding the reference: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "Makefile"))
	if err != nil {
		t.Skipf("no reference, test/oracle/build.sh makes it: %v", err)
	}
	args := []string{"-w", "-I" + dir}
	var libs []string
	for line := range strings.Lines(strings.ReplaceAll(string(data), "\\\n", " ")) {
		name, value, _ := strings.Cut(line, " = ")
		for word := range strings.FieldsSeq(value) {
			switch {
			case name == "LIBS" && strings.HasPrefix(word, "-l"):
				libs = append(libs, word)
			case name == "DEFS" && !strings.Contains(word, `"`) && strings.HasPrefix(word, "-D"),
				name == "AM_CPPFLAGS" && !strings.Contains(word, `"`) &&
					(strings.HasPrefix(word, "-D") || strings.HasPrefix(word, "-I/")):
				args = append(args, word)
			}
		}
	}
	for _, pattern := range []string{"*.o", "compat/*.o"} {
		objects, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil || len(objects) == 0 {
			t.Skipf("the reference in %s has no objects %s", dir, pattern)
		}
		args = append(args, objects...)
	}
	// The program has a main of its own, which the linker finds first.
	args = append(args, "-Wl,-z,muldefs")
	return oracletest.Build(t, name, append(args, libs...)...)
}
