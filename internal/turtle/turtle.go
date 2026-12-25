// Package turtle runs the programs of hail on the inputs of the tests of
// charmbracelet/turtle, and compares the answers with those of turtle and
// of GNU.
//
// The tests of turtle are Go code, and they are not part of hail. A person
// fetches them with contrib/fetch-turtle.sh. "appletgolden -turtle" then
// runs them in a container, records the input of each run and the answer of
// turtle, and runs the reference program on the same input. It writes one
// file for each program, which [Read] reads. The files stay outside the
// repository, as D42 asks for the other suites.
//
// The reference decides for hail (D51). testdata/known.yaml holds each case
// where hail differs from the reference, with the reason, so that the test
// of this package fails only on a new difference.
package turtle

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet/applettest"
)

// Commit is the commit of turtle whose tests give the cases.
// contrib/fetch-turtle.sh fetches it.
const Commit = "7b136b37f2f927c0d5672fb4590e66d07b901e74"

// Stamp is the file that contrib/fetch-turtle.sh writes into its folder,
// with the commit.
const Stamp = "HAIL-COMMIT"

// DefaultDir is the folder of the source that contrib/fetch-turtle.sh
// fetches, and DefaultCases the folder where appletgolden writes the cases.
const (
	DefaultDir   = "/var/tmp/hail-suites/turtle"
	DefaultCases = "/var/tmp/hail-suites/turtle-cases"
)

// defaultTime is the time of a file for which a test of turtle gives none.
// A fixed time gives the same answer from each run of ls -l or stat.
const defaultTime = "2001-02-03T04:05:06Z"

// Text is a string of any bytes. JSON holds it as a string where that keeps
// every byte, and as an object with the base64 of the bytes otherwise.
type Text string

type text64 struct {
	Base64 string `json:"b64"`
}

// MarshalJSON implements [json.Marshaler].
func (t Text) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(t)) {
		return json.Marshal(string(t))
	}
	return json.Marshal(text64{base64.StdEncoding.EncodeToString([]byte(t))})
}

// UnmarshalJSON implements [json.Unmarshaler].
func (t *Text) UnmarshalJSON(buf []byte) error {
	if len(buf) == 0 || buf[0] != '{' {
		return json.Unmarshal(buf, (*string)(t))
	}
	var v text64
	if err := json.Unmarshal(buf, &v); err != nil {
		return err
	}
	b, err := base64.StdEncoding.DecodeString(v.Base64)
	if err != nil {
		return err
	}
	*t = Text(b)
	return nil
}

// File is a file of a case, before or after the run.
type File struct {
	Path Text `json:"path"`
	Data Text `json:"data,omitempty"`
	Link Text `json:"link,omitempty"`
	Dir  bool `json:"dir,omitempty"`
	// Mode holds the permission bits, and the bits 4000, 2000 and 1000 as
	// chmod(2) takes them.
	Mode uint32 `json:"mode"`
	// Mtime is the time of the last change that the test gives, or "".
	Mtime string `json:"mtime,omitempty"`
}

// Answer is what a program gave.
type Answer struct {
	Stdout Text   `json:"stdout"`
	Stderr Text   `json:"stderr"`
	Status int    `json:"status"`
	Signal int    `json:"signal,omitempty"`
	Files  []File `json:"files,omitempty"`
	// Error says why the run gave no answer, such as a time limit.
	Error string `json:"error,omitempty"`
}

