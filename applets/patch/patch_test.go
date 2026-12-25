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
// read, where GNU patch does more. Each ends with status 2, and changes no
// file. GNU patch gives an ed script to the program ed, which the applet never
// does. The names in those cases are the ones of CVE-2019-13638 and
// CVE-2018-20969.
func TestUnsupported(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"rename", nil, "diff --git a/x b/y\nsimilarity index 100%\nrename from x\nrename to y\n", "an extended header of git: rename from x"},
		{"merge", []string{"--merge"}, "", "--merge is not supported by this patch"},
		{"ed script", nil, "--- f\n+++ f\n1c\nx\n.\n", edScript},
		{"ed script with an operand", []string{"f"}, "1d\n", edScript},
		{"ed script with a command", []string{"f"}, "1a\nx\n.\n!touch bad\n", edScript},
		{"ed script with a command in the name", nil, "--- f;touch bad\n+++ f;touch bad\n1d\n", edScript},
		{"flag -e", []string{"-e", "f"}, "1d\n", "-e is not supported by this patch"},
		{"flag --ed", []string{"--ed", "f"}, "1d\n", "-e is not supported by this patch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &applettest.Case{Name: tt.name, Args: append([]string{"patch"}, tt.args...), Stdin: tt.stdin}
			c.Files = []applettest.File{{Path: "f", Data: "a\n"}}
			got, err := applettest.Run(Patch, c)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != 2 || !strings.Contains(got.Stderr, tt.want) || !strings.HasPrefix(got.Stderr, "patch: **** ") {
				t.Errorf("got %q, status %d, want %q and status 2", got.Stderr, got.Status, tt.want)
			}
			if len(got.Files) != 1 || got.Files[0].Data != "a\n" {
				t.Errorf("got the files %+v, want no change", got.Files)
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

// TestRejectMarker checks that a file of rejects keeps the line "\ No newline
// at end of file". GNU patch 2.8 leaves the line out, and so it joins the last
// line of a side with the line that follows.
func TestRejectMarker(t *testing.T) {
	const marker = "\\ No newline at end of file\n"
	tests := []struct {
		name  string
		stdin string
		want  string
	}{
		{
			"unified",
			"--- f\n+++ f\n@@ -1 +1 @@\n-x\n" + marker + "+y\n" + marker,
			"--- f\n+++ f\n@@ -1 +1 @@\n-x\n" + marker + "+y\n" + marker,
		},
		{
			"context",
			"*** f\n--- f\n***************\n*** 1 ****\n! x\n" + marker + "--- 1 ----\n! y\n",
			"*** f\n--- f\n***************\n*** 1 ****\n! x\n" + marker + "--- 1 ----\n! y\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &applettest.Case{Name: tt.name, Args: []string{"patch"}, Stdin: tt.stdin}
			c.Files = []applettest.File{{Path: "f", Data: "a\n"}}
			got, err := applettest.Run(Patch, c)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range got.Files {
				if f.Path == "f.rej" {
					if f.Data != tt.want {
						t.Errorf("got the rejects %q, want %q", f.Data, tt.want)
					}
					return
				}
			}
			t.Errorf("got no rejects: %q, %q, status %d", got.Stdout, got.Stderr, got.Status)
		})
	}
}
