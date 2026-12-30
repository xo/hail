//go:build linux && !tinygo

package getcap

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applets/internal/caps"
	"github.com/xo/hail/vfs"
)

// inNamespace is set in the environment of the copy of the test that runs as
// root of a user namespace.
const inNamespace = "HAIL_CAP_NAMESPACE"

// asRoot runs the test again as root of a user namespace, and reports whether
// this process is that root. It skips the test where the kernel makes no
// namespace.
func asRoot(t *testing.T) bool {
	t.Helper()
	if os.Geteuid() == 0 {
		return true
	}
	if os.Getenv(inNamespace) != "" {
		t.Fatal("the user of the namespace is not root")
	}
	if err := exec.Command("unshare", "-r", "true").Run(); err != nil {
		t.Skipf("no user namespace: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", "-r", self, "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), inNamespace+"=1")
	out, err := cmd.CombinedOutput()
	switch {
	case err != nil:
		t.Errorf("as root: %v\n%.20000s", err, out)
	case bytes.Contains(out, []byte("--- SKIP: "+t.Name()+" ")):
		t.Skipf("as root: %s", out)
	case !bytes.Contains(out, []byte("--- PASS: "+t.Name()+" ")):
		t.Errorf("as root, the test did not run: %.2000s", out)
	}
	return false
}

// reference runs the program name of libcap in the folder dir.
func reference(t *testing.T, dir, stdin, name string, args ...string) answer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, strings.NewReader(stdin), &stdout, &stderr
	cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return answer{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

// TestReference gives files random capabilities with setcap of hail and with
// that of libcap, and reads them with both programs getcap. HAIL_CAP_RUNS sets
// the number of runs, and HAIL_CAP_SEED the seed.
func TestReference(t *testing.T) {
	for _, name := range []string{"getcap", "setcap"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(err)
		}
	}
	if !asRoot(t) {
		return
	}
	runs, err := strconv.Atoi(os.Getenv("HAIL_CAP_RUNS"))
	if err != nil {
		runs = 200
	}
	seed, _ := strconv.ParseUint(os.Getenv("HAIL_CAP_SEED"), 10, 64)
	r := rand.New(rand.NewPCG(seed, 2))
	dirs := [2]string{t.TempDir(), t.TempDir()}
	for _, dir := range dirs {
		for _, name := range []string{"f", "g"} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(filepath.Join(dir, "d"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("f", filepath.Join(dir, "l")); err != nil {
			t.Fatal(err)
		}
	}
	probe := reference(t, dirs[0], "", "setcap", "cap_chown=p", "g")
	if probe.status != 0 {
		t.Skipf("setcap of libcap cannot give a file capabilities here: %v", probe)
	}
	runIn(t, Setcap, vfs.OS(), dirs[1], "", "cap_chown=p", "g")
	good := 0
	for range runs {
		var args []string
		for r.IntN(4) == 0 {
			args = append(args, pick(r, "-f", "-q", "-v"))
		}
		stdin := ""
		switch r.IntN(12) {
		case 0:
			args = append(args, "-r")
		case 1:
			args, stdin = append(args, "-"), randomText(r)+pick(r, "", "\n", "\n\n")
		default:
			args = append(args, randomText(r))
		}
		args = append(args, pick(r, "f", "f", "f", "f", "f", "g", "l", "d", "no"))
		want := reference(t, dirs[0], stdin, "setcap", args...)
		// hail does not write the help after an error, and it does not say
		// that a file that is not there has no capabilities.
		if i := strings.Index(want.stderr, " -r          remove"); i >= 0 {
			want.stderr = want.stderr[:i]
		}
		got := runIn(t, Setcap, vfs.OS(), dirs[1], stdin, args...)
		if strings.Contains(got.stderr, "Failed to get capabilities of file 'no'") {
			continue
		}
		if got != want {
			t.Fatalf("setcap %q with the input %q:\ngot  %v\nwant %v", args, stdin, got, want)
		}
		if got.status == 0 {
			good++
		}
		want = reference(t, dirs[0], "", "getcap", "-n", "-v", "f", "g", "l")
		if got := runIn(t, Getcap, vfs.OS(), dirs[1], "", "-n", "-v", "f", "g", "l"); got != want {
			t.Fatalf("getcap after setcap %q:\ngot  %v\nwant %v", args, got, want)
		}
		if real := reference(t, dirs[1], "", "getcap", "-n", "-v", "f", "g", "l"); real != want {
			t.Fatalf("getcap of libcap after setcap %q of hail: %v, want %v", args, real, want)
		}
	}
	if good < runs/10 {
		t.Errorf("only %d of %d runs gave no error", good, runs)
	}
}

// pick returns one of s.
func pick(r *rand.Rand, s ...string) string { return s[r.IntN(len(s))] }

// randomText returns a text of capabilities, which is wrong at times.
func randomText(r *rand.Rand) string {
	var b strings.Builder
	for i := range 1 + r.IntN(3) {
		if i > 0 {
			b.WriteString(pick(r, " ", " ", "\t", "  ", "\n"))
		}
		if r.IntN(6) > 0 {
			for j := range 1 + r.IntN(4) {
				if j > 0 {
					b.WriteByte(',')
				}
				switch r.IntN(10) {
				case 0:
					b.WriteString(pick(r, "all", "ALL", "0", "7", "012", "0x1F", "40", "41", "63", "64", "08", "0b1", "1x"))
				case 1:
					b.WriteString(strings.ToUpper("cap_" + caps.Names[r.IntN(len(caps.Names))]))
				default:
					b.WriteString("cap_" + caps.Names[r.IntN(len(caps.Names))])
				}
			}
		}
		b.WriteString(pick(r, "=", "=", "=", "+", "-", "=+", "=-"))
		b.WriteString(pick(r, "ep", "eip", "p", "i", "pi", "e", "", "pp", "ei"))
		for r.IntN(4) == 0 {
			b.WriteString(pick(r, "+", "-") + pick(r, "e", "p", "i", "eip", "ep"))
		}
	}
	s := b.String()
	if r.IntN(10) == 0 {
		i := r.IntN(len(s) + 1)
		s = s[:i] + pick(r, ",", "=", " ", "_", "x", "+", "-", "1", "\v") + s[i:]
	}
	return s
}
