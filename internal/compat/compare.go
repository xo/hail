package compat

// This file ports src/comparison.rs of brush-test-harness: how the answer of
// the shell under test is compared with the answer of bash.

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// Difference is one part of an answer that differs from the golden answer.
type Difference struct {
	// Part names the part: "exit_code", "stdout", "stderr" or "files".
	Part string
	// Want and Got describe the golden answer and the answer of the shell.
	Want, Got string
}

// String describes the difference.
func (d Difference) String() string {
	return d.Part + ": want " + d.Want + ", got " + d.Got
}

// Compare compares the answer got of the shell under test with the golden
// answer want of the case c. It skips the parts that the case ignores and the
// parts that were unstable when they were recorded, and compares the parts
// that hold the time of the recording by their form.
func Compare(c *Case, want, got GoldenCase) []Difference {
	skip := func(part string) bool {
		return slices.Contains(want.Ignored, part) || slices.Contains(want.Unstable, part)
	}
	var diffs []Difference
	if !c.IgnoreExitStatus && !skip("exit_code") {
		if w, g := describeStatus(want), describeStatus(got); w != g {
			diffs = append(diffs, Difference{Part: "exit_code", Want: w, Got: g})
		}
	}
	// matches compares one part of the output. A part that holds the time
	// of the recording is compared by its form (clockForm).
	matches := func(part string, w, g []byte) bool {
		if slices.Contains(want.Clock, part) {
			w, g = clockForm(w), clockForm(g)
		}
		return outputMatches(w, g, c.IgnoreWhitespace)
	}
	if !c.IgnoreStdout && !skip("stdout") && !matches("stdout", want.Stdout, got.Stdout) {
		diffs = append(diffs, Difference{Part: "stdout", Want: strconv.Quote(string(want.Stdout)), Got: strconv.Quote(string(got.Stdout))})
	}
	if !c.IgnoreStderr && !skip("stderr") && !matches("stderr", want.Stderr, got.Stderr) {
		diffs = append(diffs, Difference{Part: "stderr", Want: strconv.Quote(string(want.Stderr)), Got: strconv.Quote(string(got.Stderr))})
	}
	if !skip("files") {
		diffs = append(diffs, compareFiles(want.Files, got.Files)...)
	}
	return diffs
}

// describeStatus describes how the shell ended: its exit code, the signal
// that ended it, and whether it ran out of time.
func describeStatus(a GoldenCase) string {
	s := strconv.Itoa(a.ExitCode)
	if a.Signal != "" {
		s += " (" + a.Signal + ")"
	}
	if a.TimedOut {
		s += " (out of time)"
	}
	return s
}

// whitespace matches a run of white space, as \s+ does in the regex crate.
var whitespace = regexp.MustCompile(`\s+`)

// outputMatches reports whether two outputs are the same. With
// ignoreWhitespace, each run of white space counts as one space, as
// output_matches of brush-test-harness does.
func outputMatches(want, got []byte, ignoreWhitespace bool) bool {
	if ignoreWhitespace {
		want = whitespace.ReplaceAll(want, []byte(" "))
		got = whitespace.ReplaceAll(got, []byte(" "))
	}
	return bytes.Equal(want, got)
}

// compareFiles compares the files of two answers, as diff_dirs of
// brush-test-harness does. A file must have the same contents, and a folder
// must be a folder. Of any other kind of entry, such as a symbolic link, only
// its presence counts. An entry that is on one side only is a difference.
func compareFiles(want, got []GoldenFile) []Difference {
	byPath := make(map[string]GoldenFile, len(got))
	for _, f := range got {
		byPath[string(f.Path)] = f
	}
	var diffs []Difference
	seen := make(map[string]bool, len(want))
	for _, w := range want {
		path := string(w.Path)
		seen[path] = true
		g, ok := byPath[path]
		switch {
		case !ok:
			diffs = append(diffs, Difference{Part: "files", Want: strconv.Quote(path) + " to be there", Got: "no such entry"})
		case w.Type == "file" && g.Type != "file", w.Type == "dir" && g.Type != "dir":
			diffs = append(diffs, Difference{Part: "files", Want: strconv.Quote(path) + " as a " + w.Type, Got: "a " + g.Type})
		case w.Type == "file" && !bytes.Equal(w.Contents, g.Contents):
			diffs = append(diffs, Difference{
				Part: "files",
				Want: fmt.Sprintf("%q to hold %q", path, w.Contents),
				Got:  strconv.Quote(string(g.Contents)),
			})
		}
	}
	for _, g := range got {
		if path := string(g.Path); !seen[path] {
			diffs = append(diffs, Difference{Part: "files", Want: "no entry " + strconv.Quote(path), Got: "a " + g.Type})
		}
	}
	return diffs
}

// dropIgnored empties the parts of out that the case ignores, and names them
// in out.Ignored. A part that the harness ignores often changes from run to
// run, such as the output of time, and an empty part keeps a golden file the
// same from one recording to the next.
func dropIgnored(c *Case, out *GoldenCase) {
	if c.IgnoreExitStatus {
		out.ExitCode, out.Signal = 0, ""
		out.Ignored = append(out.Ignored, "exit_code")
	}
	if c.IgnoreStdout {
		out.Stdout = nil
		out.Ignored = append(out.Ignored, "stdout")
	}
	if c.IgnoreStderr {
		out.Stderr = nil
		out.Ignored = append(out.Ignored, "stderr")
	}
}

// UnstableParts names the parts of two answers to one case that differ, for
// the recorder, which runs each case twice.
func UnstableParts(a, b GoldenCase) []string {
	var parts []string
	if describeStatus(a) != describeStatus(b) {
		parts = append(parts, "exit_code")
	}
	if !bytes.Equal(a.Stdout, b.Stdout) {
		parts = append(parts, "stdout")
	}
	if !bytes.Equal(a.Stderr, b.Stderr) {
		parts = append(parts, "stderr")
	}
	if !slices.EqualFunc(a.Files, b.Files, func(x, y GoldenFile) bool {
		return bytes.Equal(x.Path, y.Path) && x.Type == y.Type && x.Executable == y.Executable &&
			bytes.Equal(x.Contents, y.Contents) && bytes.Equal(x.Target, y.Target)
	}) {
		parts = append(parts, "files")
	}
	return parts
}
