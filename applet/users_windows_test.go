package applet

import (
	"errors"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// TestWindowsUsers compares the part Users with the package os/user for the
// user of the test.
func TestWindowsUsers(t *testing.T) {
	want, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	u := systemUsers()
	ids, err := u.IDs()
	if err != nil {
		t.Fatal(err)
	}
	if ids.UID <= 0 || ids.GID <= 0 || len(ids.Groups) == 0 {
		t.Errorf("got the IDs %+v", ids)
	}
	usr, err := u.LookupUser("", ids.UID, true)
	if err != nil {
		t.Fatal(err)
	}
	name := want.Username[strings.LastIndexByte(want.Username, '\\')+1:]
	if !strings.EqualFold(usr.Name, name) || usr.GID != ids.GID || !strings.HasPrefix(usr.Home, "/") {
		t.Errorf("got %+v, want the name %s and the group %d", usr, name, ids.GID)
	}
	if byName, err := u.LookupUser(strings.ToUpper(name), 0, false); err != nil || byName != usr {
		t.Errorf("by name: got %+v, %v, want %+v", byName, err, usr)
	}
	for _, id := range ids.Groups {
		if g, err := u.LookupGroup("", id, true); err != nil || g.GID != id || g.Name == "" {
			t.Errorf("group %d: got %+v, %v", id, g, err)
		}
	}
	for id, name := range map[int]string{18: "SYSTEM", 544: "Administrators"} {
		// Another language gives other names, so only the number counts.
		g, err := u.LookupGroup("", id, true)
		if err != nil || g.GID != id {
			t.Errorf("%s: got %+v, %v", name, g, err)
		}
	}
	if _, err := u.LookupUser("no-such-user", 0, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("no user: %v", err)
	}
	if _, err := u.LookupUser("", noID, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("no number: %v", err)
	}
	if got, name := newProcAccounts().of(os.Getpid()); got != ids.UID || name != "" {
		t.Errorf("the process has the user %d %q, want %d", got, name, ids.UID)
	}
}

// TestWindowsAccounts checks the users of the processes of the system. Each
// process whose token opens has a number or a name. An administrator can open
// the token of a service.
func TestWindowsAccounts(t *testing.T) {
	infos, err := windowsSource{}.list()
	if err != nil {
		t.Fatal(err)
	}
	services := 0
	for _, p := range infos {
		t.Logf("%6d %-30s %7d %s", p.pid, p.comm, p.uids[0], p.user)
		if p.uids[0] == noID && p.user == "" && processSID(p.pid) != nil {
			t.Errorf("%s (%d) has no user", p.comm, p.pid)
		}
		if p.pid == windowsSystem && p.uids[0] != sidLocalSystem {
			t.Errorf("the kernel has the user %d, want %d", p.uids[0], sidLocalSystem)
		}
		if p.comm == "svchost.exe" && p.uids[0] == sidLocalSystem {
			services++
		}
	}
	if windows.GetCurrentProcessToken().IsElevated() && services == 0 {
		t.Error("no service has the user SYSTEM")
	}
}

// TestWindowsPriority sets the lowest nice value on a child.
func TestWindowsPriority(t *testing.T) {
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	for _, tt := range [][2]int{{-20, -15}, {5, 10}, {0, 0}} {
		if err := (systemPriority{}).SetPriority(PrioProcess, cmd.Process.Pid, tt[0]); err != nil {
			t.Fatal(err)
		}
		if got, err := (systemPriority{}).Priority(PrioProcess, cmd.Process.Pid); err != nil || got != tt[1] {
			t.Errorf("nice %d: got %d, %v, want %d", tt[0], got, err, tt[1])
		}
	}
}
