package env

import (
	"os"
	"path/filepath"
	"reflect"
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
