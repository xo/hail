package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/internal/turtle"
)

// defaultImage is the image of the containers. Its own programs do not run,
// because the /usr of the host takes the place of the one of the image.
const defaultImage = "docker.io/library/ubuntu:24.04"

// containerMark is the file that podman makes in each container.
const containerMark = "/run/.containerenv"

// turtleRecorder is the code that turtleCases adds to a copy of turtle.
//
//go:embed turtle_record.go.txt
var turtleRecorder []byte

// turtleRun matches the method that runs a program of turtle.
var turtleRun = regexp.MustCompile(`(?m)^func \(p \*Prog\) Run\((?:ctx|_) context\.Context, args \.\.\.string\) (?:error|\(\w+ error\)) \{$`)

// turtleCases runs the tests of turtle in the folder src and the references
// of the programs, each in a container, and writes the cases into the
// folder out. No code of turtle runs on the host.
//
// With again, it keeps the inputs and the answers of turtle that out holds,
// and only runs the references.
func turtleCases(src, out, image string, jobs int, again bool) error {
	if out == "" {
		out = turtle.DefaultCases
	}
	if _, err := exec.LookPath("podman"); err != nil {
		return fmt.Errorf("-turtle runs the tests of turtle and the references only in a container, and needs podman: %w", err)
	}
	stamp, err := os.ReadFile(filepath.Join(src, turtle.Stamp))
	if err != nil {
		return fmt.Errorf("fetch turtle with contrib/fetch-turtle.sh first: %w", err)
	}
	if got := strings.TrimSpace(string(stamp)); got != turtle.Commit {
		return fmt.Errorf("%s holds turtle at %s, and the pin is %s", src, got, turtle.Commit)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	// writeSuites removes files of the folder, so it must be a folder of
	// this tool.
	if entries, err := os.ReadDir(out); err != nil {
		return err
	} else if _, err := os.Stat(filepath.Join(out, turtle.Stamp)); err != nil && len(entries) > 0 {
		return fmt.Errorf("%s holds files, and none of them is %s: name an empty folder", out, turtle.Stamp)
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), "hail-turtle-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var suites []*turtle.Suite
	if again {
		old, err := turtle.Read(out)
		if err != nil {
			return err
		}
		for i := range old {
			suites = append(suites, &old[i])
		}
	} else if suites, err = turtleRuns(src, stage, image, jobs); err != nil {
		return err
	}
	// The inputs go to the disk first, so that a run of the references that
	// fails can start again from them.
	if err := writeSuites(suites, out); err != nil {
		return err
	}
	if err := recordReferences(suites, stage, image); err != nil {
		return err
	}
	return writeSuites(suites, out)
}

// turtleRuns runs the tests of turtle in a container, and returns the
// cases of each program with the answers of turtle.
func turtleRuns(src, stage, image string, jobs int) ([]*turtle.Suite, error) {
	if err := prepareTurtle(src, filepath.Join(stage, "src")); err != nil {
		return nil, err
	}
	fmt.Fprintln(os.Stderr, "running the tests of turtle in a container")
	lines, testErr := podman(image, stage, []string{
		"-v", runtime.GOROOT() + ":/goroot:ro",
		"-v", filepath.Join(stage, "src") + ":/src:ro",
		"-w", "/src/coreutils",
		"-e", "HOME=/tmp/home", "-e", "HAIL_RECORD=/tmp/record",
		"-e", "GOTOOLCHAIN=local", "-e", "GOPROXY=off", "-e", "GOFLAGS=", "-e", "CGO_ENABLED=0",
	}, "sh", "-c", "mkdir -p /tmp/record /tmp/home; /goroot/bin/go test -p "+strconv.Itoa(jobs)+
		" -vet=off -count=1 ./programs/... >&2; s=$?; cat /tmp/record/*.json; exit $s")
	if len(lines) == 0 {
		return nil, fmt.Errorf("the tests of turtle recorded nothing: %w", testErr)
	}
	if testErr != nil {
		fmt.Fprintf(os.Stderr, "some tests of turtle failed: %v\n", testErr)
	}
	suites, runs, err := readTurtleRuns(lines)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "%d runs of %d programs gave %d cases\n", runs, len(suites), countCases(suites))
	return suites, nil
}

func countCases(suites []*turtle.Suite) int {
	n := 0
	for _, s := range suites {
		n += len(s.Cases)
	}
	return n
}

// writeSuites writes a file for each suite into the folder dir, in place of
// the ones that it holds.
func writeSuites(suites []*turtle.Suite, dir string) error {
	old, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	for _, p := range old {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	for _, s := range suites {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		if err := enc.Encode(s); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, s.Program+".json"), b.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, turtle.Stamp), []byte(turtle.Commit+"\n"), 0o644)
}

