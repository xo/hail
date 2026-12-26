// Package oracletest gives a test the answers of the reference: of C tmux, and
// of the C libraries that it uses (D108).
package oracletest

import (
	"bytes"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Build compiles the program test/oracle/NAME.c with the arguments args, and
// returns its path. It skips the test when the system is not Linux, or when
// it has no compiler or library.
func Build(t testing.TB, name string, args ...string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the reference is the C library of Linux")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler on PATH")
	}
	bin := filepath.Join(t.TempDir(), name)
	src := filepath.Join(root, "test", "oracle", name+".c")
	out, err := exec.Command("cc", append([]string{"-O1", "-o", bin, src}, args...)...).CombinedOutput()
	if err != nil {
		t.Skipf("building %s: %v\n%s", src, err, out)
	}
	return bin
}

// Ask sends the lines to the program bin, with the variables env, and returns
// one answer for each line.
func Ask(t testing.TB, bin string, env, lines []string) []string {
	t.Helper()
	c := exec.Command(bin)
	c.Env = append(os.Environ(), env...)
	c.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		t.Fatalf("asking %s: %v\n%s", bin, err, stderr.String())
	}
	answers := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(answers) != len(lines) {
		t.Fatalf("%s gave %d answers to %d questions", bin, len(answers), len(lines))
	}
	return answers
}

// Hex returns s as the programs read it.
func Hex(s string) string {
	if s == "" {
		return "-"
	}
	return hex.EncodeToString([]byte(s))
}
