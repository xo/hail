package server

import "github.com/xo/hail/guests/tmux/internal/imsg"

// peerGroup returns the group of the program at the other end of a connection,
// or -1 when the system does not say.
func peerGroup(conn *imsg.Conn) int {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1
	}
	gid := -1
	if raw.Control(func(fd uintptr) { gid = socketGroup(int(fd)) }) != nil {
		return -1
	}
	return gid
}
