// Package env holds the configuration file of hail, config.yaml, and the
// directory that holds it, as package env does in usql.
//
// An interactive hail reads config.yaml, unless it runs under the name bash
// or sh, or --norc is given (D19). The file holds settings and not code. A
// function goes in a bash script that the file names under source, and the
// shell runs that script after the settings. ox reads the file, as it reads
// the command line, and fills Config from its keys. D27 holds the keys.
//
// An example:
//
//	prompt: '\u@\h:\w\$ '
//	env:
//	  EDITOR: vim
//	set: [noclobber]
//	shopt: [globstar]
//	aliases:
//	  ll: ls -l
//	history:
//	  file: ~/.local/state/hail/history
//	  size: 10000
//	  control: [ignoreboth]
//	editor:
//	  vi: false
//	  color: true
//	  style: dracula
//	  styles:
//	    keyword: 'bold #ff79c6'
//	  bindings:
//	    - '"\C-o": "> output"'
//	    - 'set completion-ignore-case on'
//	z: true
//	source:
//	  - functions.sh
package env

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xo/ox"
	// The YAML format of ox reads config.yaml, and Section decodes it.
	"github.com/xo/ox/yaml"
)

// FileName is the name of the configuration file.
const FileName = "config.yaml"

// Config is what config.yaml holds. A field that the file does not set
// keeps its zero value, and the shell keeps what it has.
type Config struct {
	// Prompt is PS1, and Prompt2 is PS2.
	Prompt  string `ox:"the primary prompt\\, PS1,key:prompt"`
	Prompt2 string `ox:"the secondary prompt\\, PS2,key:prompt2"`
	// Env holds the variables to set and export.
	Env map[string]string `ox:"the variables to export,key:env"`
	// Set holds the options of set -o to turn on, and Shopt the options of
	// shopt.
	Set   []string `ox:"the options of set -o to turn on,key:set"`
	Shopt []string `ox:"the options of shopt to turn on,key:shopt"`
	// Aliases holds the aliases, by name.
	Aliases map[string]string `ox:"the aliases,key:aliases"`

	// HistoryFile, HistorySize, HistoryFileSize, HistoryControl and
	// HistoryIgnore set HISTFILE, HISTSIZE, HISTFILESIZE, HISTCONTROL and
	// HISTIGNORE. A list is joined with ":".
	HistoryFile     string   `ox:"the history file\\, HISTFILE,key:history.file"`
	HistorySize     string   `ox:"the size of the history\\, HISTSIZE,key:history.size"`
	HistoryFileSize string   `ox:"the size of the history file\\, HISTFILESIZE,key:history.file_size"`
	HistoryControl  []string `ox:"HISTCONTROL,key:history.control"`
	HistoryIgnore   []string `ox:"HISTIGNORE,key:history.ignore"`

	// Vi starts the editor in vi mode, as set -o vi does. Color colors the
	// line as the user types it. Style names the style of transit that
	// gives the colors: a style that hail bundles, by its name, or a style
	// file, by its path. An empty Style is repl.DefaultStyle. Styles gives
	// the style of a kind of word, over Style.
	Vi     bool              `ox:"edit in vi mode,key:editor.vi"`
	Color  bool              `ox:"color the line,key:editor.color,default:true"`
	Style  string            `ox:"the style of the colors\\, a name or the path of a file,key:editor.style"`
	Styles map[string]string `ox:"the styles of the colors,key:editor.styles"`
	// Bindings holds the key bindings, as the lines of an inputrc file.
	// They apply after the inputrc file of the user, in order, as though
	// they were one more inputrc file (D14). A line that sets the keymap
	// holds for the lines after it.
	Bindings []string `ox:"the key bindings\\, as lines of an inputrc file,key:editor.bindings"`

	// Z turns on the builtin z, which jumps to a directory that the user
	// goes to often, as z.sh of github.com/rupa/z does (D51). The shell
	// then sets the completion of z, and records the working directory
	// before each prompt, as the hook of z.sh does. This happens after the
	// settings and before the scripts of Source.
	Z bool `ox:"turn on z\\, which jumps to a directory that the user goes to often,key:z"`

	// Source holds the bash scripts that the shell runs after the settings,
	// in order. A relative path is relative to the directory of the file.
	Source []string `ox:"the scripts to run,key:source"`
}

