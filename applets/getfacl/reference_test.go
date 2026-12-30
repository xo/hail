//go:build linux && !tinygo

package getfacl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestReference runs random commands with the applets and with getfacl and
// setfacl of acl 2.4.0, each on a tree of its own, and compares the output and
// the trees. HAIL_ACL_RUNS sets the number of runs, and HAIL_ACL_SEED the
// first seed.
func TestReference(t *testing.T) {
	for _, name := range []string{"getfacl", "setfacl"} {
		out, err := exec.Command(name, "--version").Output()
		if err != nil || strings.TrimSpace(string(out)) != name+" 2.4.0" {
			t.Skipf("%s of acl 2.4.0 is not on PATH", name)
		}
	}
	runs, seed := envInt("HAIL_ACL_RUNS", 25), envInt("HAIL_ACL_SEED", 1)
	for i := range runs {
		t.Run(strconv.Itoa(seed+i), func(t *testing.T) { compareRuns(t, uint64(seed+i)) })
	}
}

// envInt returns the number in the variable name, or def.
func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return def
}

// staleError matches the message of the reference for a comment that is wrong.
var staleError = regexp.MustCompile(`(?m)^setfacl: [A-Z][A-Za-z ]*\n`)

// compareRuns runs some commands that the seed gives.
func compareRuns(t *testing.T, seed uint64) {
	dirs := [2]string{t.TempDir(), t.TempDir()}
	for _, dir := range dirs {
		fsys, rel, err := (&applet.Invocation{FS: vfs.OS(), Dir: dir}).Resolve(".")
		if err != nil {
			t.Fatal(err)
		}
		if err := applettest.MakeTree(fsys, rel, []applettest.File{
			{Path: "f", Data: "x", Mode: "644"}, {Path: "g", Data: "x", Mode: "755"}, {Path: "d", Dir: true},
			{Path: "d/e", Dir: true, Mode: "700"}, {Path: "d/x", Data: "x"}, {Path: "d/a b", Data: "x"},
			{Path: "l", Link: "f"}, {Path: "ld", Link: "d"}, {Path: "d/up", Link: ".."}, {Path: "d/l", Link: "../g"},
		}, 0o022); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		// A directory that its owner cannot use keeps its files.
		for _, dir := range dirs {
			for _, p := range []string{"", "d", "d/e"} {
				_ = os.Chmod(filepath.Join(dir, p), 0o700)
			}
		}
	})
	r := &random{rand.New(rand.NewPCG(seed, 1))}
	for range 20 {
		name, args, stdin := "setfacl", r.set(), ""
		switch r.IntN(6) {
		case 0:
			name, args = "getfacl", r.get()
		case 1:
			args, stdin = []string{"--restore=-"}, r.dump()
			if r.chance(2) {
				args = append(args, "-P")
			}
			if r.chance(3) {
				args = append(args, "--test")
			}
		case 2:
			args, stdin = append([]string{r.pick("-M", "-X", "-M", "--set-file"), "-"}, r.set()...), r.lines()
		}
		cmd := Setfacl
		if name == "getfacl" {
			cmd = Getfacl
		}
		want := reference(t, dirs[0], stdin, name, args)
		// For a comment that is wrong, the reference writes the text of the
		// last error of an earlier call.
		want.stderr = staleError.ReplaceAllString(want.stderr, "setfacl: Invalid argument\n")
		if name == "getfacl" && want.stderr != "" {
			// With -R, the reference gives the status 0 for some failures
			// that come before others.
			want.status = 1
		}
		got := runIn(t, cmd, vfs.OS(), dirs[1], stdin, args...)
		if strings.Contains(got.stderr, "lookup of directory d/ without following symlinks: Permission denied") {
			// hail reads each directory of the path with -P, and the
			// reference only goes through it.
			return
		}
		if got != want {
			t.Fatalf("%s %q with the input %q:\ngot  %v\nwant %v", name, args, stdin, got, want)
		}
		if got, want := state(t, dirs[1]), state(t, dirs[0]); got != want {
			t.Fatalf("%s %q with the input %q leaves\n%s\nwant\n%s", name, args, stdin, got, want)
		}
	}
}

