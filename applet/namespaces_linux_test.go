//go:build linux && !wasip2

package applet

import (
	"fmt"
	"os"
	"testing"
)

// TestNamespaces describes the namespaces of the test, and compares them with
// the links of /proc.
func TestNamespaces(t *testing.T) {
	part := hostNamespaces()
	for name, kind := range map[string]NamespaceKind{
		"mnt": MountNamespace, "net": NetNamespace, "pid": PIDNamespace, "uts": UTSNamespace, "ipc": IPCNamespace, "user": UserNamespace,
		"cgroup": CgroupNamespace, "time": TimeNamespace,
	} {
		link, err := os.Readlink("/proc/self/ns/" + name)
		if err != nil {
			t.Logf("no namespace %s: %v", name, err)
			continue
		}
		f, err := os.Open("/proc/self/ns/" + name)
		if err != nil {
			t.Fatal(err)
		}
		n, err := part.Namespace(f)
		_ = f.Close()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := fmt.Sprintf("%s:[%d]", name, n.ID); n.Kind != kind || got != link {
			t.Errorf("got the kind %d and %s, want %d and %s", n.Kind, got, kind, link)
		}
		if n.Kind == UserNamespace && n.Owner != n.Parent {
			t.Error("the owner of a user namespace is not its parent")
		}
	}
}

// TestNotNamespace gives files that are no namespaces.
func TestNotNamespace(t *testing.T) {
	part := hostNamespaces()
	f, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n, err := part.Namespace(f); err == nil {
		t.Errorf("/dev/null: got %+v", n)
	}
	if n, err := part.Namespace("no file"); err == nil {
		t.Errorf("a string: got %+v", n)
	}
	if n, err := part.SocketNamespace(os.Getpid(), int(f.Fd())); err == nil {
		t.Errorf("a socket that is none: got %+v", n)
	}
}