// prepareTurtle copies the modules coreutils and fsx of turtle from src to
// dst, and sends each Run of a program through the recorder. It reads and
// writes text only.
func prepareTurtle(src, dst string) error {
	for _, m := range []string{"coreutils", "fsx"} {
		if err := os.CopyFS(filepath.Join(dst, m), os.DirFS(filepath.Join(src, m))); err != nil {
			return err
		}
	}
	work := "go " + goLine(filepath.Join(src, "go.work")) + "\n\nuse (\n\t./coreutils\n\t./fsx\n)\n"
	if err := os.WriteFile(filepath.Join(dst, "go.work"), []byte(work), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, "coreutils", "hail_record.go"), turtleRecorder, 0o644); err != nil {
		return err
	}
	paths, err := filepath.Glob(filepath.Join(dst, "coreutils", "programs", "*", "*.go"))
	if err != nil {
		return err
	}
	n := 0
	for _, p := range paths {
		name := filepath.Base(filepath.Dir(p))
		if strings.HasSuffix(p, "_test.go") || name == "turtlebox" {
			continue
		}
		buf, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		loc := turtleRun.FindIndex(buf)
		if loc == nil {
			continue
		}
		prog := strconv.Quote(name)
		if name == "gzip" || name == "compress" {
			// These packages also hold gunzip, zcat and the like.
			prog = "p.base.Prog"
		}
		head := bytes.Replace(buf[loc[0]:loc[1]], []byte(" Run("), []byte(" hailRun("), 1)
		wrap := "func (p *Prog) Run(ctx context.Context, args ...string) error {\n" +
			"\treturn coreutils.HailRecord(ctx, p.Runtime, " + prog + ", args, func() error { return p.hailRun(ctx, args...) })\n}\n\n"
		var b bytes.Buffer
		b.Write(buf[:loc[0]])
		b.WriteString(wrap)
		b.Write(head)
		b.Write(buf[loc[1]:])
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			return err
		}
		n++
	}
	if n < 90 {
		return fmt.Errorf("found the method Run of only %d programs of turtle", n)
	}
	return nil
}

// goLine returns the release of Go that the file p asks for.
func goLine(p string) string {
	buf, _ := os.ReadFile(p)
	for line := range strings.Lines(string(buf)) {
		if v, ok := strings.CutPrefix(line, "go "); ok {
			return strings.TrimSpace(v)
		}
	}
	return "1.26"
}

// podman runs the command args in a container of the image image, and
// returns its standard output. The container has no network, no capability,
// and no file of the host that it can write. The user in it has the ID of
// the user of the host, and the databases of users of a case in memory.
func podman(image, stage string, options []string, args ...string) ([]byte, error) {
	etc := filepath.Join(stage, "etc")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		return nil, err
	}
	for name, text := range map[string]string{"passwd": applettest.Passwd, "group": applettest.Group} {
		if err := os.WriteFile(filepath.Join(etc, name), []byte(text), 0o644); err != nil {
			return nil, err
		}
	}
	id := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	argv := []string{
		"run", "--rm", "--network", "none", "--read-only", "--cap-drop", "all",
		"--security-opt", "no-new-privileges", "--security-opt", "label=disable",
		"--memory", "6g", "--pids-limit", "2048",
		"--userns", "keep-id", "--user", id, "--passwd=false",
		"--tmpfs", "/tmp:rw,exec,size=3g,mode=1777",
		"--tmpfs", applettest.Dir + ":rw,exec,size=512m,mode=1777",
		"-v", filepath.Join(etc, "passwd") + ":/etc/passwd:ro",
		"-v", filepath.Join(etc, "group") + ":/etc/group:ro",
	}
	argv = append(append(append(argv, options...), image), args...)
	cmd := exec.Command("podman", argv...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

// readTurtleRuns reads the lines that the recorder wrote, and returns the
// cases of each program without the inputs that come twice, and the number
// of the runs.
func readTurtleRuns(lines []byte) ([]*turtle.Suite, int, error) {
	byName := map[string]*turtle.Suite{}
	seen := map[string]bool{}
	var suites []*turtle.Suite
	runs := 0
	r := bufio.NewReader(bytes.NewReader(lines))
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		var c turtle.Case
		if err := json.Unmarshal(line, &c); err != nil {
			return nil, 0, err
		}
		runs++
		if err := c.SetID(); err != nil {
			return nil, 0, err
		}
		key := c.Program + " " + c.ID + " " + c.Skip
		if seen[key] {
			continue
		}
		seen[key] = true
		s := byName[c.Program]
		if s == nil {
			s = &turtle.Suite{Program: c.Program}
			byName[c.Program] = s
			suites = append(suites, s)
		}
		s.Cases = append(s.Cases, c)
	}
	return suites, runs, nil
}

