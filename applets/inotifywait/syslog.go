package inotifywait

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/xo/hail/applet"
)

// The priorities of the messages of -s: the facility user with the level info
// for a message about the run, and with the level err for an error.
const (
	infoPriority  = 1<<3 | 6
	errorPriority = 1<<3 | 3
)

// sysLog sends messages to the log of the system.
type sysLog struct {
	inv  *applet.Invocation
	conn io.WriteCloser
}

// logSockets holds the sockets of the log: of Linux, NetBSD and OpenBSD, of
// macOS, and of FreeBSD.
var logSockets = [...]string{"/dev/log", "/var/run/log", "/var/run/syslog"}

// openLog connects to the log of the system.
func openLog(ctx context.Context, inv *applet.Invocation) (*sysLog, error) {
	nw := inv.Host.Net
	if nw == nil {
		return nil, errors.ErrUnsupported
	}
	var first error
	for _, p := range logSockets {
		conn, err := nw.Dial(ctx, "unixgram", p)
		if err == nil {
			return &sysLog{inv: inv, conn: conn}, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// send sends the message msg with the priority pri. A log that takes no
// message has no other place for the error.
func (l *sysLog) send(pri int, msg string) {
	now := l.inv.Now().In(l.inv.Zone())
	_, _ = fmt.Fprintf(l.conn, "<%d>%s inotifywait[%d]: %s", pri, now.Format(time.Stamp), l.inv.PID(), msg)
}

// close closes the connection.
func (l *sysLog) close() {
	_ = l.conn.Close()
}
