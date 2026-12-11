package icdiff

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of icdiff and compares the answers with icdiff
// 2.0.10.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Icdiff)
}

// TestHelp runs the cases that print the help, which TestGolden skips. The
// applet has no --encoding and no --output-encoding, so the test removes the
// entries of those options from the help of icdiff before it compares.
func TestHelp(t *testing.T) {
	cases, err := applettest.ReadCases("../..", "icdiff")
	if err != nil {
		t.Fatal(err)
	}
	goldens, err := applettest.ReadGoldens("../..", "icdiff")
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]applettest.Answer)
	for _, g := range goldens.Cases {
		want[g.Name] = g
	}
	n := 0
	for i := range cases.Cases {
		c := &cases.Cases[i]
		if !strings.Contains(c.Skip, "TestHelp") {
			continue
		}
		n++
		t.Run(c.Name, func(t *testing.T) {
			w, ok := want[c.Name]
			if !ok {
				t.Fatal("no golden answer")
			}
			w.Stdout = withoutEncoding(w.Stdout)
			got, err := applettest.Run(Icdiff, c)
			if err != nil {
				t.Fatal(err)
			}
			applettest.Compare(t, c, got, &w)
		})
	}
	if n != 8 {
		t.Errorf("ran %d cases of the help, want 8", n)
	}
}

// withoutEncoding removes the entries of --encoding and --output-encoding
// from the help text s. An entry starts with two spaces and a dash, and its
// next lines are indented more.
func withoutEncoding(s string) string {
	var b strings.Builder
	drop := false
	for _, line := range strings.SplitAfter(s, "\n") {
		switch {
		case strings.HasPrefix(line, "  --encoding"), strings.HasPrefix(line, "  --output-encoding"):
			drop = true
			continue
		case strings.HasPrefix(line, "  -"), !strings.HasPrefix(line, " "):
			drop = false
		}
		if !drop {
			b.WriteString(line)
		}
	}
	return b.String()
}

// TestWithoutEncoding checks that the help of the applet is the help of
// icdiff without exactly two entries.
func TestWithoutEncoding(t *testing.T) {
	goldens, err := applettest.ReadGoldens("../..", "icdiff")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range goldens.Cases {
		if g.Name != "help" {
			continue
		}
		got := withoutEncoding(g.Stdout)
		if d := strings.Count(g.Stdout, "\n") - strings.Count(got, "\n"); d != 3 {
			t.Errorf("removed %d lines, want 3", d)
		}
		if strings.Contains(got, "encoding") {
			t.Error("the help still names an encoding")
		}
		return
	}
	t.Fatal("no case named help")
}

// TestCrash runs the cases where icdiff 2.0.10 ends with a traceback of
// Python or loops without end. The applet writes one line and ends with the
// status 2 (W133). The golden files do not hold these cases, because a
// traceback quotes the source of icdiff.
func TestCrash(t *testing.T) {
	files := []applettest.File{
		{Path: "a", Data: "one\ntwo\n"},
		{Path: "b", Data: "one\nthree\n"},
	}
	tests := []struct {
		args   []string
		env    []string
		stderr string
	}{
		{[]string{"--head=x"}, nil, `icdiff: --head: invalid literal for int(): "x"` + "\n"},
		{[]string{"--cols=abc"}, nil, `icdiff: --cols: invalid literal for int(): "abc"` + "\n"},
		{[]string{"--tabsize=1.5"}, nil, `icdiff: --tabsize: invalid literal for int(): "1.5"` + "\n"},
		{[]string{"-U", "-1"}, nil, "icdiff: -U: the number of context lines -1 is below 0\n"},
		{[]string{"--is-git-diff"}, nil, "icdiff: --is-git-diff needs the variable BASE\n"},
		{[]string{"--color-map=add"}, nil, `icdiff: --color-map: "add" has no colon` + "\n"},
		{[]string{"-E", "(a)\\1"}, nil, `icdiff: -E: the pattern "(a)\\1" is not one that this applet reads` + "\n"},
		{[]string{"--cols=3"}, nil, ""},
		{[]string{"--cols=0"}, nil, ""},
		{[]string{"--cols=19", "-N"}, nil, ""},
		{[]string{"-L", "{x}", "-L", "y"}, nil, ""},
		{[]string{"--is-git-diff"}, []string{"BASE={"}, ""},
	}
	for _, tt := range tests {
		c := &applettest.Case{
			Name:  strings.Join(tt.args, " "),
			Args:  append(append([]string{"icdiff"}, tt.args...), "a", "b"),
			Env:   tt.env,
			Files: files,
		}
		got, err := applettest.Run(Icdiff, c)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != 2 || got.Stdout != "" || !strings.HasPrefix(got.Stderr, "icdiff: ") || strings.Count(got.Stderr, "\n") != 1 {
			t.Errorf("%q: status %d, stdout %q, stderr %q, want status 2 and one line on stderr", c.Args, got.Status, got.Stdout, got.Stderr)
		}
		if tt.stderr != "" && got.Stderr != tt.stderr {
			t.Errorf("%q: stderr = %q, want %q", c.Args, got.Stderr, tt.stderr)
		}
	}
}

// gitFake is a fake git. It answers git config --get from the settings of
// config, and writes its arguments for git difftool.
func gitFake(config map[string]string) *applet.Command {
	return &applet.Command{Name: "git", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		args := inv.Args[1:]
		if len(args) == 3 && args[0] == "config" && args[1] == "--get" {
			v, ok := config[args[2]]
			if !ok {
				return applet.Exit(1)
			}
			_, _ = io.WriteString(inv.Stdout, v+"\n")
			return applet.Result{}
		}
		_, _ = io.WriteString(inv.Stdout, strings.Join(args, "|")+"\n")
		return applet.Result{}
	}}
}

