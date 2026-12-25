package interp

import (
	"os/user"
	"testing"
)

// TestUserOfOpenDirectory checks that the shell finds the home directory and
// the name of a user that macOS keeps in Open Directory, and not in
// /etc/passwd.
func TestUserOfOpenDirectory(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	s := New(Config{Name: "hail"})
	if home, ok := s.Home(u.Username); !ok || home != u.HomeDir {
		t.Errorf("~%s is %q, %v, want %q", u.Username, home, ok, u.HomeDir)
	}
	if name := s.promptUser(); name != u.Username {
		t.Errorf(`\u is %q, want %q`, name, u.Username)
	}
	if home, ok := s.Home("no-such-user"); ok {
		t.Errorf("a user that is not there has the home %q", home)
	}
}
