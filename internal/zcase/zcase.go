// Package zcase reads the cases of the builtin z and the answers of z.sh to
// them (D51). internal/cmd/golden records the answers of z.sh under bash, and
// a test of the package interp compares the builtin with them.
//
// Each case runs in a new folder, which the cases and the answers name /w.
// $W holds the real path of that folder, and $HOME is $W/home. The run
// prepares the shell in this order:
//
//  1. It makes the directories of Dirs and the links of Links, and writes
//     Data to $HOME/.z.
//  2. It changes to $W, exports HOME, turns on expand_aliases, and runs
//     Setup.
//  3. It sources z.sh under bash and makes z an alias of _z, without the
//     2>&1 of the alias of z.sh. Under hail it turns on the builtin z.
//  4. It runs Script.
//
// The time is Now for date +%s of z.sh, and for the builtin.
package zcase

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// The pinned z.sh: the commit of github.com/rupa/z, and the SHA-256 sum of
// z.sh at that commit.
const (
	Commit = "d37a763a6a30e1b32766fecc3b8ffd6127f8a0fd"
	SHA256 = "a74bc5976b7dd1adc9efdda3b2b79eaff2bef7d227cf3139959f8df2b89beb72"
)

// Now is the time of every case, in seconds since 1970.
const Now = 1700000000

// Folder is the name of the folder of a case in the cases and the answers.
const Folder = "/w"

// Case is one case.
type Case struct {
	// Name names the case.
	Name string `yaml:"name"`
	// Dirs are the directories to make, relative to the folder.
	Dirs []string `yaml:"dirs,omitempty"`
	// Links are the symbolic links to make, by their path relative to the
	// folder, with the text of each link.
	Links map[string]string `yaml:"links,omitempty"`
	// Data is the text of $HOME/.z. Nil makes no file.
	Data *string `yaml:"data,omitempty"`
	// Setup runs before z.sh, and Script after it.
	Setup  string `yaml:"setup,omitempty"`
	Script string `yaml:"script"`
	// File is the data file that the answer holds, relative to the
	// folder. Empty is home/.z.
	File string `yaml:"file,omitempty"`
}

// Answer is the answer of z.sh to a case.
type Answer struct {
	// Name names the case.
	Name string `yaml:"name"`
	// Stdout and Stderr are the output of the run.
	Stdout string `yaml:"stdout"`
	Stderr string `yaml:"stderr"`
	// Status is the status of the run.
	Status int `yaml:"status"`
	// Data holds the lines of the data file after the run, sorted, because
	// awk writes them in an order of its own. Nil means that there is no
	// file, or that it is a directory.
	Data []string `yaml:"data"`
}

// ReadCases reads the cases of the file name.
func ReadCases(name string) ([]Case, error) {
	var cases []Case
	if err := read(name, &cases); err != nil {
		return nil, err
	}
	return cases, nil
}

// ReadAnswers reads the answers of the file name.
func ReadAnswers(name string) ([]Answer, error) {
	var answers []Answer
	if err := read(name, &answers); err != nil {
		return nil, err
	}
	return answers, nil
}

// read decodes the YAML file name into v.
func read(name string, v any) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("reading the cases: %w", err)
	}
	if err := yaml.Unmarshal(data, v); err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	return nil
}

// Prepare makes the files of c in the folder dir: the directories, the
// links, the home folder and the data file.
func (c Case) Prepare(dir string) error {
	dirs := append([]string{"home"}, c.Dirs...)
	for _, d := range dirs {
		if err := os.MkdirAll(dir+"/"+d, 0o755); err != nil {
			return fmt.Errorf("making a directory: %w", err)
		}
	}
	for _, name := range sortedKeys(c.Links) {
		if err := os.Symlink(ToReal(c.Links[name], dir), dir+"/"+name); err != nil {
			return fmt.Errorf("making a link: %w", err)
		}
	}
	if c.Data != nil {
		if err := os.WriteFile(dir+"/home/.z", []byte(ToReal(*c.Data, dir)), 0o644); err != nil {
			return fmt.Errorf("writing the data file: %w", err)
		}
	}
	return nil
}

// Prelude returns the code that runs before Setup.
func Prelude() string {
	return "cd \"$W\" || exit\nexport HOME=\"$W/home\"\nshopt -s expand_aliases\n"
}

// Env returns the environment of a run in the folder dir. _Z_DATA names the
// default of z.sh, because the builtin z has another one (D116).
func Env(dir string) []string {
	return []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LC_ALL=C", "W=" + dir, "HOME=" + dir + "/home", "_Z_DATA=" + dir + "/home/.z"}
}

// Result reads the answer of the run of c in the folder dir, with its
// output and its status, and names the folder /w in it.
func (c Case) Result(dir, stdout, stderr string, status int) (Answer, error) {
	a := Answer{
		Name:   c.Name,
		Stdout: FromReal(stdout, dir),
		Stderr: FromReal(stderr, dir),
		Status: status,
	}
	file := c.File
	if file == "" {
		file = "home/.z"
	}
	if info, err := os.Stat(dir + "/" + file); err == nil && info.IsDir() {
		// A data file that is a directory holds no lines.
		return a, nil
	}
	data, err := os.ReadFile(dir + "/" + file)
	switch {
	case os.IsNotExist(err):
		return a, nil
	case err != nil:
		return a, fmt.Errorf("reading the data file: %w", err)
	}
	a.Data = []string{}
	if len(data) > 0 {
		a.Data = strings.Split(strings.TrimSuffix(FromReal(string(data), dir), "\n"), "\n")
	}
	slices.Sort(a.Data)
	return a, nil
}

// ToReal replaces /w in text with the folder dir.
func ToReal(text, dir string) string {
	return strings.ReplaceAll(text, Folder, dir)
}

// FromReal replaces the folder dir in text with /w.
func FromReal(text, dir string) string {
	return strings.ReplaceAll(text, dir, Folder)
}

// sortedKeys returns the keys of m, sorted.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
