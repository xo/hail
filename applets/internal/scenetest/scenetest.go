// Package scenetest runs applets that read /proc on files that stand for a
// system, and compares the answers with those of the reference. The files of
// a system are in testdata/NAME.tree, in the form of package sysdevtest. The
// file run/scene.stat of a tree says what the kernel would answer for a file,
// as testdata/shim.c tells.
package scenetest

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/sysdev/sysdevtest"
	"github.com/xo/hail/vfs"
)

// Suite holds an applet and what its cases need.
type Suite struct {
	Cmd *applet.Command
	// Version is the first line that the reference writes for --version.
	Version string
	// Cases and Answers are the files in testdata with the command lines and
	// with the answers of the reference. A command line is "TREE: NAME=VALUE...
	// WORD...", where a shell splits the words.
	Cases, Answers string
	// Host adds to the host of a run the parts that the applet needs.
	Host func(h *applet.Host)
}

// Answer is what a run wrote, and its status.
type Answer struct {
	Run    string   `yaml:"run"`
	Stdout []string `yaml:"stdout,omitempty"`
	Stderr []string `yaml:"stderr,omitempty"`
	Status int      `yaml:"status"`
}

// newAnswer returns the answer to the case run.
func newAnswer(run, stdout, stderr string, status int) Answer {
	return Answer{Run: run, Stdout: lines(stdout), Stderr: lines(stderr), Status: status}
}

// lines returns the lines of s.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// String returns the answer for a message.
func (a Answer) String() string {
	return "status " + strconv.Itoa(a.Status) + "\n" + strings.Join(append(a.Stdout, a.Stderr...), "\n")
}

// System is the files of a system in memory, with the numbers of
// run/scene.stat.
type System struct {
	*vfs.Mem
	stats map[[2]uint64][]string
}

// Resolve returns the file system that holds the path p.
func (s *System) Resolve(p string) (fs.FS, string, error) {
	_, name, err := s.Mem.Resolve(p)
	return s, name, err
}

// Read returns the system of testdata/NAME.tree.
func Read(t testing.TB, name string) *System {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".tree"))
	if err != nil {
		t.Fatal(err)
	}
	return Parse(t, string(b))
}

// Parse returns the system with the files of the tree text.
func Parse(t testing.TB, text string) *System {
	t.Helper()
	s := &System{Mem: sysdevtest.Parse(t, text), stats: make(map[[2]uint64][]string)}
	b, err := s.ReadFile("run/scene.stat")
	if err != nil {
		return s
	}
	for l := range strings.Lines(string(b)) {
		f := strings.Fields(l)
		if len(f) != 8 {
			t.Fatalf("the line %q is not of scene.stat", l)
		}
		info, err := s.Mem.Lstat(strings.TrimPrefix(f[0], "/"))
		if err != nil {
			t.Fatal(err)
		}
		id, _, _ := vfs.FileID(info)
		s.stats[id] = f[1:]
	}
	return s
}

// Stat returns what the kernel would answer for the file name.
func (s *System) Stat(name string) (fs.FileInfo, error) {
	return s.fake(s.Mem.Stat(name))
}

// Lstat returns what the kernel would answer for the file name, and not for
// the file that a link names.
func (s *System) Lstat(name string) (fs.FileInfo, error) {
	return s.fake(s.Mem.Lstat(name))
}

// fake puts the numbers of scene.stat in info.
func (s *System) fake(info fs.FileInfo, err error) (fs.FileInfo, error) {
	if err != nil {
		return nil, err
	}
	id, _, _ := vfs.FileID(info)
	f, ok := s.stats[id]
	st, isStat := vfs.StatOf(info)
	if !ok || !isStat {
		return info, nil
	}
	i := &fakeInfo{FileInfo: info, stat: *st, mode: info.Mode(), size: info.Size(), mtime: info.ModTime()}
	set := func(at, base int, set func(n int64)) {
		if n, err := strconv.ParseInt(f[at], base, 64); err == nil {
			set(n)
		}
	}
	set(0, 0, func(n int64) { i.stat.Ino = uint64(n) })
	set(1, 0, func(n int64) { i.stat.Dev = uint64(n) })
	set(2, 8, func(n int64) { i.mode = i.mode&^0o777 | fs.FileMode(n)&0o777 })
	set(3, 0, func(n int64) { i.stat.UID = int(n) })
	set(4, 0, func(n int64) { i.stat.GID = int(n) })
	set(5, 0, func(n int64) { i.size = n })
	set(6, 0, func(n int64) { i.mtime = time.Unix(n, 0) })
	i.stat.Mtime = i.mtime
	return i, nil
}

