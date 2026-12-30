// Package applettest runs the cases of an applet and compares its answers
// with the answers of the reference (D51, W87).
//
// The cases of the applet NAME are in testdata/applets/NAME.yaml at the root
// of the repository. hail writes them, so they are under the MIT license.
// The answers of the reference are in testdata/applets/golden/NAME.yaml.
// internal/cmd/appletgolden records them on Linux from the reference at its
// pinned release, as internal/cmd/golden records the answers of bash (D25).
// Every system then runs every case without the reference.
//
// A test of an applet calls [Golden]:
//
//	func TestGolden(t *testing.T) {
//		applettest.Golden(t, cat.Cat)
//	}
//
// Each case runs in a file system in memory, under Go and under TinyGo, with
// the working directory /w.
package applettest

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// Dir is the working directory of each case, in memory and in the answers.
// The recorder writes this path in place of the folder where the reference
// ran.
const Dir = "/w"

// Cases is the content of testdata/applets/NAME.yaml.
type Cases struct {
	// Cases holds the cases, each with a name that is unique in the file.
	Cases []Case `yaml:"cases"`
}

// Case is one run of an applet.
type Case struct {
	// Name names the case.
	Name string `yaml:"name"`
	// Args holds the arguments. Args[0] is the name of the applet, as a
	// program gets it in argv[0].
	Args []string `yaml:"args"`
	// Stdin is the standard input. Without it the standard input is empty.
	Stdin string `yaml:"stdin,omitempty"`
	// Stdin64 is the standard input in base64, for bytes that YAML cannot
	// hold, such as a gzip file. ReadCases decodes it into Stdin.
	Stdin64 string `yaml:"stdin64,omitempty"`
	// Env holds more variables of the environment, as NAME=value. The
	// environment always holds LC_ALL=C, unless Env sets LC_ALL, and the
	// PATH of the system for the reference. A case gives the locale and
	// the time zone here: LC_ALL= with LANG=C.UTF-8 for a UTF-8 locale,
	// and TZ for the zone. A case that prints a time sets TZ, because the
	// recorder runs in the zone of its host and the harness in UTC.
	Env []string `yaml:"env,omitempty"`
	// Terminal puts descriptors on a terminal. Without it the standard
	// input, output and error are pipes.
	Terminal *Terminal `yaml:"terminal,omitempty"`
	// Dir is the working directory of the run, relative to /w, such as
	// "sub". The default is /w. The tree still starts at /w.
	Dir string `yaml:"dir,omitempty"`
	// Root runs the case in memory as the user 0, and records it only as
	// root, for a file that only root can make, such as one with
	// capabilities. A user namespace is enough: unshare -r.
	Root bool `yaml:"root,omitempty"`
	// Umask is the umask, in octal. The default is 022.
	Umask string `yaml:"umask,omitempty"`
	// Files is the tree of files under the working directory before the
	// run.
	Files []File `yaml:"files,omitempty"`
	// NoTree leaves the tree after the run out of the answer. It is for a
	// program that only reads, and whose files are large, so that not every
	// answer holds them again.
	NoTree bool `yaml:"notree,omitempty"`
	// Skip says why the case does not run in memory, such as a case that
	// needs a terminal. The recorder still records it.
	Skip string `yaml:"skip,omitempty"`
	// SkipReal says why the case does not run on a real folder through a
	// standalone binary or a link to hail (W87, W107), such as a case
	// whose answer in memory comes from a fake host. Skip also skips
	// those runs. The recorder still records the case.
	SkipReal string `yaml:"skipreal,omitempty"`
	// SkipOS says why the case does not run in memory on a system, by the
	// name that runtime.GOOS gives it, such as {windows: "reason"}. It is
	// for an answer that a part of that system decides, such as an error
	// number that the system gives two names. The recorder still records
	// the case.
	SkipOS map[string]string `yaml:"skipos,omitempty"`
	// SkipRealOS says why the case does not run on a real folder of a
	// system, by the name that runtime.GOOS gives it, as SkipReal does for
	// every system. It is for an answer that the file system of that
	// system decides, such as the modes of Unix that Windows does not
	// keep. The case still runs in memory there.
	SkipRealOS map[string]string `yaml:"skiprealos,omitempty"`
	// SkipRealArch says why the case does not run through a program that is
	// built for a processor, by the name that runtime.GOARCH gives it. It is
	// for an answer in the layout of the C library of that processor.
	SkipRealArch map[string]string `yaml:"skiprealarch,omitempty"`
}