// Case is one run of a program in the tests of turtle.
type Case struct {
	// ID is a hash of the input, which names the case. SetID sets it.
	ID string `json:"id"`
	// Program is the name of the program, and Test the test function of
	// turtle that ran it first.
	Program string `json:"program"`
	Test    string `json:"test"`
	Args    []Text `json:"args"`
	Stdin   Text   `json:"stdin"`
	Env     []Text `json:"env,omitempty"`
	Umask   uint32 `json:"umask"`
	// Dir is the working directory, relative to the top of Files.
	Dir string `json:"dir,omitempty"`
	// Now is the time that the test gives as the time of the run, in
	// time.RFC3339Nano, or "" for the time of the system. The reference
	// always runs at the time of the system.
	Now string `json:"now,omitempty"`
	// Terminal holds the descriptors that are a terminal.
	Terminal []int  `json:"terminal,omitempty"`
	Files    []File `json:"files,omitempty"`
	// Skip says why the run has no meaning outside the test, such as a
	// reader that fails. SkipTurtle says why the answer of turtle cannot
	// be compared, such as a stand-in for the programs that env runs.
	Skip       string `json:"skip,omitempty"`
	SkipTurtle string `json:"skipturtle,omitempty"`
	// Turtle and Ref are the answers of turtle and of the reference. Ref
	// is nil when the host has no reference. Unstable says that the runs
	// of the reference gave more than one answer.
	Turtle   *Answer `json:"turtle,omitempty"`
	Ref      *Answer `json:"ref,omitempty"`
	Unstable bool    `json:"unstable,omitempty"`
}

// SetID sets the ID of c from its input.
func (c *Case) SetID() error {
	in := *c
	in.ID, in.Test, in.Skip, in.SkipTurtle, in.Turtle, in.Ref, in.Unstable = "", "", "", "", nil, nil, false
	buf, err := json.Marshal(in)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(buf)
	c.ID = hex.EncodeToString(sum[:6])
	return nil
}

// String returns the command line of c, quoted and cut short.
func (c *Case) String() string {
	var b strings.Builder
	b.WriteString(c.Program)
	for _, a := range c.Args {
		b.WriteString(" ")
		b.WriteString(strconv.Quote(string(a)))
	}
	if s := b.String(); len(s) <= 200 {
		return s
	}
	return strings.ToValidUTF8(b.String()[:200], "") + "..."
}

// Suite holds the cases of one program.
type Suite struct {
	Program string `json:"program"`
	// Reference is the first line of the version of the reference, or ""
	// when the host has none.
	Reference string `json:"reference"`
	Cases     []Case `json:"cases"`
}

// Read reads the cases of each program in the folder dir, by the name of
// the program.
func Read(dir string) ([]Suite, error) {
	buf, err := os.ReadFile(filepath.Join(dir, Stamp))
	if err != nil {
		return nil, err
	}
	if got := strings.TrimSpace(string(buf)); got != Commit {
		return nil, fmt.Errorf("%s holds the cases of turtle at %s, and the pin is %s: run appletgolden -turtle again", dir, got, Commit)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var all []Suite
	for _, p := range paths {
		buf, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var s Suite
		if err := json.Unmarshal(buf, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		all = append(all, s)
	}
	return all, nil
}

// Golden returns c as a case of applettest. A case that names no locale
// runs in C.UTF-8, because turtle reads UTF-8 in every environment.
func (c *Case) Golden() *applettest.Case {
	g := &applettest.Case{
		Name:  c.ID,
		Args:  []string{c.Program},
		Stdin: string(c.Stdin),
		Umask: strconv.FormatUint(uint64(c.Umask), 8),
		Dir:   c.Dir,
	}
	for _, a := range c.Args {
		g.Args = append(g.Args, string(a))
	}
	if len(c.Terminal) > 0 {
		g.Terminal = &applettest.Terminal{
			Stdin:  slices.Contains(c.Terminal, 0),
			Stdout: slices.Contains(c.Terminal, 1),
			Stderr: slices.Contains(c.Terminal, 2),
		}
	}
	locale := false
	for _, e := range c.Env {
		g.Env = append(g.Env, string(e))
		name, _, _ := strings.Cut(string(e), "=")
		locale = locale || name == "LANG" || strings.HasPrefix(name, "LC_")
	}
	if !locale {
		g.Env = append(g.Env, "LC_ALL=C.UTF-8")
	} else {
		// The harness adds LC_ALL=C where a case gives none.
		if !slices.ContainsFunc(g.Env, func(e string) bool { return strings.HasPrefix(e, "LC_ALL=") }) {
			g.Env = append(g.Env, "LC_ALL=")
		}
	}
	for _, f := range c.Files {
		a := applettest.File{Path: string(f.Path), Data: string(f.Data), Link: string(f.Link), Dir: f.Dir}
		if f.Link == "" {
			a.Mode = strconv.FormatUint(uint64(f.Mode), 8)
			a.Mtime = f.Mtime
			if a.Mtime == "" {
				a.Mtime = defaultTime
			}
		}
		g.Files = append(g.Files, a)
	}
	return g
}

// FromGolden returns the answer a of applettest as an answer of a case.
func FromGolden(a *applettest.Answer) (*Answer, error) {
	r := &Answer{Stdout: Text(a.Stdout), Stderr: Text(a.Stderr), Status: a.Status, Signal: a.Signal}
	for _, f := range a.Files {
		n := File{Path: Text(f.Path), Data: Text(f.Data), Link: Text(f.Link), Dir: f.Dir}
		if f.Link == "" {
			m, err := strconv.ParseUint(f.Mode, 8, 32)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.Path, err)
			}
			n.Mode = uint32(m)
		}
		r.Files = append(r.Files, n)
	}
	return r, nil
}