// Dir returns the directory of config.yaml: hail under the configuration
// directory of the user, as os.UserConfigDir finds it (D19).
func Dir() (string, error) {
	return DirFrom(os.Getenv)
}

// DirFrom returns the directory of config.yaml, with the variables of the
// environment that getenv gives. It follows the rules of
// os.UserConfigDir, so that an applet finds the file of the shell from
// the environment of its invocation (D58).
func DirFrom(getenv func(string) string) (string, error) {
	return DirFor(runtime.GOOS, getenv)
}

// DirFor returns the directory of config.yaml as DirFrom does, by the rules
// of the system goos. The shell of a web page looks like Linux on every
// system, so it gives "linux" (W143).
func DirFor(goos string, getenv func(string) string) (string, error) {
	dir, err := userConfigDir(goos, getenv)
	if err != nil {
		return "", fmt.Errorf("finding the configuration directory: %w", err)
	}
	return filepath.Join(dir, "hail"), nil
}

// PathFrom returns the path of config.yaml, in the directory of DirFrom.
func PathFrom(getenv func(string) string) (string, error) {
	dir, err := DirFrom(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// userConfigDir is os.UserConfigDir on the system goos, with the
// environment of getenv.
func userConfigDir(goos string, getenv func(string) string) (string, error) {
	var dir string
	switch goos {
	case "windows":
		if dir = getenv("AppData"); dir == "" {
			return "", errors.New("%AppData% is not defined")
		}
	case "darwin", "ios":
		if dir = getenv("HOME"); dir == "" {
			return "", errors.New("$HOME is not defined")
		}
		dir += "/Library/Application Support"
	case "plan9":
		if dir = getenv("home"); dir == "" {
			return "", errors.New("$home is not defined")
		}
		dir += "/lib"
	default:
		dir = getenv("XDG_CONFIG_HOME")
		switch {
		case dir == "":
			if dir = getenv("HOME"); dir == "" {
				return "", errors.New("neither $XDG_CONFIG_HOME nor $HOME are defined")
			}
			dir += "/.config"
		case !filepath.IsAbs(dir):
			return "", errors.New("path in $XDG_CONFIG_HOME is relative")
		}
	}
	return dir, nil
}

// Section decodes data, the bytes of a config.yaml, as Load does, and
// returns the keys of the section name. A file without the section gives
// nil and no error. An applet reads its own section through this, such as
// the section nano of hail nano (D58).
func Section(data []byte, name string) (map[string]any, error) {
	cfg, err := yaml.Decode(data)
	if err != nil {
		// The error of the decoder quotes the lines of the file after its
		// first line. An applet can run with more rights than the user who
		// chose the file, so the error keeps only its first line.
		first, _, _ := strings.Cut(err.Error(), "\n")
		return nil, fmt.Errorf("%w: %s", errNotYAML, first)
	}
	v, ok, err := cfg.Lookup(name)
	switch {
	case err != nil:
		return nil, err
	case !ok || v == nil:
		return nil, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, errNotSection)
	}
	return m, nil
}

// errNotSection is the error of a key that holds a value where a section
// is expected.
var errNotSection = errors.New("not a section of keys")

// errNotYAML is the error of a file that is not valid YAML.
var errNotYAML = errors.New("not valid YAML")

// Load reads the configuration file at path through ox. A file that does
// not exist gives the defaults and no error.
func Load(path string) (*Config, error) {
	return LoadFS(nil, path)
}

// LoadFS reads the configuration file at path in fsys through ox, as Load
// does. fsys names the file at path without its leading "/". A nil fsys
// reads the file system of the OS. A page that runs hail gives its own
// file system (W143).
func LoadFS(fsys fs.FS, path string) (*Config, error) {
	var cfg Config
	opts := []ox.Option{
		ox.Usage("hail", "the configuration of hail"),
		ox.Args(),
		ox.ConfigFiles(path),
		ox.From(&cfg),
		ox.Exec(func() error { return nil }),
	}
	if fsys != nil {
		opts = append(opts, ox.ConfigFS(fsys))
	}
	err := ox.RunError(context.Background(), opts...)
	if err != nil {
		return &cfg, fmt.Errorf("reading %s: %w", path, err)
	}
	return &cfg, nil
}