// File is one file of a tree, with a path relative to the working
// directory. It is a directory when Dir is true, a symbolic link when Link
// is not "", and a regular file with Data otherwise.
type File struct {
	Path string `yaml:"path"`
	Data string `yaml:"data,omitempty"`
	// Data64 is the data in base64, for bytes that YAML cannot hold. The
	// readers decode it into Data, and the recorder writes it in place of
	// Data where Data does not pass through YAML unchanged.
	Data64 string `yaml:"data64,omitempty"`
	Dir    bool   `yaml:"dir,omitempty"`
	Link   string `yaml:"link,omitempty"`
	// Mode holds the permission bits in octal, such as "644". The default
	// is 644 for a file and 755 for a directory, less the umask.
	Mode string `yaml:"mode,omitempty"`
	// Mtime is the time of the last change of the file before the run, as
	// time.RFC3339Nano writes it. The access time gets the same value. The
	// default is the time when the run makes the tree. A symbolic link
	// takes no Mtime, and an answer holds none.
	Mtime string `yaml:"mtime,omitempty"`
	// Xattrs holds the extended attributes of the file. An answer holds
	// those of the namespace user, the ACLs and the capabilities only,
	// because a system can add others.
	Xattrs []Xattr `yaml:"xattrs,omitempty"`
}

// Xattr is one extended attribute of a [File].
type Xattr struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value,omitempty"`
	// Value64 is the value in base64, as Data64 of a [File] is the data.
	Value64 string `yaml:"value64,omitempty"`
}

// Goldens is the content of testdata/applets/golden/NAME.yaml.
type Goldens struct {
	// Reference is the first line of the version of the reference that
	// gave the answers, such as "cat (GNU coreutils) 9.13".
	Reference string `yaml:"reference"`
	// Cases holds the answers, by the name of each case.
	Cases []Answer `yaml:"cases"`
}

// Answer is what one run of a case gave.
type Answer struct {
	Name   string `yaml:"name"`
	Stdout string `yaml:"stdout"`
	// Stdout64 is the standard output in base64, which the recorder writes
	// in place of Stdout where Stdout does not pass through YAML unchanged.
	// ReadGoldens decodes it into Stdout.
	Stdout64 string `yaml:"stdout64,omitempty"`
	Stderr   string `yaml:"stderr"`
	// Stderr64 is the standard error in base64, which the recorder writes
	// in place of Stderr where Stderr is not valid UTF-8. ReadGoldens
	// decodes it into Stderr.
	Stderr64 string `yaml:"stderr64,omitempty"`
	// Status is the exit status, or 128 plus the signal.
	Status int `yaml:"status"`
	// Signal is the number of the signal that ended the run, or 0.
	Signal int `yaml:"signal,omitempty"`
	// Files is the tree under the working directory after the run, with
	// the mode of each file, when the case had a tree or made one, and has
	// no NoTree.
	Files []File `yaml:"files,omitempty"`
}

// root returns the root of the repository, from the folder of a test.
func root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "applets", "manifest.yaml")); err == nil {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no root of hail above %s", dir)
		}
		dir = parent
	}
}

// CasesPath returns the path of the cases of the applet name.
func CasesPath(root, name string) string {
	return filepath.Join(root, "testdata", "applets", name+".yaml")
}

// GoldenPath returns the path of the answers of the applet name.
func GoldenPath(root, name string) string {
	return filepath.Join(root, "testdata", "applets", "golden", name+".yaml")
}

