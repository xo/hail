package applet

import (
	"errors"
	"os"
	"os/user"
	"strings"
	"testing"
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
	if got := processUID(os.Getpid()); got != ids.UID {
		t.Errorf("the process has the user %d, want %d", got, ids.UID)
	}
}