// Diff names each part of the answer got that differs from the answer want
// of the reference: "stdout", "stderr", "status" and "files".
func Diff(got, want *Answer) []string {
	parts := diffParts(got, want)
	if got.Stderr != want.Stderr {
		parts = append(parts, "stderr")
	}
	return parts
}

// DiffTurtle is [Diff] against the answer want of turtle. The words of a
// message are those of turtle, so only the standard error that one answer
// has and the other lacks counts.
func DiffTurtle(got, want *Answer) []string {
	parts := diffParts(got, want)
	if (got.Stderr == "") != (want.Stderr == "") {
		parts = append(parts, "stderr")
	}
	return parts
}

func diffParts(got, want *Answer) []string {
	if got.Error != "" || want.Error != "" {
		if got.Error != "" && want.Error != "" {
			return nil
		}
		return []string{"error"}
	}
	var parts []string
	if got.Stdout != want.Stdout {
		parts = append(parts, "stdout")
	}
	if got.Status != want.Status || got.Signal != want.Signal {
		parts = append(parts, "status")
	}
	if !slices.EqualFunc(got.Files, want.Files, sameFile) {
		parts = append(parts, "files")
	}
	return parts
}

// sameFile compares two files after a run. No answer holds a time.
func sameFile(a, b File) bool {
	return a.Path == b.Path && a.Data == b.Data && a.Link == b.Link && a.Dir == b.Dir && a.Mode == b.Mode
}

// Known is the content of testdata/known.yaml: the cases where hail gives
// another answer than the reference.
type Known struct {
	Classes []Class `yaml:"classes"`
}

// Class is a set of cases that differ for one reason.
type Class struct {
	Name   string `yaml:"name"`
	Reason string `yaml:"reason"`
	// Varies says that the answers follow the machine, such as the name of
	// the host, so that a case can agree on another one.
	Varies bool `yaml:"varies"`
	// Cases holds the IDs of the cases, by the name of the program.
	Cases map[string][]string `yaml:"cases"`
}

// ReadKnown reads the known differences in the file p, and returns the
// class of each case, by the program and the ID.
func ReadKnown(p string) (map[string]map[string]*Class, error) {
	buf, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var k Known
	if err := yaml.UnmarshalWithOptions(buf, &k, yaml.Strict()); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	all := make(map[string]map[string]*Class)
	for i := range k.Classes {
		c := &k.Classes[i]
		if c.Name == "" || c.Reason == "" {
			return nil, errors.New(p + ": a class has no name or no reason")
		}
		for prog, ids := range c.Cases {
			if all[prog] == nil {
				all[prog] = make(map[string]*Class)
			}
			for _, id := range ids {
				if old, ok := all[prog][id]; ok {
					return nil, fmt.Errorf("%s: the case %s of %s is in the classes %q and %q", p, id, prog, old.Name, c.Name)
				}
				all[prog][id] = c
			}
		}
	}
	return all, nil
}

// Timeout bounds one run of a case under the reference.
const Timeout = 5 * time.Second
