// Package reftest compiles a C program with the code of C tmux, so that a test
// can ask one function of the reference (D108).
package reftest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// Build compiles test/oracle/NAME.c with the object files that
// test/oracle/build.sh made, and returns the path of the program. The program
// can include a C file of tmux, and then the object of that file is not used.
// It skips the test when the reference is not there. When the reference is
// there and the program does not compile, the test fails.
func Build(t testing.TB, name string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the reference is C tmux on Linux")
	}
	for _, tool := range []string{"cc", "ar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no C compiler: %v", err)
		}
	}
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, "test", ".oracle", "current")
	makefile, err := os.ReadFile(filepath.Join(tree, "Makefile"))
	if err != nil {
		t.Skipf("no reference, run test/oracle/build.sh: %v", err)
	}
	objects, err := filepath.Glob(filepath.Join(tree, "*.o"))
	if err != nil {
		t.Fatal(err)
	}
	compat, err := filepath.Glob(filepath.Join(tree, "compat", "*.o"))
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) == 0 {
		t.Skip("the reference has no object files, run test/oracle/build.sh")
	}

	// The linker takes from an archive only what the program does not have.
	dir := t.TempDir()
	archive := filepath.Join(dir, "libtmux.a")
	args := append([]string{"rcs", archive}, objects...)
	if out, err := exec.Command("ar", append(args, compat...)...).CombinedOutput(); err != nil {
		t.Fatalf("making %s: %v\n%s", archive, err, out)
	}

	bin := filepath.Join(dir, name)
	// The definitions are written for a shell.
	script := `cc -O1 -w -std=gnu99 -o "$1" "$2" -I"$3" -I"$3/compat" ` + variable(makefile, "DEFS") +
		` -DTMUX_VERSION='"test"' -DTMUX_CONF='""' -DTMUX_LOCK_CMD='""' -DTMUX_TERM='"tmux-256color"' "$4" ` +
		variable(makefile, "LIBS")
	src := filepath.Join(root, "test", "oracle", name+".c")
	out, err := exec.Command("sh", "-c", script, "sh", bin, src, tree, archive).CombinedOutput()
	if err != nil {
		t.Fatalf("building %s: %v\n%s", src, err, out)
	}
	return bin
}

// moduleRoot finds the folder of go.mod above the current one.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("finding the module: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", os.ErrNotExist
		}
		dir = up
	}
}

// variable returns the value of a variable of a Makefile that has one line.
func variable(makefile []byte, name string) string {
	m := regexp.MustCompile(`(?m)^` + name + ` *= *(.*)$`).FindSubmatch(makefile)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}
