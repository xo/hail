package nano

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// configFiles returns a tree with the file f and a config.yaml that holds
// data, under the directory home/.config/hail as HOME=/w/home finds it.
func configFiles(data string) []applettest.File {
	return []applettest.File{
		{Path: "f", Data: "\tx\n"},
		{Path: "home", Dir: true},
		{Path: "home/.config", Dir: true},
		{Path: "home/.config/hail", Dir: true},
		{Path: "home/.config/hail/config.yaml", Data: data},
	}
}

// TestConfig checks that the editor reads the section nano of config.yaml,
// and that the command line wins over it.
func TestConfig(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("config.yaml is under another directory on this system")
	}
	data := "prompt: x\nnano:\n  tabsize: 4\n  tabstospaces: true\n  nohelp: true\n  other: 1\n"
	c := config{env: []string{"HOME=/w/home"}}
	r := startWith(t, []string{"f"}, configFiles(data), c)
	r.wantRow(1, "    x")
	r.wantRow(8, "")
	r.keys("\t", "\x0f", "\r")
	r.wantFile("f", "    \tx\n")

	r = startWith(t, []string{"-T", "2", "f"}, configFiles(data), c)
	r.wantRow(1, "  x")
	r.keys("\t", "\x0f", "\r")
	r.wantFile("f", "  \tx\n")

	r = startWith(t, []string{"f"}, configFiles("nano:\n  tabstospaces: false\n"), c)
	r.keys("\t", "\x0f", "\r")
	r.wantFile("f", "\t\tx\n")

	// -R reads no file that the user did not name.
	r = startWith(t, []string{"-R", "f"}, configFiles(data), c)
	r.wantRow(1, "        x")

	// XDG_CONFIG_HOME comes before HOME.
	files := append(configFiles("nano:\n  tabsize: 4\n"), applettest.File{Path: "xdg", Dir: true},
		applettest.File{Path: "xdg/hail", Dir: true}, applettest.File{Path: "xdg/hail/config.yaml", Data: "nano:\n  tabsize: 3\n"})
	r = startWith(t, []string{"f"}, files, config{env: []string{"HOME=/w/home", "XDG_CONFIG_HOME=/w/xdg"}})
	r.wantRow(1, "   x")
}

// TestConfigBad checks a config.yaml that is not YAML, a section that is
// not a map, and values that are not valid: the editor reports each, and
// starts without it.
func TestConfigBad(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("config.yaml is under another directory on this system")
	}
	for _, test := range []struct {
		data, want string
	}{
		{"nano: [\n", "reading /w/home/.config/hail/config.yaml"},
		{"nano: 3\n", "not a section of keys"},
		{"nano:\n  tabsize: 0\n  nohelp: yes please\n", "the tab size is not a number from 1 to 256"},
		{"nano:\n  tabsize: 0\n  nohelp: yes please\n", "nano.nohelp: the value is not true or false"},
	} {
		var out strings.Builder
		mem := vfs.NewMem()
		if err := mem.Mkdir("w", 0o777); err != nil {
			t.Fatal(err)
		}
		if err := applettest.MakeTree(mem, "w", configFiles(test.data), 0o022); err != nil {
			t.Fatal(err)
		}
		inv := &applet.Invocation{
			Args: []string{"nano", "f"}, Stderr: &out, FS: applettest.System(mem), Dir: applettest.Dir,
			Env: applet.Environ([]string{"HOME=/w/home"}), Host: applet.SystemHost(), Applet: "nano",
		}
		o, _, ok := parseAll(inv)
		if !ok || o.tab != 8 || o.noHelp {
			t.Errorf("%q: options %+v, %v", test.data, o, ok)
		}
		if !strings.Contains(out.String(), test.want) {
			t.Errorf("%q: the editor said %q, want %q", test.data, out.String(), test.want)
		}
	}
}

// TestConfigNoHome checks that the editor starts when the environment
// names no directory for config.yaml, and that --help reads no file.
func TestConfigNoHome(t *testing.T) {
	var out strings.Builder
	inv := &applet.Invocation{
		Args: []string{"nano", "f"}, Stderr: &out, FS: applettest.System(vfs.NewMem()), Dir: "/",
		Host: applet.SystemHost(), Applet: "nano",
	}
	if o, _, ok := parseAll(inv); !ok || o.tab != 8 || out.Len() != 0 {
		t.Errorf("options %+v, %v, %q", o, ok, out.String())
	}
	inv.Args = []string{"nano", "--help"}
	inv.Stdout = &out
	inv.Env = applet.Environ([]string{"HOME=/nothing"})
	if res := Nano.Run(context.Background(), inv); res.Status != 0 {
		t.Errorf("--help: %+v", res)
	}
}