// fakeInfo is the information of a file with other numbers.
type fakeInfo struct {
	fs.FileInfo
	stat  vfs.FileStat
	mode  fs.FileMode
	size  int64
	mtime time.Time
}

func (i *fakeInfo) Mode() fs.FileMode  { return i.mode }
func (i *fakeInfo) Size() int64        { return i.size }
func (i *fakeInfo) ModTime() time.Time { return i.mtime }
func (i *fakeInfo) Sys() any           { return &i.stat }

// clock is the clock of a run with the variable HAIL_NOW.
type clock struct {
	applet.Clock
	now time.Time
}

func (c clock) Now() time.Time { return c.now }

// split returns the name of the tree, the variables and the words of a case.
// Single quotes hold a word together.
func split(run string) (tree string, env, args []string) {
	tree, rest, _ := strings.Cut(run, ": ")
	word, in, quoted := "", false, false
	for _, c := range rest + " " {
		switch {
		case c == '\'':
			quoted, in = !quoted, true
		case c == ' ' && !quoted:
			if in {
				args = append(args, word)
			}
			word, in = "", false
		default:
			word, in = word+string(c), true
		}
	}
	for len(args) > 0 && strings.Contains(args[0], "=") && args[0][0] != '-' {
		env, args = append(env, args[0]), args[1:]
	}
	return tree, env, args
}

// Run runs the applet on the system s with the variables env and the
// arguments args, which start with the name of the applet.
func (u *Suite) Run(t testing.TB, s *System, env, args []string) Answer {
	t.Helper()
	var out, errs bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: s, Dir: "/", Env: append(applet.Environ{"LC_ALL=C.UTF-8", "TZ=UTC"}, env...),
		Host: applet.Host{Procs: &applet.FileProcs{FS: s}, Users: &applet.FileUsers{FS: s}},
	}
	if n, err := strconv.ParseUint(inv.Env.Get("HAIL_COLS"), 10, 16); err == nil {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: uint16(n)}, &out)
	}
	if n, err := strconv.ParseInt(inv.Env.Get("HAIL_NOW"), 10, 64); err == nil {
		inv.Host.Clock = clock{now: time.Unix(n, 0)}
	}
	if u.Host != nil {
		u.Host(&inv.Host)
	}
	st := u.Cmd.Run(context.Background(), inv).Status
	return newAnswer("", out.String(), errs.String(), st)
}

// read reads a file of YAML in testdata.
func read(t testing.TB, name string, to any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalWithOptions(b, to, yaml.Strict()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// Golden runs the cases, and compares the answers with those of the
// reference that [Suite.Record] wrote. With the flag -record, Record writes
// them first.
func (u *Suite) Golden(t *testing.T) {
	var runs []string
	read(t, u.Cases, &runs)
	if *record {
		u.Record(t, runs)
	}
	var answers []Answer
	read(t, u.Answers, &answers)
	want := make(map[string]Answer)
	for _, a := range answers {
		want[a.Run] = a
	}
	systems := make(map[string]*System)
	for _, run := range runs {
		w, ok := want[run]
		if !ok {
			t.Errorf("%s: no answer in %s. Record it again", run, u.Answers)
			continue
		}
		tree, env, args := split(run)
		if systems[tree] == nil {
			systems[tree] = Read(t, tree)
		}
		got := u.Run(t, systems[tree], env, args)
		got.Run = run
		if got.String() != w.String() {
			t.Errorf("%s\ngot %s\nwant %s", run, got, w)
		}
	}
	if len(runs) == 0 || len(answers) != len(runs) {
		t.Errorf("got %d cases and %d answers", len(runs), len(answers))
	}
}
