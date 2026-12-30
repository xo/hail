package moreutils_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestOptions checks the options in the style of Getopt::Long.
func TestOptions(t *testing.T) {
	for _, tt := range []struct {
		args     string
		operands string
		set      string
		errOut   string
	}{
		{"a -v b", "a b", "v", ""},
		{"-verbose --verb --V", "", "v v v", ""},
		{"--suffix x a --suf=y -s z", "a", "x y z", ""},
		{"-- -v", "-v", "", ""},
		{"- -v", "-", "v", ""},
		{"--suffix - a", "a", "-", ""},
		{"--suffix -v", "", "v", "Option suffix requires an argument\n"},
		{"--verbose=1 a", "a", "", "Option verbose does not take an argument\n"},
		{"--foo -x", "", "", "Unknown option: foo\nUnknown option: x\n"},
	} {
		var set []string
		var errOut strings.Builder
		inv := &applet.Invocation{Args: append([]string{"x"}, strings.Fields(tt.args)...), Stderr: &errOut}
		operands, ok := moreutils.Options(inv, []moreutils.Option{
			{Names: []string{"verbose", "v"}, Set: func(string) { set = append(set, "v") }},
			{Names: []string{"suffix"}, Value: true, Set: func(v string) { set = append(set, v) }},
		})
		if got := strings.Join(operands, " "); got != tt.operands || strings.Join(set, " ") != tt.set || errOut.String() != tt.errOut || ok != (tt.errOut == "") {
			t.Errorf("%s: operands %q, options %q, %q, %v", tt.args, got, set, errOut.String(), ok)
		}
	}
}

// TestShown checks that no control character of a name reaches a terminal.
func TestShown(t *testing.T) {
	var out strings.Builder
	inv := &applet.Invocation{Stdout: &out, Stderr: &strings.Builder{}}
	inv.Host.Terms = applettest.NewTerms(applet.WinSize{}, &out)
	const name = "a b\x1b[31m\u00e9\u009b\x9b\n\x7f"
	if got, want := moreutils.Shown(inv, 1, name), "a b\\033[31m\u00e9\\302\\233\\233\\012\\177"; got != want {
		t.Errorf("on a terminal: %q, want %q", got, want)
	}
	if got := moreutils.Shown(inv, 2, name); got != name {
		t.Errorf("in a pipe: %q", got)
	}
}

// TestEditor checks which editor runs.
func TestEditor(t *testing.T) {
	for _, tt := range []struct {
		env     []string
		editors string
		want    string
	}{
		{nil, "vi nano", "vi f"},
		{nil, "nano", "nano f"},
		{nil, "", ""},
		{[]string{"EDITOR=ed -x"}, "vi nano ed", "ed -x f"},
		{[]string{"EDITOR=ed", "VISUAL=vis"}, "vi nano ed vis", "vis f"},
		{[]string{"EDITOR=ed", "VISUAL= "}, "vi nano ed vis", "ed f"},
		{[]string{"EDITOR=", "VISUAL="}, "vi nano", "vi f"},
		{[]string{"EDITOR=gone"}, "vi nano", ""},
	} {
		got := ""
		editors := make(applettest.Programs)
		for _, e := range strings.Fields(tt.editors) {
			editors[e] = &applet.Command{Name: e, Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
				got = strings.Join(inv.Args, " ")
				return applet.Exit(0)
			}}
		}
		var errOut strings.Builder
		inv := moretest.Tree(t)
		inv.Args, inv.Applet, inv.Env, inv.Stderr, inv.Runner = []string{"vidir"}, "vidir", tt.env, &errOut, editors
		if ok := moreutils.Edit(context.Background(), inv, "f"); got != tt.want || ok != (tt.want != "") || ok != (errOut.Len() == 0) {
			t.Errorf("%q with %q: ran %q, %v, %q, want %q", tt.env, tt.editors, got, ok, errOut.String(), tt.want)
		}
	}
}

// TestOwnNano checks that a copy of hail starts the nano of hail where PATH
// has none.
func TestOwnNano(t *testing.T) {
	for _, env := range [][]string{nil, {"EDITOR=nano"}} {
		got := ""
		var errOut strings.Builder
		inv := moretest.Tree(t, applettest.File{Path: "hail", Mode: "755"})
		inv.Args, inv.Applet, inv.Env, inv.Stderr = []string{"vidir"}, "vidir", env, &errOut
		inv.Self = []string{"/w/hail", "--applet=vidir"}
		inv.Runner = applettest.Programs{"hail": &applet.Command{Name: "hail", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
			got = strings.Join(inv.Args, " ")
			return applet.Exit(0)
		}}}
		if ok := moreutils.Edit(context.Background(), inv, "f"); !ok || got != "/w/hail --applet=nano f" || errOut.String() != "" {
			t.Errorf("%q: ran %q, %v, %q", env, got, ok, errOut.String())
		}
	}
}

// TestTempFile checks the folder of a temporary file, and that no name comes
// twice.
func TestTempFile(t *testing.T) {
	inv := moretest.Tree(t)
	var names []string
	for range 20 {
		name, f, _, err := moreutils.TempFile(inv, "a", ".b")
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if !strings.HasPrefix(name, "/w/tmp/a") || !strings.HasSuffix(name, ".b") || slices.Contains(names, name) {
			t.Errorf("the name is %q", name)
		}
		names = append(names, name)
	}
	inv.Env = applet.Environ{"TMPDIR=/w/nosuch"}
	if name, _, _, err := moreutils.TempFile(inv, "a", ""); err == nil || name != "" {
		t.Errorf("a file system without /tmp gives %q", name)
	}
}
