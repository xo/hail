package oracletest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// root is the folder guests/tmux, seen from a package in guests/tmux/internal.
var root = filepath.Join("..", "..") //nolint:gochecknoglobals // it never changes

// Dir returns the folder in which test/oracle/build.sh built C tmux, as an
// absolute path. It skips the test when the program is not there.
func Dir(t testing.TB) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join(root, "test", ".oracle", "current"))
	if err != nil {
		t.Fatalf("finding C tmux: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tmux")); err != nil {
		t.Skipf("no C tmux, test/oracle/build.sh builds it: %v", err)
	}
	return dir
}

// Program returns the path of C tmux. It skips the test when it is not there.
func Program(t testing.TB) string {
	t.Helper()
	return filepath.Join(Dir(t), "tmux")
}

// BuildTmux compiles test/oracle/NAME.c with the code of C tmux, and returns the
// path of the program. The program has a main of its own. It can include a C
// file of tmux, and then the object of that file is not used. BuildTmux skips
// the test when C tmux or a tool is not there. When both are there and the
// program does not compile, the test fails.
func BuildTmux(t testing.TB, name string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the reference is C tmux on Linux")
	}
	tree := Dir(t)
	for _, tool := range []string{"cc", "ar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("building a program with C tmux: %v", err)
		}
	}
	makefile, err := os.ReadFile(filepath.Join(tree, "Makefile"))
	if err != nil {
		t.Skipf("no Makefile of C tmux: %v", err)
	}
	// The linker takes from an archive only what the program does not have.
	dir := t.TempDir()
	archive := filepath.Join(dir, "libtmux.a")
	args := []string{"rcs", archive}
	for _, pattern := range []string{"*.o", "compat/*.o"} {
		objects, err := filepath.Glob(filepath.Join(tree, pattern))
		if err != nil {
			t.Fatal(err)
		}
		if len(objects) == 0 {
			t.Skipf("C tmux in %s has no objects %s", tree, pattern)
		}
		args = append(args, objects...)
	}
	if out, err := exec.CommandContext(t.Context(), "ar", args...).CombinedOutput(); err != nil {
		t.Fatalf("making %s: %v\n%s", archive, err, out)
	}

	bin := filepath.Join(dir, name)
	src := filepath.Join(root, "test", "oracle", name+".c")
	// The definitions of the Makefile are written for a shell. tmux.o has a main
	// too, and the linker takes the first one.
	script := `cc -O1 -w -std=gnu99 -Wl,-z,muldefs -o "$1" "$2" -iquote "$3" -I"$3" -I"$3/compat" ` + variable(makefile, "DEFS") +
		includes(makefile) + ` -DTMUX_VERSION='"test"' -DTMUX_CONF='""' -DTMUX_LOCK_CMD='""' -DTMUX_TERM='"tmux-256color"' "$4" ` +
		variable(makefile, "LIBS")
	out, err := exec.CommandContext(t.Context(), "sh", "-c", script, "sh", bin, src, tree, archive).CombinedOutput()
	if err != nil {
		t.Fatalf("building %s: %v\n%s", src, err, out)
	}
	return bin
}

// includes returns the folders of headers that AM_CPPFLAGS names, for cc.
func includes(makefile []byte) string {
	joined := bytes.ReplaceAll(makefile, []byte("\\\n"), []byte(" "))
	flags := ""
	for word := range strings.FieldsSeq(variable(joined, "AM_CPPFLAGS")) {
		if strings.HasPrefix(word, "-I/") {
			flags += " " + word
		}
	}
	return flags
}

// variable returns the value of a variable of a Makefile that has one line.
func variable(makefile []byte, name string) string {
	m := regexp.MustCompile(`(?m)^` + name + ` *= *(.*)$`).FindSubmatch(makefile)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}