// turtleAnswer is a line of the output of turtleAnswers. Case is an index
// into the cases of Program. The first line of a program holds the
// reference and no answer.
type turtleAnswer struct {
	Program   string         `json:"program"`
	Reference string         `json:"reference,omitempty"`
	Case      int            `json:"case"`
	Answer    *turtle.Answer `json:"answer,omitempty"`
	Unstable  bool           `json:"unstable,omitempty"`
}

// recordReferences runs the reference of each program on its cases in a
// container, and puts the answers into the cases. The container has the /usr of
// the host, and a copy of each reference that PATH has elsewhere.
func recordReferences(suites []*turtle.Suite, stage, image string) error {
	cases, bin := filepath.Join(stage, "cases"), filepath.Join(stage, "bin")
	for _, d := range []string{cases, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := writeSuites(suites, cases); err != nil {
		return err
	}
	for _, s := range suites {
		p, err := exec.LookPath(s.Program)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: no reference on PATH\n", s.Program)
			continue
		}
		if strings.HasPrefix(p, "/usr/") {
			err = os.Symlink(p, filepath.Join(bin, s.Program))
		} else {
			var buf []byte
			if buf, err = os.ReadFile(p); err == nil {
				err = os.WriteFile(filepath.Join(bin, s.Program), buf, 0o755)
			}
		}
		if err != nil {
			return err
		}
	}
	self := filepath.Join(stage, "appletgolden")
	build := exec.Command("go", "build", "-o", self, "./internal/cmd/appletgolden")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "running the references in a container")
	out, err := podman(image, stage, []string{
		"-v", "/usr:/usr:ro",
		"-v", stage + ":/hail:ro",
		"-e", "PATH=/hail/bin:/usr/bin",
	}, "/hail/appletgolden", "-answers", "/hail/cases")
	if err != nil {
		return err
	}
	byName := map[string]*turtle.Suite{}
	for _, s := range suites {
		byName[s.Program] = s
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var a turtleAnswer
		if err := dec.Decode(&a); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		s := byName[a.Program]
		if a.Answer == nil {
			s.Reference = a.Reference
			continue
		}
		s.Cases[a.Case].Ref, s.Cases[a.Case].Unstable = a.Answer, a.Unstable
	}
}

// turtleAnswers runs the reference of each program on the cases in the
// folder dir, and writes the answers to w. It refuses to run outside a
// container.
func turtleAnswers(dir string, w io.Writer) error {
	if _, err := os.Stat(containerMark); err != nil {
		return fmt.Errorf("-answers runs only in the container of -turtle: %w", err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	b := bufio.NewWriter(w)
	defer b.Flush()
	fmt.Fprintf(os.Stderr, "%d programs\n", len(paths))
	enc := json.NewEncoder(b)
	r := runner{timeout: turtle.Timeout, limit: 1 << 20, work: applettest.Dir}
	for _, p := range paths {
		buf, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var s turtle.Suite
		if err := json.Unmarshal(buf, &s); err != nil {
			return err
		}
		if _, err := exec.LookPath(s.Program); err != nil {
			continue
		}
		line, err := referenceLine(s.Program)
		if err != nil {
			line = ""
		}
		fmt.Fprintf(os.Stderr, "%s: %d cases\n", s.Program, len(s.Cases))
		if err := enc.Encode(turtleAnswer{Program: s.Program, Reference: line}); err != nil {
			return err
		}
		for i := range s.Cases {
			c := &s.Cases[i]
			if c.Skip != "" {
				continue
			}
			a := turtleAnswer{Program: s.Program, Case: i, Answer: r.turtle(c)}
			if a.Answer.Error == "" {
				// A random order of a few lines often comes twice.
				again := 1
				if s.Program == "shuf" || s.Program == "sort" {
					again = 8
				}
				for ; again > 0 && !a.Unstable; again-- {
					a.Unstable = len(turtle.Diff(r.turtle(c), a.Answer)) > 0
				}
			}
			if err := enc.Encode(a); err != nil {
				return err
			}
		}
	}
	return emptyFolder(applettest.Dir)
}

// turtle runs the case c under the reference.
func (r runner) turtle(c *turtle.Case) *turtle.Answer {
	a, err := r.run(c.Golden())
	switch {
	case errors.Is(err, errTooLong):
		return &turtle.Answer{Error: errTooLong.Error()}
	case errors.Is(err, fs.ErrNotExist):
		return &turtle.Answer{Error: "no working directory"}
	case err != nil:
		return &turtle.Answer{Error: err.Error()}
	}
	t, err := turtle.FromGolden(a)
	if err != nil {
		return &turtle.Answer{Error: err.Error()}
	}
	return t
}