// pagerFake is a fake pager. It writes its arguments, then its input, and
// ends with the status status.
func pagerFake(name string, status int) *applet.Command {
	return &applet.Command{Name: name, Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		_, _ = io.WriteString(inv.Stdout, strings.Join(inv.Args, " ")+"\n")
		_, _ = io.Copy(inv.Stdout, inv.Stdin)
		return applet.Exit(status)
	}}
}

// TestGit runs git-icdiff with a fake git and fake pagers, as the script
// git-icdiff of icdiff 2.0.10 runs them.
func TestGit(t *testing.T) {
	tests := []struct {
		name   string
		config map[string]string
		env    []string
		args   []string
		stdout string
		stderr string
		status int
	}{
		{
			name:   "defaults",
			args:   []string{"HEAD~1"},
			stdout: "less -R\ndifftool|--no-prompt|--extcmd=icdiff  --is-git-diff|HEAD~1\n",
		},
		{
			name:   "options and pager of icdiff",
			config: map[string]string{"icdiff.options": "-N --cols=100", "icdiff.pager": "view -x", "core.pager": "more"},
			stdout: "view -x\ndifftool|--no-prompt|--extcmd=icdiff -N --cols=100 --is-git-diff\n",
		},
		{
			name:   "pager of git",
			config: map[string]string{"core.pager": "more  -X"},
			args:   []string{"a", "b c"},
			stdout: "more -X -R\ndifftool|--no-prompt|--extcmd=icdiff  --is-git-diff|a|b c\n",
		},
		{
			name:   "pager of the environment",
			env:    []string{"PAGER=view"},
			stdout: "view\ndifftool|--no-prompt|--extcmd=icdiff  --is-git-diff\n",
		},
		{
			name:   "an empty PAGER",
			env:    []string{"PAGER="},
			stdout: "less -R\ndifftool|--no-prompt|--extcmd=icdiff  --is-git-diff\n",
		},
		{
			name:   "a name that only starts with less",
			config: map[string]string{"icdiff.pager": "lesser"},
			stdout: "lesser\ndifftool|--no-prompt|--extcmd=icdiff  --is-git-diff\n",
		},
		{
			name:   "the status of the pager",
			config: map[string]string{"icdiff.pager": "fail"},
			stdout: "fail\ndifftool|--no-prompt|--extcmd=icdiff  --is-git-diff\n",
			status: 3,
		},
		{
			name:   "a pager that is not there",
			config: map[string]string{"icdiff.pager": "nothing"},
			stderr: "git-icdiff: nothing: command not found\n",
			status: 127,
		},
		{
			name:   "a pager of spaces",
			config: map[string]string{"icdiff.pager": "  "},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := applettest.Programs{
				"git":    gitFake(tt.config),
				"less":   pagerFake("less", 0),
				"more":   pagerFake("more", 0),
				"lesser": pagerFake("lesser", 0),
				"view":   pagerFake("view", 0),
				"fail":   pagerFake("fail", 3),
			}
			var stdout, stderr strings.Builder
			inv := &applet.Invocation{
				Args:   append([]string{"git-icdiff"}, tt.args...),
				Stdin:  strings.NewReader(""),
				Stdout: &stdout,
				Stderr: &stderr,
				Env:    applet.Environ(tt.env),
				Applet: "git-icdiff",
				Runner: runner,
			}
			res := GitIcdiff.Run(context.Background(), inv)
			if stdout.String() != tt.stdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.stdout)
			}
			if stderr.String() != tt.stderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.stderr)
			}
			if res.Status != tt.status {
				t.Errorf("status = %d, want %d", res.Status, tt.status)
			}
		})
	}
}

// TestGlob checks the patterns of -x against the rules of fnmatch of
// Python, as icdiff 2.0.10 answered them on 2026-12-12 (W133).
func TestGlob(t *testing.T) {
	names := []string{"!", "-", ".dot", "Z", "[x", "a", "a]", "ab", "abc", "b-c", `x\y`, "z", "é"}
	tests := []struct {
		pattern string
		match   []string
	}{
		{"[x", []string{"[x"}},
		{"[!]]", []string{"!", "-", "Z", "a", "z", "é"}},
		{"[]]", nil},
		{"a]", []string{"a]"}},
		{"[a-]", []string{"-", "a"}},
		{"[!-]", []string{"!", "Z", "a", "z", "é"}},
		{"[z-a]*", nil},
		{"?", []string{"!", "-", "Z", "a", "z", "é"}},
		{"??", []string{"[x", "a]", "ab"}},
		{"a*", []string{"a", "a]", "ab", "abc"}},
		{"*c", []string{"abc", "b-c"}},
		{"[[]x", []string{"[x"}},
		{`x\y`, []string{`x\y`}},
		{`[\]`, nil},
		{"[!a-c]*", []string{"!", "-", ".dot", "Z", "[x", `x\y`, "z", "é"}},
		{"[é]", []string{"é"}},
		{"[!!]", []string{"-", "Z", "a", "z", "é"}},
		{"[^a]*", []string{"a", "a]", "ab", "abc"}},
		{"A*", nil},
	}
	for _, tt := range tests {
		toks := parseGlob(tt.pattern)
		var got []string
		for _, n := range names {
			if matchGlob(toks, n) {
				got = append(got, n)
			}
		}
		if strings.Join(got, " ") != strings.Join(tt.match, " ") {
			t.Errorf("%q matches %q, want %q", tt.pattern, got, tt.match)
		}
	}
}
