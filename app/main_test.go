//go:build unix && (!tinygo || linux)

package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/proc"
)

// asHail is the variable that makes the test binary run as hail, so that a
// test can start hail, and hail can start copies of itself through $BASH.
const asHail = "HAIL_TEST_AS_HAIL"

// withApplets is the variable that makes the shell of a copy of the test
// binary run the applets of testApplets, as a build with applets does.
const withApplets = "HAIL_TEST_APPLETS"

// realApplets is the variable that makes a copy of the test binary run the
// applets of the build, and not those of the tests.
const realApplets = "HAIL_TEST_REAL_APPLETS"

// systemProfileVar names the file that a login shell of the tests reads in
// place of /etc/profile.
const systemProfileVar = "HAIL_TEST_SYSTEM_PROFILE"

// TestMain runs the binary as hail when asHail is set, and runs the tests
// otherwise.
func TestMain(m *testing.M) {
	// As in main, a copy that runs as hail under the name of an applet
	// runs the applet before it looks for the option of a starter.
	if os.Getenv(asHail) == "1" {
		real := os.Getenv(realApplets) == "1"
		if !real {
			lookupApplet = testApplet
		}
		// Without withApplets, the copy acts as a build with the tag
		// no_applets.
		has := real || os.Getenv(withApplets) == "1"
		hasApplets = func() bool { return has }
		inherit(os.Args)
		runApplet(os.Args)
	}
	// A copy of the test binary that is a starter or a keeper of hail,
	// which gets no environment, acts as one, as hail does.
	proc.RunStarter(os.Args)
	if os.Getenv(asHail) == "1" {
		if p, ok := os.LookupEnv(systemProfileVar); ok {
			systemProfile = p
		}
		Main()
	}
	os.Exit(m.Run())
}

// runHail runs the test binary as hail with the arguments args, and stops
// the test binary when hail runs longer than limit, as a copy of hail that
// starts copies without end would.
func runHail(t *testing.T, limit time.Duration, args ...string) (string, string, proc.Status) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	return runProgram(t, limit, self, append(os.Environ(), asHail+"=1"), append([]string{"hail"}, args...)...)
}

// runProgram runs the program at path with the environment env and the
// command line argv, and stops the test binary when the program runs longer
// than limit. Standard input is a pipe that holds nothing, so that a shell
// that reads its commands there reads none.
func runProgram(t *testing.T, limit time.Duration, path string, env []string, argv ...string) (string, string, proc.Status) {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = inW.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	attr := &proc.Attr{Dir: t.TempDir(), Env: findable(t, path, env, argv[0]), Files: []*os.File{inR, outW, errW}}
	p, err := proc.Start(path, argv, attr)
	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		out, err string
		st       proc.Status
	}
	done := make(chan result, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		copied := make(chan struct{})
		go func() {
			defer close(copied)
			_, _ = io.Copy(&stderr, errR)
		}()
		_, _ = io.Copy(&stdout, outR)
		<-copied
		st, _ := p.Wait()
		done <- result{stdout.String(), stderr.String(), st}
	}()
	select {
	case r := <-done:
		return r.out, r.err, r.st
	case <-time.After(limit):
		fmt.Fprintf(os.Stderr, "%s: %s ran for more than %v, and can run away: %q\n", t.Name(), path, limit, argv)
		os.Exit(2)
		return "", "", proc.Status{}
	}
}

// findable returns env with a PATH that leads the name arg0 to the program at
// path on OpenBSD. That system does not tell a program its path, and hail finds
// it by the name that started it, as when a shell finds hail on PATH.
func findable(t *testing.T, path string, env []string, arg0 string) []string {
	t.Helper()
	name := strings.TrimPrefix(arg0, "-")
	if runtime.GOOS != "openbsd" || strings.Contains(name, "/") {
		return env
	}
	if self, err := os.Executable(); err != nil || self != path {
		return env
	}
	dir := t.TempDir()
	if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	list := os.Getenv("PATH")
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			list = v
		}
	}
	return append(slices.Clone(env), "PATH="+dir+":"+list)
}

// TestBashCopies runs a script that starts copies of hail through $BASH,
// each one from the last, as deep as a counter allows. A build with the
// race detector takes one second to end each copy.
func TestBashCopies(t *testing.T) {
	const script = `n=${1:-0}; if [ "$n" -lt 10 ]; then "$BASH" -c "$0" "$0" $((n + 1)); exit; fi; echo "depth $n"`
	stdout, stderr, st := runHail(t, 60*time.Second, "-c", script, script)
	if st.Code != 0 || stdout != "depth 10\n" {
		t.Errorf("hail = %q, %q, %v, want depth 10", stdout, stderr, st)
	}
}

// TestStarterInMain runs a child with a umask of its own, which starts
// through a copy of hail as a starter.
func TestStarterInMain(t *testing.T) {
	stdout, stderr, st := runHail(t, 60*time.Second, "-c", `umask 077; sh -c umask; "$BASH" -c 'umask; sh -c umask'`)
	want := "0077\n0077\n0077\n"
	if runtime.GOOS == "openbsd" {
		// The sh of OpenBSD prints no leading zero.
		want = "077\n0077\n077\n"
	}
	if st.Code != 0 || stdout != want {
		t.Errorf("hail = %q, %q, %v", stdout, stderr, st)
	}
}
