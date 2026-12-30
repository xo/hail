package ipc

import (
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/scenetest"
)

// sceneIPC is the part IPC of the systems in testdata. The numbers of a
// semaphore come from its place in the set, as shim.c of package scenetest
// gives them to the reference.
type sceneIPC struct{ fakeIPC }

func (sceneIPC) Semaphore(_, num int) (applet.Semaphore, error) {
	return applet.Semaphore{Value: num, NCount: 10 + num, ZCount: 20 + num, PID: 100 + num}, nil
}

// QueueMessages returns 2 for the queue /first.
func (sceneIPC) QueueMessages(name string) (int64, error) {
	if name == "/first" {
		return 2, nil
	}
	return 0, nil
}

func (sceneIPC) MakeQueue(string, uint32) error { return nil }

// lsipcSuite runs lsipc on the systems in testdata.
var lsipcSuite = &scenetest.Suite{
	Cmd: Lsipc, Version: "lsipc from util-linux 2.42.4",
	Cases: "lsipc.yaml", Answers: "lsipc_golden.yaml",
	Host: func(h *applet.Host) { h.IPC = &sceneIPC{} },
}

// TestLsipcGolden compares the answers to testdata/lsipc.yaml with those of
// lsipc of util-linux. The flag -record records them.
func TestLsipcGolden(t *testing.T) { lsipcSuite.Golden(t) }

// TestLsipcDiffers checks what lsipc of hail does in another way than the
// reference. docs/APPLETS.md lists each difference.
func TestLsipcDiffers(t *testing.T) {
	tests := []struct {
		name, tree, args, want string
		status                 int
	}{
		{"the permissions of a queue as a number", "objects", "-q -P -r --noheadings -o ID,PERMS", "0 0640\n32769 0666", 0},
		{"the group of the creator of a segment", "groups", "-m -r --noheadings -o CUID,CGID", "1000 100", 0},
		{"the name of a table without a row", "none", "-m -J", "{\n   \"sharedmemory\": [\n\n   ]\n}", 0},
		{"a semaphore that is not there", "objects", "-S -N none", "lsipc: semaphore none not found", 0},
		{"an object of System V for a column of POSIX", "objects", "-M -o KEY", "lsipc: column KEY does not apply to the specified IPC", 1},
		{"the columns of a POSIX queue", "objects", "-Q -r --noheadings -o USEDBYTES,MSGS", "129B 2\n4K 0", 0},
		{"two kinds", "objects", "-m -M", "lsipc: options --shmems and --posix-shmems cannot be combined", 1},
		{"an empty list of columns", "objects", "-m -o ", "lsipc: failed to parse the list of columns ''", 1},
		{"a control character in a command line", "objects", "-m -i 52 -c -o COMMAND", "Creator command:                    a\\x1b[1m with blank                 ", 0},
		{"a time that is wider than the others on a narrow terminal", "times", "-m -o COMMAND,CTIME", "COMMAND      CTIME\nsleep 1      09:50\na\\x1b[1 2023-Nov14", 0},
	}
	for _, tt := range tests {
		var s *scenetest.System
		var env []string
		switch tt.tree {
		case "groups":
			s = scenetest.Parse(t, "-- proc/sysvipc/shm --\nkey shmid perms size cpid lpid nattch uid gid cuid cgid atime dtime ctime\n"+
				"1 2 600 10 1 1 0 0 0 1000 100 0 0 0\n-- end --\n")
		case "times":
			s = scenetest.Parse(t, "-- proc/sysvipc/shm --\nkey shmid perms size cpid lpid nattch uid gid cuid cgid atime dtime ctime\n"+
				"1 2 600 10 100 1 0 0 0 0 0 0 0 1798624222\n2 3 600 10 101 1 0 0 0 0 0 0 0 1700000000\n-- end --\n"+
				"proc/100/cmdline = 73 6c 65 65 70 00 31 30 30 00\nproc/101/cmdline = 61 1b 5b 31 6d 00 77 69 74 68\n")
			env = []string{"HAIL_COLS=18", "HAIL_NOW=1798624800"}
		default:
			s = scenetest.Read(t, tt.tree)
		}
		a := lsipcSuite.Run(t, s, env, strings.Split("lsipc "+tt.args, " "))
		if got := strings.Join(append(a.Stdout, a.Stderr...), "\n"); got != tt.want || a.Status != tt.status {
			t.Errorf("%s: got %q with the status %d, want %q", tt.name, got, a.Status, tt.want)
		}
	}
}
