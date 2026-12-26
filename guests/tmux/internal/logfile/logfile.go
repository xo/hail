// Package logfile writes the log that the flag -v of tmux asks for.
package logfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// Log is the log of one process. Its zero value, and nil, write nothing. All
// methods can run at the same time.
type Log struct {
	mu    sync.Mutex
	level int
	dir   string
	file  *os.File
}

// New returns a log with a level, which is the number of flags -v. The file
// goes to dir.
func New(level int, dir string) *Log { return &Log{level: level, dir: dir} }

// Level returns the level.
func (l *Log) Level() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.level
}

// Open opens the file tmux-NAME-PID.log when the level is not 0. As tmux does,
// it writes no log when the file cannot open.
func (l *Log) Open(name string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open(name)
}

func (l *Log) open(name string) {
	if l.level == 0 {
		return
	}
	l.close()
	path := filepath.Join(l.dir, fmt.Sprintf("tmux-%s-%d.log", name, os.Getpid()))
	if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666); err == nil {
		l.file = f
	}
}

// CatchCrash makes the Go runtime write a crash of the process to the file too.
// A server has no terminal that could show it.
func (l *Log) CatchCrash() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = debug.SetCrashOutput(l.file, debug.CrashOptions{})
	}
}

// Toggle opens the log, or closes it when it is open.
func (l *Log) Toggle(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.level == 0 {
		l.level = 1
		l.open(name)
		l.write("log opened")
		return
	}
	l.write("log closed")
	l.level = 0
	l.close()
}

// Close closes the file.
func (l *Log) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.close()
}

func (l *Log) close() {
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

// Printf writes one line. It formats nothing when no file is open.
func (l *Log) Printf(format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.write(fmt.Sprintf(format, args...))
	}
}

func (l *Log) write(s string) {
	if l.file == nil {
		return
	}
	now := time.Now()
	_, _ = fmt.Fprintf(l.file, "%d.%06d %s\n", now.Unix(), now.Nanosecond()/1000, visible(s))
}

// visible writes a control character as an escape, so that one entry is one
// line.
func visible(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