// state returns the modes and the ACLs of the tree dir, as the kernel holds
// them.
func state(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			fmt.Fprintf(&b, "%s: %v\n", strings.TrimPrefix(p, dir), applet.ErrorText(err))
			return nil
		}
		info, err := d.Info()
		if err != nil {
			fmt.Fprintf(&b, "%s: %v\n", strings.TrimPrefix(p, dir), applet.ErrorText(err))
			return nil
		}
		fmt.Fprintf(&b, "%s %v", strings.TrimPrefix(p, dir), info.Mode())
		if info.Mode()&fs.ModeSymlink == 0 {
			for _, a := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
				buf := make([]byte, 4096)
				if n, err := syscall.Getxattr(p, a, buf); err == nil {
					fmt.Fprintf(&b, " %x", buf[:n])
				}
			}
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// reference runs the program name with the arguments args in the folder dir.
func reference(t *testing.T, dir, stdin, name string, args []string) answer {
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

// random gives the parts of a random command.
type random struct{ *rand.Rand }

// pick returns one of s.
func (r *random) pick(s ...string) string { return s[r.IntN(len(s))] }

// chance is true once in n times.
func (r *random) chance(n int) bool { return r.IntN(n) == 0 }

// entry returns an entry of an ACL, which is wrong at times. rights says
// whether it has rights.
func (r *random) entry(rights bool) string {
	s := ""
	if r.chance(4) {
		s = r.pick("d:", "default:", "d :")
	}
	switch r.IntN(6) {
	case 0:
		s += r.pick("u", "user", "g", "group") + r.pick(":", "::", ": ")
	case 1:
		s += r.pick("m", "mask", "o", "other") + r.pick(":", "::", "")
	default:
		s += r.pick("u:", "g:", "user:", "group:") + r.pick("0", "3", "4001", "40001", "40002", "root", "0x10", "-7", " 5")
		if rights || r.chance(5) {
			s += r.pick(":", ":", ":", " :", ": ")
		}
	}
	if rights {
		s += r.pick("r", "rw", "rwx", "x", "-", "---", "rX", "X", "wX", "7", "0", "5", "02", "r-x", "--x", "rwX", "-w")
	}
	if r.chance(40) {
		i := r.IntN(len(s) + 1)
		s = s[:i] + r.pick(",", ":", " ", "q", "r", "8", "#", "\\", "\t") + s[i:]
	}
	if r.chance(40) {
		s = s[:r.IntN(len(s)+1)]
	}
	return s
}

// acl returns some entries with commas between them.
func (r *random) acl(rights bool) string {
	n := 1 + r.IntN(4)
	parts := make([]string, n)
	for i := range parts {
		parts[i] = r.entry(rights)
	}
	return strings.Join(parts, r.pick(",", ",", ",", ",", " ,"))
}

// operand returns the name of a file.
func (r *random) operand() string {
	return r.pick("f", "g", "d", "d", "d/e", "d/x", "l", "ld", "d/", "ld/", "no", "f/", "d/a b", "./d")
}

// set returns the arguments of setfacl.
func (r *random) set() []string {
	var args []string
	for range 1 + r.IntN(4) {
		switch r.IntN(12) {
		case 0:
			args = append(args, "-b")
		case 1:
			args = append(args, "-k")
		case 2:
			args = append(args, "-d")
		case 3:
			args = append(args, "-n")
		case 4:
			args = append(args, "--mask")
		case 5:
			args = append(args, "-x", r.acl(false))
		case 6:
			args = append(args, "--set", "u::"+r.pick("rwx", "rw")+",g::r,o::-,"+r.acl(true))
		case 7:
			args = append(args, r.pick("-R", "-L", "-P", "-RL", "-RP"))
		default:
			args = append(args, "-m", r.acl(true))
		}
	}
	if r.chance(3) {
		args = append(args, "--test")
	}
	args = append(args, r.operand())
	if r.chance(6) {
		args = append(args, r.operand(), "-m", r.acl(true), r.operand())
	}
	return args
}

// get returns the arguments of getfacl.
func (r *random) get() []string {
	var args []string
	for range r.IntN(4) {
		args = append(args, r.pick("-a", "-d", "-c", "-e", "-E", "-s", "-R", "-L", "-P", "-t", "-n", "-p", "-RL", "--one-file-system"))
	}
	return append(args, r.pick(r.operand(), "."), r.operand())
}

// lines returns the lines of a file with entries.
func (r *random) lines() string {
	var b strings.Builder
	rights := !r.chance(3)
	for range r.IntN(5) {
		b.WriteString(r.pick("", "", "", " ") + r.entry(rights) + r.pick("", "", "", " # x", "\t#effective:r--", " ") + "\n")
		if r.chance(8) {
			b.WriteString(r.pick("\n", "# x\n", "  \n", "\r\n"))
		}
	}
	return strings.TrimSuffix(b.String(), r.pick("\n", "", ""))
}

// dump returns a file for --restore.
func (r *random) dump() string {
	var b strings.Builder
	for range 1 + r.IntN(3) {
		name := r.operand()
		if name == "ld/" {
			// With -P, the reference follows this link, and hail does not.
			name = "ld"
		}
		b.WriteString(r.pick("# file: ", "# file: ", "# file: ", "#file:", "#  file: ") + strings.ReplaceAll(name, " ", r.pick(" ", `\040`)) + "\n")
		if r.chance(3) {
			b.WriteString(r.pick("# owner: "+strconv.Itoa(os.Getuid()), "# owner: nosuch", "# group: "+strconv.Itoa(os.Getgid()), "# x: y", "# x", "", "# owner:") + "\n")
		}
		if r.chance(2) {
			b.WriteString("# flags: " + r.pick("s--", "-s-", "--t", "sst", "---", "s-t", "s-", "-t-") + "\n")
		}
		b.WriteString("user::" + r.pick("rwx", "rw-") + "\ngroup::r-x\nother::r--\n")
		b.WriteString(r.lines() + "\n" + r.pick("\n", "\n", "\n", "\n", "", " \n", "# x\n\n"))
	}
	return b.String()
}