// ReadCases reads the cases of the applet name under the root of the
// repository root.
func ReadCases(root, name string) (*Cases, error) {
	var c Cases
	if err := readYAML(CasesPath(root, name), &c); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, k := range c.Cases {
		switch {
		case k.Name == "":
			return nil, fmt.Errorf("%s: a case has no name", name)
		case seen[k.Name]:
			return nil, fmt.Errorf("%s: two cases are named %q", name, k.Name)
		case len(k.Args) == 0:
			return nil, fmt.Errorf("%s: case %q has no arguments", name, k.Name)
		}
		seen[k.Name] = true
	}
	for i := range c.Cases {
		if t := c.Cases[i].Terminal; t != nil {
			if err := t.check(&c.Cases[i]); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	if err := c.decode(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &c, nil
}

// ReadGoldens reads the answers of the applet name under the root of the
// repository root.
func ReadGoldens(root, name string) (*Goldens, error) {
	var g Goldens
	if err := readYAML(GoldenPath(root, name), &g); err != nil {
		return nil, err
	}
	if err := g.decode(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &g, nil
}

// readYAML reads the YAML file p into v, and refuses a field that v does not
// have.
func readYAML(p string, v any) error {
	buf, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if err := yaml.UnmarshalWithOptions(buf, v, yaml.Strict()); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	return nil
}

// Environ returns the environment of the case c, without PATH.
func (c *Case) Environ() []string {
	env := []string{}
	set := false
	for _, e := range c.Env {
		if strings.HasPrefix(e, "LC_ALL=") {
			set = true
		}
	}
	if !set {
		env = append(env, "LC_ALL=C")
	}
	return append(env, c.Env...)
}

// WorkDir returns the working directory of the case c, an absolute path in
// memory.
func (c *Case) WorkDir() string {
	return path.Join(Dir, c.Dir)
}

// UmaskMode returns the umask of the case c.
func (c *Case) UmaskMode() (fs.FileMode, error) {
	if c.Umask == "" {
		return 0o022, nil
	}
	var m uint32
	if _, err := fmt.Sscanf(c.Umask, "%o", &m); err != nil {
		return 0, fmt.Errorf("case %q: umask %q: %w", c.Name, c.Umask, err)
	}
	return fs.FileMode(m), nil
}

// FileMode returns the mode of the file f, less the umask umask when f
// gives none. The mode holds the permission bits, and the set-user-ID,
// set-group-ID and sticky bits as [fs.ModeSetuid], [fs.ModeSetgid] and
// [fs.ModeSticky].
func (f *File) FileMode(umask fs.FileMode) (fs.FileMode, error) {
	if f.Mode == "" {
		if f.Dir {
			return 0o755 &^ umask, nil
		}
		return 0o644 &^ umask, nil
	}
	m, err := ParseMode(f.Mode)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", f.Path, err)
	}
	return m, nil
}

// ParseMode reads the mode s in octal, as chmod(2) takes it, such as "644"
// or "1777". The bits 4000, 2000 and 1000 become [fs.ModeSetuid],
// [fs.ModeSetgid] and [fs.ModeSticky]. [ModeText] writes the mode back.
func ParseMode(s string) (fs.FileMode, error) {
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		return 0, fmt.Errorf("mode %q is not a mode in octal from 0 to 7777", s)
	}
	m := fs.FileMode(n) & fs.ModePerm
	if n&0o4000 != 0 {
		m |= fs.ModeSetuid
	}
	if n&0o2000 != 0 {
		m |= fs.ModeSetgid
	}
	if n&0o1000 != 0 {
		m |= fs.ModeSticky
	}
	return m, nil
}

// ModeText returns the permission bits and the set-user-ID, set-group-ID
// and sticky bits of the mode m in octal, as [ParseMode] reads them.
func ModeText(m fs.FileMode) string {
	n := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		n |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		n |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		n |= 0o1000
	}
	return strconv.FormatUint(uint64(n), 8)
}

// tinygo reports whether the test runs under TinyGo.
func tinygo() bool {
	return runtime.Compiler == "tinygo"
}
