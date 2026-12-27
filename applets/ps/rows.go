package ps

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/proc"
)

// The fields of stat that only ps reads.
const (
	fieldStartCode = 26
	fieldEndCode   = 27
)

// cpuTicks returns the time that the process ran, in clock ticks.
func (r *row) cpuTicks() int64 {
	return r.p.Field(proc.FieldUtime) + r.p.Field(proc.FieldStime)
}

// elapsed returns the seconds since the process started.
func (r *row) elapsed() int64 {
	return max(int64(r.ps.uptime)-r.p.Field(proc.FieldStart)/proc.Hz, 0)
}

// start returns the time at which the process started.
func (r *row) start() time.Time {
	return time.Unix(r.ps.btime+r.p.Field(proc.FieldStart)/proc.Hz, 0).In(r.ps.loc)
}

// args returns the command line of the process, or its name in brackets
// when it has none, as a kernel thread has none. Empty arguments at the
// end are left out. A newline is a space, and another byte that does not
// print is a "?".
func (r *row) args() string {
	a := r.p.Cmdline()
	for len(a) > 0 && a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	switch {
	case len(a) == 0:
		return "[" + r.p.Comm + "]"
	case r.ps.comName:
		return r.p.Comm
	}
	s := []byte(strings.Join(a, " "))
	for i, c := range s {
		switch {
		case c == '\n':
			s[i] = ' '
		case c < ' ' || c == 0x7f:
			s[i] = '?'
		}
	}
	return string(s)
}

// stat returns the state of the process and its marks: "<" for a high
// priority, "N" for a low one, "L" for locked pages, "s" for the leader
// of a session, "l" for more than one thread and "+" for the group in the
// foreground of its terminal.
func (r *row) stat() string {
	b := []byte{r.p.State()}
	switch nice := r.p.Field(proc.FieldNice); {
	case nice < 0:
		b = append(b, '<')
	case nice > 0:
		b = append(b, 'N')
	}
	if v, ok := r.p.Status("VmLck"); ok && strings.Fields(v)[0] != "0" {
		b = append(b, 'L')
	}
	if r.p.Field(proc.FieldSession) == int64(r.p.PID) {
		b = append(b, 's')
	}
	if r.p.Field(proc.FieldThreads) > 1 {
		b = append(b, 'l')
	}
	if r.p.Field(proc.FieldPGRP) == r.p.Field(proc.FieldTPGID) {
		b = append(b, '+')
	}
	return string(b)
}

// pcpu returns the share of a processor that the process used since it
// started, in tenths of a percent.
func (r *row) pcpu() int64 {
	s := r.ps.uptime - float64(r.p.Field(proc.FieldStart))/proc.Hz
	if s <= 0 {
		return 0
	}
	return int64(float64(r.cpuTicks()*1000/proc.Hz) / s)
}

// label returns the security label of the process, or "-" when it has
// none.
func (r *row) label() string {
	buf, err := r.ps.inv.Host.Procs.ReadFile(r.p.PID, r.p.Path("attr/current"))
	s := strings.TrimRight(string(buf), "\x00\n")
	if err != nil || s == "" {
		return "-"
	}
	return s
}

// pmem returns the share of the memory that the process holds, in tenths
// of a percent.
func (r *row) pmem() int64 {
	if r.ps.memTotal <= 0 {
		return 0
	}
	return r.rss() * 1000 / r.ps.memTotal
}

// rss returns the resident memory of the process in kilobytes: VmRSS of
// status, or the field of stat when status has no VmRSS.
func (r *row) rss() int64 {
	if v, ok := r.p.Status("VmRSS"); ok {
		if n, err := strconv.ParseInt(strings.TrimSuffix(v, " kB"), 10, 64); err == nil {
			return n
		}
	}
	return r.p.Field(proc.FieldRSS) * pageKB
}

// code returns the size of the text of the process in bytes.
func (r *row) code() int64 {
	return max(r.p.Field(fieldEndCode)-r.p.Field(fieldStartCode), 0)
}

// size returns the memory that the process would need in swap to write
// every page it can write, in kilobytes: VmData and VmStk of status.
func (r *row) size() int64 {
	return r.statusKB("VmData") + r.statusKB("VmStk")
}

// statusKB returns the size name of status in kilobytes, or 0.
func (r *row) statusKB(name string) int64 {
	v, _ := r.p.Status(name)
	n, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(v, " kB")), 10, 64)
	return n
}

// drs returns the size of the memory of the process past its text, in
// kilobytes.
func (r *row) drs() int64 {
	return (r.p.Field(proc.FieldVSize) - r.code()) / 1024
}

// trs returns the size of the text of the process, in kilobytes.
func (r *row) trs() int64 {
	return r.code() / 1024
}

// policy returns the scheduling policy of the process.
func (r *row) policy() int64 {
	return r.p.Field(proc.FieldPolicy)
}

// wchan returns the name of the function of the kernel that the process
// waits in, or "-" when it does not wait.
func (r *row) wchan() string {
	buf, err := r.ps.inv.Host.Procs.ReadFile(r.p.PID, r.p.Path("wchan"))
	s := strings.TrimSpace(string(buf))
	if err != nil || s == "" || s == "0" {
		return "-"
	}
	return s
}

// userName returns the name of the user uid of the process, or its number
// when it has no name.
func (r *row) userName(uid int) string {
	ps := r.ps
	if uid < 0 {
		// Not every user of Windows has a number.
		return proc.Account(ps.inv.Host.Procs, r.p.PID)
	}
	if s, ok := ps.users[uid]; ok {
		return s
	}
	if ps.users == nil {
		ps.users = make(map[int]string)
	}
	s := strconv.Itoa(uid)
	if users := ps.inv.Host.Users; users != nil {
		if u, err := users.LookupUser("", uid, true); err == nil {
			s = u.Name
		}
	}
	ps.users[uid] = s
	return s
}

// groupName returns the name of the group gid, or its number when it has
// none.
func (ps *lister) groupName(gid int) string {
	if s, ok := ps.groups[gid]; ok {
		return s
	}
	if ps.groups == nil {
		ps.groups = make(map[int]string)
	}
	s := strconv.Itoa(gid)
	if users := ps.inv.Host.Users; users != nil {
		if g, err := users.LookupGroup("", gid, true); err == nil {
			s = g.Name
		}
	}
	ps.groups[gid] = s
	return s
}

// maxDate is the size of the buffer that procps gives strftime for the
// column lstart. A date of this size or more shows as nothing.
const maxDate = 240

// lstart returns the start time of r for the column lstart: in the format
// of -D, or as ctime writes it.
func (r *row) lstart() string {
	t := r.start()
	if r.ps.dateFormat == "" {
		return t.Format("Mon Jan _2 15:04:05 2006")
	}
	w := &limitWriter{n: maxDate - 1}
	if err := date.Format(context.Background(), w, t, r.ps.dateFormat); err != nil {
		return ""
	}
	return w.b.String()
}

// errLimit is the error of a limitWriter that is full.
var errLimit = errors.New("date too long")

// limitWriter holds at most n bytes, and fails past them.
type limitWriter struct {
	b strings.Builder
	n int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.b.Len()+len(p) > w.n {
		return 0, errLimit
	}
	return w.b.Write(p)
}
