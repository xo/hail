//go:build unix && !tinygo

package proc

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
)

// dropIDsHelper sets the real IDs of a process of root to 1 and the effective ones
// to id, drops the effective ones, and then tries to get them back in every way that
// the saved IDs allow.
func dropIDsHelper(arg string) int {
	id, err := strconv.Atoi(arg)
	if err != nil {
		return 2
	}
	if err := syscall.Setregid(1, id); err != nil {
		fmt.Println("setregid:", err)
		return 3
	}
	if err := syscall.Setreuid(1, id); err != nil {
		fmt.Println("setreuid:", err)
		return 3
	}
	fmt.Println(SetID(), os.Getuid(), os.Geteuid(), os.Getgid(), os.Getegid())
	if err := DropIDs(); err != nil {
		fmt.Println(err)
		return 3
	}
	fmt.Println(SetID(), os.Getuid(), os.Geteuid(), os.Getgid(), os.Getegid())
	for _, try := range []struct {
		name string
		f    func() error
	}{
		{"seteuid", func() error { return syscall.Setreuid(-1, id) }},
		{"setuid", func() error { return syscall.Setuid(id) }},
		{"setegid", func() error { return syscall.Setregid(-1, id) }},
		{"setgid", func() error { return syscall.Setgid(id) }},
	} {
		if err := try.f(); err == nil {
			fmt.Println(try.name, "gave the old ID back")
		}
	}
	return 0
}

// TestDropIDs checks that a process that drops its effective IDs cannot get them
// back from its saved IDs (D56). It needs root.
func TestDropIDs(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("the test needs root")
	}
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	for _, id := range []string{"0", "2"} {
		t.Run("effective ID "+id, func(t *testing.T) {
			var out bytes.Buffer
			cmd := exec.Command(self, helperArg, "dropids", id)
			cmd.Stdout, cmd.Stderr = &out, &out
			err := cmd.Run()
			if want := "true 1 " + id + " 1 " + id + "\nfalse 1 1 1 1\n"; err != nil || out.String() != want {
				t.Errorf("the process gives %q and %v, want %q", out.String(), err, want)
			}
		})
	}
}
