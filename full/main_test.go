//go:build unix && !tinygo

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/proc"
)

// asHail is the variable that makes the test binary run as the full build
// of hail, so that a test can start a guest as a copy of hail.
const asHail = "HAIL_TEST_AS_HAIL"

// limit is the time that one run of a guest can take before the test
// binary stops, as a run that starts copies without end would.
const limit = 60 * time.Second

// TestMain runs the binary as hail when asHail is set, and runs the tests
// otherwise.
func TestMain(m *testing.M) {
	if os.Getenv(asHail) == "1" {
		main()
	}
	os.Exit(m.Run())
}

// run is one run of a program.
type run struct {
	stdout, stderr string
	status         proc.Status
}

// code returns the exit status of r, or 128 and the number of the signal
// that ended it.
func (r run) code() int {
	if sig, ok := r.status.Signal.(syscall.Signal); ok && r.status.Code < 0 {
		return 128 + int(sig)
	}
	return r.status.Code
}

// runGuest runs the test binary as hail under the name argv[0], in the
// directory dir, with stdin as its standard input.
func runGuest(t *testing.T, dir, stdin string, argv ...string) run {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	return runProgram(t, self, dir, stdin, append(os.Environ(), asHail+"=1"), argv...)
}

// runHost runs the program argv[0] of the host, from PATH, with the same
// arguments. It skips the test when the host has no such program.
func runHost(t *testing.T, dir, stdin string, argv ...string) run {
	t.Helper()
	path := lookPath(argv[0])
	if path == "" {
		t.Skipf("the host has no %s", argv[0])
	}
	return runProgram(t, path, dir, stdin, os.Environ(), argv...)
}

// lookPath returns the path of the program name on PATH, or "".
func lookPath(name string) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// runProgram runs the program at path with the environment env and the
// command line argv in the directory dir, with stdin as its standard input.
// It stops the test binary when the program runs longer than limit. Each
// output is capped at 1 MB.
func runProgram(t *testing.T, path, dir, stdin string, env []string, argv ...string) run {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	attr := &proc.Attr{Dir: dir, Env: env, Files: []*os.File{inR, outW, errW}}
	p, err := proc.Start(path, argv, attr)
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	if err != nil {
		_ = inW.Close()
		t.Fatal(err)
	}
	go func() {
		_, _ = io.WriteString(inW, stdin)
		_ = inW.Close()
	}()
	const most = 1 << 20
	done := make(chan run, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		copied := make(chan struct{})
		go func() {
			defer close(copied)
			_, _ = io.Copy(&stderr, io.LimitReader(errR, most))
			_, _ = io.Copy(io.Discard, errR)
		}()
		_, _ = io.Copy(&stdout, io.LimitReader(outR, most))
		_, _ = io.Copy(io.Discard, outR)
		<-copied
		st, _ := p.Wait()
		done <- run{stdout.String(), stderr.String(), st}
	}()
	select {
	case r := <-done:
		return r
	case <-time.After(limit):
		fmt.Fprintf(os.Stderr, "%s: %s ran for more than %v, and can run away: %q\n", t.Name(), path, limit, argv)
		os.Exit(2)
		return run{}
	}
}

// guestCase is a run of a guest, and what it gives.
type guestCase struct {
	name  string
	args  []string
	stdin string
	// files are written in the directory of the run before it.
	files map[string]string
	// out is the standard output, and code the status.
	out  string
	code int
	// errHas is text that the standard error holds.
	errHas string
	// after maps a file to what it holds after the run.
	after map[string]string
	// host is true when the program of the host gives the same output,
	// status and files.
	host bool
}

// runCases runs each case of cases as a guest, and as the program of the
// host where the case says so.
func runCases(t *testing.T, cases []guestCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runCase(t, tc, runGuest)
			if r.stdout != tc.out || r.code() != tc.code || !strings.Contains(r.stderr, tc.errHas) {
				t.Errorf("%q = %q, %d, stderr %q\nwant %q, %d, stderr with %q", tc.args, r.stdout, r.code(), r.stderr, tc.out, tc.code, tc.errHas)
			}
			if !tc.host {
				return
			}
			h := runCase(t, tc, runHost)
			if h.stdout != r.stdout || h.code() != r.code() {
				t.Errorf("%q gives %q, %d, and the host gives %q, %d", tc.args, r.stdout, r.code(), h.stdout, h.code())
			}
		})
	}
}

// runCase runs the case tc with the runner start in a new directory, and
// checks the files after the run.
func runCase(t *testing.T, tc guestCase, start func(*testing.T, string, string, ...string) run) run {
	t.Helper()
	dir := t.TempDir()
	for name, text := range tc.files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := start(t, dir, tc.stdin, tc.args...)
	for name, want := range tc.after {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%q: %v", tc.args, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%q: %s holds %q, want %q", tc.args, name, got, want)
		}
	}
	return r
}
