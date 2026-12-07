package patch

import (
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of patch and compares the answers with GNU
// patch.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Patch)
}

// TestUnsupported checks the input and the flags that the applet does not
// read, where GNU patch does more. Each ends with status 2.
func TestUnsupported(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"context diff", nil, "*** f\n--- f\n***************\n*** 1 ****\n! a\n--- 1 ----\n! b\n", "the input holds a context diff"},
		{"normal diff", nil, "1c1\n< a\n---\n> b\n", "the input holds a normal diff"},
		{"rename", nil, "diff --git a/x b/y\nsimilarity index 100%\nrename from x\nrename to y\n", "an extended header of git: rename from x"},
		{"output", []string{"-o", "x"}, "", "-o is not supported by this patch"},
		{"merge", []string{"--merge"}, "", "--merge is not supported by this patch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &applettest.Case{Name: tt.name, Args: append([]string{"patch"}, tt.args...), Stdin: tt.stdin}
			got, err := applettest.Run(Patch, c)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != 2 || !strings.Contains(got.Stderr, tt.want) || !strings.HasPrefix(got.Stderr, "patch: **** ") {
				t.Errorf("got %q, status %d, want %q and status 2", got.Stderr, got.Status, tt.want)
			}
		})
	}
}

// TestGitMode checks that "new file mode" of git gives the mode of a file
// that the patch creates, as GNU patch gives it.
func TestGitMode(t *testing.T) {
	c := &applettest.Case{
		Name:  "git mode",
		Args:  []string{"patch", "-p1"},
		Stdin: "diff --git a/g b/g\nnew file mode 100755\nindex 0000000..1234567\n--- /dev/null\n+++ b/g\n@@ -0,0 +1 @@\n+1\n",
	}
	got, err := applettest.Run(Patch, c)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != 0 || len(got.Files) != 1 || got.Files[0].Mode != "755" || got.Files[0].Data != "1\n" {
		t.Errorf("got %q, status %d, files %+v", got.Stdout, got.Status, got.Files)
	}
}
