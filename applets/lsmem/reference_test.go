//go:build linux && !tinygo

package lsmem

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// needReference skips the test when the program lsmem on PATH is not the
// reference.
func needReference(t *testing.T) {
	t.Helper()
	if b, err := exec.Command("lsmem", "--version").Output(); err != nil || strings.TrimSpace(string(b)) != "lsmem from util-linux 2.42.4" {
		t.Skip("the program lsmem on PATH is not lsmem of util-linux 2.42.4")
	}
}

// compare runs lsmem and the reference with args.
func compare(t *testing.T, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lsmem", args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8"}
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); ctx.Err() != nil || cmd.ProcessState == nil {
		t.Fatalf("lsmem %q: %v", args, err)
	}
	if strings.Contains(errs.String(), "cannot allocate memory") {
		// lsmem drops the columns of a machine that can add memory, and
		// then fails to add a column after them.
		return
	}
	stdout, stderr, st := runLsmem(vfs.OS(), args...)
	if want := cmd.ProcessState.ExitCode(); stdout != out.String() || stderr != errs.String() || st != want {
		t.Errorf("lsmem %q: got status %d, %q\n%s\nwant status %d, %q\n%s", args, st, stderr, stdout, want, errs.String(), out.String())
	}
}

// TestReference compares lsmem with the reference on the memory of the host.
func TestReference(t *testing.T) {
	needReference(t)
	for _, args := range []string{"", "-a", "--output-all", "-b --output-all", "-J", "-r -S none", "-P -a", "--summary", "-o +NODE,ZONES"} {
		compare(t, strings.Fields(args)...)
	}
}

// TestRandom compares lsmem with the reference on random systems.
func TestRandom(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	needReference(t)
	r := rand.New(rand.NewPCG(287, 0))
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	columns := func() string {
		var list []string
		for range 1 + r.IntN(6) {
			list = append(list, pick("RANGE", "SIZE", "STATE", "REMOVABLE", "BLOCK", "NODE", "ZONES"))
		}
		return strings.Join(list, ",")
	}
	for i := range 100 {
		root := filepath.Join(t.TempDir(), "root")
		dir := filepath.Join(root, "sys/devices/system/memory")
		write := func(name, data string) {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("block_size_bytes", pick("8000000\n", "80000000\n", "40000000", "1000\n", "123456\n"))
		nodes := r.IntN(3)
		for n, block := 0, 0; n < 1+r.IntN(12); n++ {
			name := fmt.Sprintf("memory%d/", block)
			write(name+"state", pick("online\n", "online\n", "online", "offline\n", "going-offline\n", "odd\n"))
			write(name+"removable", pick("0\n", "1\n", "1\n", "2\n", ""))
			write(name+"valid_zones", pick("none\n", "Normal\n", "Normal\n", "Normal Movable\n", "Movable Normal\n", "DMA32\n", "Hail\n", "\n"))
			if nodes > 0 && r.IntN(8) > 0 {
				if err := os.Mkdir(filepath.Join(dir, name, fmt.Sprintf("node%d", r.IntN(nodes))), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			block += 1 + r.IntN(5)/4*r.IntN(1000)
		}
		for range 5 {
			args := []string{"-s", root}
			if r.IntN(2) == 0 {
				args = append(args, pick("-J", "-r", "-P", "-n"))
			}
			if r.IntN(2) == 0 {
				args = append(args, pick("-a", "-b", "--output-all", "--summary=always", "--summary=never"))
			}
			if r.IntN(2) == 0 {
				args = append(args, "-o", pick("", "+")+columns())
			}
			if r.IntN(3) == 0 {
				args = append(args, "-S", pick("none", columns()))
			}
			compare(t, args...)
		}
		if t.Failed() {
			t.Fatalf("stopped after the system %d", i)
		}
	}
}
