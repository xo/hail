package applet

import (
	"errors"
	"os"
	"os/user"
	"slices"
	"strconv"
	"testing"
)

// TestDarwinUsers compares the part Users with the package os/user, which
// asks the C library too, for the user of the test and its groups.
func TestDarwinUsers(t *testing.T) {
	u := systemUsers()
	want, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Skip(err)
	}
	usr, err := u.LookupUser("", os.Getuid(), true)
	if err != nil {
		t.Fatal(err)
	}
	if usr.Name != want.Username || usr.Home != want.HomeDir || strconv.Itoa(usr.GID) != want.Gid || usr.Shell == "" {
		t.Errorf("got %+v, want %+v", usr, want)
	}
	if byName, err := u.LookupUser(usr.Name, 0, false); err != nil || byName != usr {
		t.Errorf("by name: got %+v, %v, want %+v", byName, err, usr)
	}
	ids, err := want.GroupIds()
	if err != nil {
		t.Fatal(err)
	}
	groups, err := u.(GroupLister).UserGroups(usr.Name, usr.GID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if id != want.Gid && !slices.ContainsFunc(groups, func(g Group) bool { return strconv.Itoa(g.GID) == id }) {
			t.Errorf("the group %s is missing", id)
		}
	}
	for _, g := range groups {
		ref, err := user.LookupGroupId(strconv.Itoa(g.GID))
		if err != nil || ref.Name != g.Name {
			t.Errorf("group %d: got %q, want %+v, %v", g.GID, g.Name, ref, err)
		}
		if byName, err := u.LookupGroup(g.Name, 0, false); err != nil || byName.GID != g.GID {
			t.Errorf("group %s: got %+v, %v", g.Name, byName, err)
		}
	}
	if _, err := u.LookupUser("no-such-user", 0, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("no user: %v", err)
	}
	if _, err := u.LookupGroup("", 987654, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("no group: %v", err)
	}
}
