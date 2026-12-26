//go:build unix

package server

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/imsg"
)

func TestPeer(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	server, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	conn := imsg.NewConn(server)
	defer func() { _ = conn.Close() }()
	if uid, _ := peerUser(conn); uid != os.Geteuid() {
		t.Errorf("the user is %d, want %d", uid, os.Geteuid())
	}
	if gid := peerGroup(conn); gid != os.Getegid() {
		t.Errorf("the group is %d, want %d", gid, os.Getegid())
	}
}
