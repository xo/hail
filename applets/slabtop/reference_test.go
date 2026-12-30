//go:build linux && !tinygo

package slabtop

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestReference compares slabtop with that of procps-ng 4.0.8 on random files.
// The reference reads each file in the place of /proc/slabinfo, in a mount
// namespace of its own.
func TestReference(t *testing.T) {
	version, err := exec.Command("slabtop", "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "slabtop from procps-ng 4.0.8" {
		t.Skip("slabtop of procps-ng 4.0.8 is not on PATH")
	}
	// One shell runs the reference on every file, and writes a line between
	// the outputs.
	const script = `for f in "$1"/*; do
	mount --bind "$f" /proc/slabinfo || exit 77
	timeout 10 slabtop -o $(cat "$2/${f##*/}") 2>&1
	echo "== $?"
	umount /proc/slabinfo
done`
	r := rand.New(rand.NewPCG(1, 3))
	files, flags := t.TempDir(), t.TempDir()
	type want struct {
		text string
		args []string
	}
	var runs []want
	for i := range 150 {
		w := want{text: randomFile(r)}
		if r.IntN(2) == 0 {
			w.args = append(w.args, "--human")
		}
		if r.IntN(3) > 0 {
			w.args = append(w.args, "-s", string("abclnopsuvAx"[r.IntN(12)]))
		}
		name := fmt.Sprintf("%04d", i)
		if err := os.WriteFile(filepath.Join(files, name), []byte(w.text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(flags, name), []byte(strings.Join(w.args, " ")), 0o600); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, w)
	}
	cmd := exec.Command("timeout", "60", "unshare", "-r", "-m", "sh", "-c", script, "sh", files, flags)
	cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("no mount namespace: %v: %s", err, &stderr)
	}
	rest := string(out)
	for _, w := range runs {
		i := strings.Index(rest, "== ")
		if i < 0 {
			t.Fatal("the reference gave too few outputs")
		}
		// hail writes 0.0% for nothing out of nothing.
		real := strings.ReplaceAll(rest[:i], "-nan%", "0.0%")
		status, after, _ := strings.Cut(rest[i+3:], "\n")
		rest = after
		got, errs, st := runText(t, &procs{text: w.text}, append([]string{"-o"}, w.args...)...)
		if got+errs != real || fmt.Sprint(st) != status {
			t.Fatalf("%q on\n%s\ngot %d\n%s%s\nwant %s\n%s", w.args, w.text, st, got, errs, status, real)
		}
	}
}

// randomFile returns a file of /proc/slabinfo. It is wrong at times.
func randomFile(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString(head)
	for i := range 1 + r.IntN(40) {
		num := func(bits int) uint32 { return uint32(r.Uint64N(1 << r.IntN(bits+1))) }
		objects := num(20) + 1
		active := objects
		if r.IntN(3) > 0 {
			active = r.Uint32N(objects + 1)
		}
		if r.IntN(12) == 0 {
			objects, active = 0, 0
		}
		slabs := num(16)
		fmt.Fprintf(&b, "%s-%d %d %d %d %d %d : tunables 0 0 0 : slabdata %d %d 0\n",
			[]string{"kmalloc", "Dentry", "dentry", "_x", "anon_vma"}[r.IntN(5)], i, active, objects, num(18), num(9), num(7), r.Uint32N(slabs+1), slabs)
	}
	s := b.String()
	if r.IntN(15) == 0 {
		s = s[:len(head)+r.IntN(len(s)-len(head))]
	}
	return s
}
