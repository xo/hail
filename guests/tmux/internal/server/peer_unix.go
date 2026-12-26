//go:build unix && !wasip2

package server

import (
	"os/user"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/imsg"
)

// peerUser returns the user at the other end of a connection, or -1 when the
// system does not say.
func peerUser(conn *imsg.Conn) (uid int, name string) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, ""
	}
	uid = -1
	if err := raw.Control(func(fd uintptr) { uid = socketUser(int(fd)) }); err != nil || uid < 0 {
		return -1, ""
	}
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		name = u.Username
	}
	return uid, name
}
