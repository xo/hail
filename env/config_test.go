package env

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestLoad reads a config.yaml with every key.
func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	data := `prompt: 'hail \w\$ '
prompt2: '... '
env:
  EDITOR: vim
set: [noclobber]
shopt: [globstar, extglob]
aliases:
  ll: ls -l
history:
  file: /tmp/h
  size: 9000
  file_size: 20000
  control: ignoreboth
  ignore: [ls, bg]
editor:
  vi: true
  color: false
  style: dracula
  styles:
    keyword: bold
    string: '#ff0000'
  bindings:
    - '"\C-o": "> out"'
    - set keymap vi-command
    - '"z": end-of-line'
source:
  - a.sh
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := &Config{
		Prompt:          `hail \w\$ `,
		Prompt2:         "... ",
		Env:             map[string]string{"EDITOR": "vim"},
		Set:             []string{"noclobber"},
		Shopt:           []string{"globstar", "extglob"},
		Aliases:         map[string]string{"ll": "ls -l"},
		HistoryFile:     "/tmp/h",
		HistorySize:     "9000",
		HistoryFileSize: "20000",
		HistoryControl:  []string{"ignoreboth"},
		HistoryIgnore:   []string{"ls", "bg"},
		Vi:              true,
		Color:           false,
		Style:           "dracula",
		Styles:          map[string]string{"keyword": "bold", "string": "#ff0000"},
		Bindings:        []string{`"\C-o": "> out"`, "set keymap vi-command", `"z": end-of-line`},
		Source:          []string{"a.sh"},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("Load:\n got %#v\nwant %#v", cfg, want)
	}
}

// TestLoadMissing reads the defaults when the file does not exist.
func TestLoadMissing(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Color || cfg.Prompt != "" || cfg.Vi {
		t.Errorf("Load of a missing file: got %#v", cfg)
	}
}

// TestLoadInvalid reports a file that is not YAML.
func TestLoadInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte("prompt: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("Load of a file that is not YAML: no error")
	}
}

// TestDirFrom checks that DirFrom finds the directory by the rules of
// os.UserConfigDir of Go, under Go and under TinyGo, whose os package
// takes a relative XDG_CONFIG_HOME.
func TestDirFrom(t *testing.T) {
	vars := map[string]string{}
	getenv := func(name string) string { return vars[name] }
	for _, test := range []struct {
		xdg, home, want string
		fails           bool
	}{
		{"", "/home/u", "/home/u/.config/hail", false},
		{"/x/conf", "/home/u", "/x/conf/hail", false},
		{"rel", "/home/u", "", true},
		{"", "", "", true},
	} {
		vars["XDG_CONFIG_HOME"], vars["HOME"] = test.xdg, test.home
		got, err := DirFrom(getenv)
		switch {
		case runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "ios" || runtime.GOOS == "plan9":
			return
		case (err != nil) != test.fails:
			t.Errorf("%q %q: DirFrom gave the error %v", test.xdg, test.home, err)
		case err == nil && got != test.want:
			t.Errorf("%q %q: DirFrom = %q, want %q", test.xdg, test.home, got, test.want)
		}
	}
	if runtime.Compiler == "gc" {
		t.Setenv("XDG_CONFIG_HOME", "/x/conf")
		want, err := os.UserConfigDir()
		if got, err2 := DirFrom(os.Getenv); err != nil || err2 != nil || got != filepath.Join(want, "hail") {
			t.Errorf("DirFrom = %q, %v, want %q from os.UserConfigDir, %v", got, err2, want, err)
		}
	}
}

// TestSection reads the section of an applet.
func TestSection(t *testing.T) {
	data := []byte("prompt: x\nnano:\n  tabsize: 4\n  tabstospaces: true\nempty:\nlist: [a]\n")
	m, err := Section(data, "nano")
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m["tabstospaces"] != true {
		t.Errorf("Section = %#v", m)
	}
	for _, name := range []string{"none", "empty"} {
		if m, err := Section(data, name); m != nil || err != nil {
			t.Errorf("Section(%q) = %#v, %v, want nothing", name, m, err)
		}
	}
	if _, err := Section(data, "list"); err == nil {
		t.Error("a list is not a section, and Section took it")
	}
	if _, err := Section([]byte("nano: [\n"), "nano"); err == nil {
		t.Error("Section took a file that is not YAML")
	}
	// The error does not quote the lines of the file.
	if _, err := Section([]byte("secret value\n  - x\n"), "nano"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("Section of a file that is not YAML: %v", err)
	}
}

// TestLoadNano checks that the shell takes a config.yaml with the section
// of hail nano, which only the applet reads.
func TestLoadNano(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte("prompt: p\nnano:\n  tabsize: 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Prompt != "p" {
		t.Errorf("Load = %#v, %v", cfg, err)
	}
}

// TestPathFrom checks the path of config.yaml.
func TestPathFrom(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x")
	t.Setenv("HOME", "/h")
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := PathFrom(os.Getenv)
	if err != nil || got != filepath.Join(dir, FileName) {
		t.Errorf("PathFrom = %q, %v, want %q", got, err, filepath.Join(dir, FileName))
	}
}

// TestDefaultConfig checks that the default config.yaml sets nothing, and
// that each key of Config is in it, commented out (W143).
func TestDefaultConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, DefaultConfig(), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Load(filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the default file gives %+v, want the defaults %+v", got, want)
	}
	// Each line that starts with "#" and then a key, or two spaces and a
	// key, is a key that is commented out.
	var lines []string
	for line := range strings.Lines(string(DefaultConfig())) {
		if rest, ok := strings.CutPrefix(line, "#"); ok && rest != "" && rest[0] != ' ' && rest[0] != '\n' || strings.HasPrefix(line, "#  ") {
			line = rest
		}
		lines = append(lines, line)
	}
	open := strings.Join(lines, "")
	if err := os.WriteFile(path, []byte(open), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("the default file without its #: %v\n%s", err, open)
	}
	typ := reflect.TypeFor[Config]()
	for i := range typ.NumField() {
		tag := typ.Field(i).Tag.Get("ox")
		_, key, ok := strings.Cut(tag, "key:")
		if !ok {
			t.Fatalf("the field %s has no key", typ.Field(i).Name)
		}
		key, _, _ = strings.Cut(key, ",")
		parent, child, nested := strings.Cut(key, ".")
		var section map[string]any
		var err error
		if nested {
			section, err = Section([]byte(open), parent)
		} else {
			section, err = Section([]byte("root:\n"+indent(open)), "root")
			child = key
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := section[child]; !ok {
			t.Errorf("the default file has no key %s", key)
		}
	}
	nano, err := Section([]byte(open), "nano")
	if err != nil || len(nano) == 0 {
		t.Errorf("the default file has no section nano: %v", err)
	}
}

// indent puts two spaces before each line of s that is not empty.
func indent(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		if strings.TrimSpace(line) != "" {
			b.WriteString("  ")
		}
		b.WriteString(line)
	}
	return b.String()
}

// TestDirFor checks that DirFor follows the rules of the system that it
// names, and not those of the system that runs the test (W143).
func TestDirFor(t *testing.T) {
	vars := map[string]string{"HOME": "/home/user"}
	getenv := func(name string) string { return vars[name] }
	for _, tt := range []struct{ goos, want string }{
		{"linux", "/home/user/.config"},
		{"darwin", "/home/user/Library/Application Support"},
	} {
		got, err := DirFor(tt.goos, getenv)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(tt.want, "hail"); got != want {
			t.Errorf("DirFor(%q) = %q, want %q", tt.goos, got, want)
		}
	}
}
