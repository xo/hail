package sshd

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/applet"
)

// facilityNames holds the names of SyslogFacility, and facilities their
// numbers in the same order.
var (
	facilityNames = []string{
		"daemon", "user", "auth", "authpriv", "local0", "local1", "local2", "local3",
		"local4", "local5", "local6", "local7",
	}
	facilities = []int{3, 1, 4, 10, 16, 17, 18, 19, 20, 21, 22, 23}
)

// The levels of the log.
const (
	levelQuiet = iota
	levelFatal
	levelError
	levelInfo
	levelVerbose
	levelDebug
)

// levels gives the level that each word of LogLevel names.
var levels = map[string]int{
	"quiet": levelQuiet, "fatal": levelFatal, "error": levelError, "info": levelInfo, "verbose": levelVerbose,
	"debug": levelDebug, "debug1": levelDebug, "debug2": levelDebug, "debug3": levelDebug,
}

// priorities gives the priority of syslog of each level.
var priorities = map[int]int{levelFatal: 2, levelError: 3, levelInfo: 6, levelVerbose: 6, levelDebug: 7}

// logger writes the log of the server, to a file or to syslog. No caller
// gives it a key, a password or the value of a variable.
type logger struct {
	inv      *applet.Invocation
	level    int
	facility int

	mu  sync.Mutex
	out io.Writer // nil for syslog
}

// logf writes a line to the log when its level allows.
func (l *logger) logf(ctx context.Context, level int, format string, args ...any) {
	if level > l.level {
		return
	}
	text := clean(fmt.Sprintf(format, args...))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.out != nil {
		prefix := ""
		if level == levelDebug {
			prefix = "debug1: "
		}
		_, _ = io.WriteString(l.out, prefix+text+"\r\n")
		return
	}
	nw := l.inv.Host.Net
	if nw == nil {
		return
	}
	conn, err := nw.Dial(ctx, "unixgram", "/dev/log")
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "<%d>%s sshd[%d]: %s", l.facility<<3|priorities[level],
		l.inv.Now().In(l.inv.Zone()).Format("Jan _2 15:04:05"), l.inv.PID(), text)
}

// clean writes each control character of s as an escape, so that a client
// cannot write a line of the log or change a terminal.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < ' ' || r >= 0x7f && r < 0xa0 || r == 0xfffd {
			q := strconv.QuoteRuneToASCII(r)
			b.WriteString(q[1 : len(q)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
