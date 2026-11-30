package compat

import (
	"slices"
	"testing"
)

// TestCompare checks each rule of the comparison against a golden answer.
func TestCompare(t *testing.T) {
	t.Parallel()
	want := GoldenCase{
		ExitCode: 1,
		Stdout:   Text("a  b\n"),
		Stderr:   Text("bash: line 1: x: command not found\n"),
		Files: []GoldenFile{
			{Path: Text("dir"), Type: "dir"},
			{Path: Text("dir/out"), Type: "file", Contents: Text("hi\n")},
			{Path: Text("link"), Type: "symlink"},
		},
	}
	tests := []struct {
		name  string
		c     Case
		want  GoldenCase
		edit  func(*GoldenCase)
		parts []string
	}{
		{name: "the same answer", edit: func(*GoldenCase) {}},
		{name: "another exit code", edit: func(g *GoldenCase) { g.ExitCode = 0 }, parts: []string{"exit_code"}},
		{name: "a signal", edit: func(g *GoldenCase) { g.Signal = "killed" }, parts: []string{"exit_code"}},
		{name: "out of time", edit: func(g *GoldenCase) { g.TimedOut = true }, parts: []string{"exit_code"}},
		{name: "another output", edit: func(g *GoldenCase) { g.Stdout = Text("a b\n") }, parts: []string{"stdout"}},
		{
			name:  "white space, when the case ignores it",
			c:     Case{IgnoreWhitespace: true},
			edit:  func(g *GoldenCase) { g.Stdout = Text("a\tb ") },
			parts: nil,
		},
		{name: "another error", edit: func(g *GoldenCase) { g.Stderr = nil }, parts: []string{"stderr"}},
		{name: "an error that the case ignores", c: Case{IgnoreStderr: true}, edit: func(g *GoldenCase) { g.Stderr = nil }},
		{
			name: "an error that was ignored when it was recorded",
			want: GoldenCase{Ignored: []string{"stderr"}},
			edit: func(g *GoldenCase) { g.Stderr = Text("other") },
		},
		{
			name: "an output that was unstable when it was recorded",
			want: GoldenCase{Unstable: []string{"stdout"}},
			edit: func(g *GoldenCase) { g.Stdout = Text("other") },
		},
		{name: "another exit code that the case ignores", c: Case{IgnoreExitStatus: true}, edit: func(g *GoldenCase) { g.ExitCode = 7 }},
		{
			name:  "a file with other contents",
			edit:  func(g *GoldenCase) { g.Files[1].Contents = Text("ho\n") },
			parts: []string{"files"},
		},
		{
			name:  "a file that is missing",
			edit:  func(g *GoldenCase) { g.Files = g.Files[:1] },
			parts: []string{"files", "files"},
		},
		{
			name:  "a file that is extra",
			edit:  func(g *GoldenCase) { g.Files = append(g.Files, GoldenFile{Path: Text("new"), Type: "file"}) },
			parts: []string{"files"},
		},
		{
			name:  "a folder that is a file",
			edit:  func(g *GoldenCase) { g.Files[0].Type = "file" },
			parts: []string{"files"},
		},
		{
			name: "a symbolic link with another target",
			edit: func(g *GoldenCase) { g.Files[2].Target = Text("/elsewhere") },
		},
		{
			name: "a file with another mode",
			edit: func(g *GoldenCase) { g.Files[1].Executable = true },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := clone(want)
			w.Ignored, w.Unstable = tt.want.Ignored, tt.want.Unstable
			got := clone(want)
			tt.edit(&got)
			var parts []string
			for _, d := range Compare(&tt.c, w, got) {
				parts = append(parts, d.Part)
			}
			if !slices.Equal(parts, tt.parts) {
				t.Errorf("got differences in %v, want %v", parts, tt.parts)
			}
		})
	}
}

// clone returns a copy of a that shares no slice with it.
func clone(a GoldenCase) GoldenCase {
	a.Files = slices.Clone(a.Files)
	return a
}

// TestExpectedAnswer checks the answer of a case of brush alone, which gives
// its own expected output.
func TestExpectedAnswer(t *testing.T) {
	t.Parallel()
	out, code := "hi\n", 3
	want, skipped := expectedAnswer(&Case{Name: "c", ExpectedStdout: &out, ExpectedExitCode: &code})
	if skipped != "" || string(want.Stdout) != out || want.ExitCode != code {
		t.Fatalf("got %+v and %q", want, skipped)
	}
	if !slices.Equal(want.Ignored, []string{"stderr", "files"}) {
		t.Errorf("ignored %v, want [stderr files]", want.Ignored)
	}
	if _, skipped := expectedAnswer(&Case{Name: "none"}); skipped == "" {
		t.Error("a case with no expected output is not skipped")
	}
}

// TestLoadSuite pairs every case of the repository with an answer.
func TestLoadSuite(t *testing.T) {
	t.Parallel()
	entries, err := LoadSuite(casesDir, goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	var compat, brush, skipped int
	for _, e := range entries {
		switch {
		// A case of D44 is skipped, and it has a golden answer.
		case e.Skipped != "" && !e.ProcessOnly:
			skipped++
		case len(e.File) > 7 && e.File[:7] == "compat/":
			compat++
		default:
			brush++
		}
	}
	// The counts of W23 and W26: 3,617 cases answered by bash, 29 of them on
	// a pseudo-terminal, which a system other than Linux skips. The rest are
	// cases of brush alone that give their expected output.
	want := 3617
	if !ptySupported {
		want -= 29
	}
	if compat != want {
		t.Errorf("found %d cases with a golden answer, want %d", compat, want)
	}
	if brush == 0 || skipped == 0 {
		t.Errorf("found %d cases of brush alone and %d skipped, want some of each", brush, skipped)
	}
}
