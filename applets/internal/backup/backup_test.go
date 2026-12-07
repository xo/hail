package backup

import (
	"bytes"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

func TestName(t *testing.T) {
	mem := vfs.NewMem()
	for _, name := range []string{"d", "d/f", "d/f.~1~", "d/f.~3~", "d/f.~07~", "d/f.~x~", "d/g", "d/g~"} {
		var err error
		if name == "d" {
			err = mem.Mkdir(name, 0o755)
		} else {
			var f vfs.File
			if f, err = mem.OpenFile(name, vfs.O_CREATE|vfs.O_WRONLY, 0o644); err == nil {
				err = f.Close()
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		mode Mode
		want string
	}{
		{"d/f", None, ""},
		{"d/f", Simple, "d/f.bak"},
		{"d/f", Numbered, "d/f.~4~"},
		{"d/f", Existing, "d/f.~4~"},
		{"d/g", Existing, "d/g.bak"},
		{"d/g", Numbered, "d/g.~1~"},
	}
	for _, test := range tests {
		got, err := Name(mem, test.name, test.mode, ".bak")
		if err != nil || got != test.want {
			t.Errorf("Name(%q, %d) = %q, %v, want %q", test.name, test.mode, got, err, test.want)
		}
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		o      Options
		env    []string
		mode   Mode
		suffix string
		bad    bool
	}{
		{Options{}, nil, None, "~", false},
		{Options{Backup: true}, nil, Existing, "~", false},
		{Options{Backup: true, Control: "t", ControlSet: true}, nil, Numbered, "~", false},
		{Options{Backup: true, Control: "sim", ControlSet: true}, nil, Simple, "~", false},
		{Options{Backup: true, Control: "n", ControlSet: true}, nil, None, "~", true},
		{Options{Backup: true}, []string{"VERSION_CONTROL=never"}, Simple, "~", false},
		{Options{Backup: true}, []string{"VERSION_CONTROL=foo"}, None, "~", true},
		{Options{}, []string{"VERSION_CONTROL=foo"}, None, "~", false},
		{Options{Suffix: ".x", SuffixSet: true}, nil, Existing, ".x", false},
		{Options{Suffix: "a/b", SuffixSet: true}, nil, Existing, "~", false},
		{Options{Backup: true}, []string{"SIMPLE_BACKUP_SUFFIX=.s"}, Existing, ".s", false},
	}
	for i, test := range tests {
		var stderr bytes.Buffer
		inv := &applet.Invocation{Args: []string{"ln"}, Stderr: &stderr, Env: applet.Environ(test.env), Applet: "ln"}
		mode, suffix, err := Parse(inv, test.o)
		if (err != nil) != test.bad || err == nil && (mode != test.mode || suffix != test.suffix) {
			t.Errorf("%d: Parse = %d, %q, %v", i, mode, suffix, err)
		}
	}
}
