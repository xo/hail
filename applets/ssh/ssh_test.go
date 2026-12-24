package ssh

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// oneUser is a database with one user, whose home directory is not there.
type oneUser struct {
	applet.Users
}

func (oneUser) IDs() (applet.IDs, error) {
	return applet.IDs{UID: 1000, EUID: 1000, GID: 1000, EGID: 1000}, nil
}

func (oneUser) LookupUser(name string, id int, byID bool) (applet.User, error) {
	if byID && id != 1000 || !byID && name != "me" {
		return applet.User{}, applet.ErrNotFound
	}
	return applet.User{Name: "me", UID: 1000, GID: 1000, Home: "/home/me", Shell: "/bin/sh"}, nil
}

// TestGolden runs the cases of ssh and compares the answers with OpenSSH.
func TestGolden(t *testing.T) {
	applettest.Golden(t, &applet.Command{Name: "ssh", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		inv.Host.Users = oneUser{inv.Host.Users}
		return Ssh.Run(ctx, inv)
	}})
}

// noIDs is a database of users as on Windows, which has no IDs of Unix.
type noIDs struct{ applet.Users }

func (noIDs) IDs() (applet.IDs, error) {
	return applet.IDs{}, fmt.Errorf("ids: %w", errors.ErrUnsupported)
}

// TestNoIDs checks that a system without IDs of Unix takes the user from the
// environment.
func TestNoIDs(t *testing.T) {
	for _, env := range []applet.Environ{{"HOME=/h", "USER=me"}, {"HOME=/h", "USERNAME=me"}} {
		c, err := newConfig(&applet.Invocation{Env: env, Host: applet.Host{Users: noIDs{}}}, "host")
		if err != nil {
			t.Fatal(err)
		}
		if c.me != "me" || c.home != "/h" || c.uid != -1 {
			t.Errorf("%v gave the user %q, %q, %d", env, c.me, c.home, c.uid)
		}
	}
}
