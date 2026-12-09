package ps

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/proc"
)

// align says how a column aligns its values.
type align uint8

const (
	right align = iota
	left
	// cut is left aligned, and a value past the width is cut.
	cut
)

// column is a kind of column of the output.
type column struct {
	header string
	width  int
	align  align
	value  func(r *row) string
	// key orders two rows for --sort. Without it, --sort orders by the
	// text of the value.
	key func(r *row) int64
}

// spec is a column of one listing: its kind, and the header and the width
// that the format gave it.
type spec struct {
	name   string
	col    *column
	header string
	width  int
}

// value returns the value of the column of s in the row r. In a listing
// of m or -m, the row of a process shows "-" in a column of a thread, and
// the row of a thread shows "-" in a column of its process.
func (s spec) value(r *row) string {
	switch {
	case r.kind == rowProcess && threadOnly(s.name), r.kind == rowThread && processOnly(s.name):
		return "-"
	}
	return s.col.value(r)
}

// processOnly reports whether the column name belongs to a whole process,
// so that the row of a thread of m or -m leaves it out.
func processOnly(name string) bool {
	switch name {
	case "pid", "tgid", "ppid", "pgid", "pgrp", "sid", "sess", "session", "tpgid", "nlwp", "thcount",
		"tty", "tt", "tname", "comm", "ucmd", "ucomm", "fname", "args", "cmd", "command",
		"pmem", "%mem", "vsz", "vsize", "rss", "rssize", "rsz", "sz", "trs", "drs":
		return true
	}
	return false
}

// threadOnly reports whether the column name belongs to a thread, so that
// the row of a process of m or -m leaves it out.
func threadOnly(name string) bool {
	switch name {
	case "lwp", "tid", "spid", "stat", "state", "s", "nice", "ni", "pri", "opri", "priority", "rtprio",
		"cls", "class", "policy", "psr", "wchan", "blocked", "ignored", "caught":
		return true
	}
	return false
}

// pidColumn returns a column of a process ID.
func pidColumn(header string, f func(r *row) int64) *column {
	return &column{header: header, width: 5, value: func(r *row) string { return strconv.FormatInt(f(r), 10) }, key: f}
}

// numColumn returns a column of a number.
func numColumn(header string, width int, f func(r *row) int64) *column {
	return &column{header: header, width: width, value: func(r *row) string { return strconv.FormatInt(f(r), 10) }, key: f}
}

// textColumn returns a column of a text.
func textColumn(header string, width int, a align, f func(r *row) string) *column {
	return &column{header: header, width: width, align: a, value: f}
}

// field returns a function that gives the field n of stat.
func field(n int) func(r *row) int64 {
	return func(r *row) int64 { return r.p.Field(n) }
}

// sortColumn returns the column of the key name of a sort. A sort knows
// some keys that no format knows.
func sortColumn(name string) *column {
	switch name {
	case "utime", "cutime", "cstime", "cmin_flt", "cmaj_flt":
		n := map[string]int{"utime": proc.FieldUtime, "cutime": proc.FieldCutime, "cstime": proc.FieldCstime,
			"cmin_flt": proc.FieldMinFlt + 1, "cmaj_flt": proc.FieldMajFlt + 1}[name]
		return numColumn("", 0, field(n))
	case "resident":
		return numColumn("", 0, func(r *row) int64 { return r.rss() })
	case "share":
		return numColumn("", 0, func(r *row) int64 { return r.statusKB("RssFile") + r.statusKB("RssShmem") })
	}
	return findColumn(name)
}

// findColumn returns the kind of column name, or nil.
func findColumn(name string) *column {
	stat := func(n int) func(r *row) int64 { return field(n) }
	switch name {
	case "pid", "tgid":
		return pidColumn(map[string]string{"pid": "PID", "tgid": "TGID"}[name], func(r *row) int64 { return r.pid() })
	case "lwp", "tid", "spid":
		return pidColumn(strings.ToUpper(name), func(r *row) int64 {
			if r.p.TID != 0 {
				return int64(r.p.TID)
			}
			return int64(r.p.PID)
		})
	case "ppid":
		return pidColumn("PPID", stat(proc.FieldPPID))
	case "pgid", "pgrp":
		return pidColumn(strings.ToUpper(name), stat(proc.FieldPGRP))
	case "sid", "sess", "session":
		return pidColumn(map[string]string{"sid": "SID", "sess": "SESS", "session": "SESS"}[name], stat(proc.FieldSession))
	case "tpgid":
		return pidColumn("TPGID", stat(proc.FieldTPGID))
	case "nlwp":
		return numColumn("NLWP", 4, stat(proc.FieldThreads))
	case "thcount":
		return numColumn("THCNT", 5, stat(proc.FieldThreads))
	case "uid", "euid", "ruid", "suid", "fuid", "gid", "egid", "rgid", "sgid", "fgid":
		f := idFunc(name)
		return numColumn(strings.ToUpper(name), 5, func(r *row) int64 { return int64(f(r)) })
	case "user", "euser", "uname", "ruser", "suser", "fuser":
		f := idFunc(map[string]string{"user": "euid", "euser": "euid", "uname": "euid", "ruser": "ruid", "suser": "suid", "fuser": "fuid"}[name])
		header := strings.ToUpper(name)
		if name == "uname" {
			header = "USER"
		}
		c := textColumn(header, 8, left, func(r *row) string { return r.ps.userName(f(r)) })
		c.key = func(r *row) int64 { return int64(f(r)) }
		return c
	case "group", "egroup", "rgroup", "sgroup", "fgroup":
		f := idFunc(map[string]string{"group": "egid", "egroup": "egid", "rgroup": "rgid", "sgroup": "sgid", "fgroup": "fgid"}[name])
		return textColumn(strings.ToUpper(name), 8, left, func(r *row) string { return r.ps.groupName(f(r)) })
	case "tty", "tt", "tname":
		header := "TT"
		if name == "tname" {
			header = "TTY"
		}
		c := textColumn(header, 8, left, func(r *row) string { return proc.TTYName(r.p.Field(proc.FieldTTY)) })
		c.key = stat(proc.FieldTTY)
		return c
	case "time", "cputime":
		c := textColumn("TIME", 8, right, func(r *row) string { return clock(r.cpuTicks()/proc.Hz, true) })
		c.key = func(r *row) int64 { return r.cpuTicks() }
		return c
	case "bsdtime":
		c := textColumn("TIME", 6, right, func(r *row) string {
			s := r.cpuTicks() / proc.Hz
			return fmt.Sprintf("%d:%02d", s/60, s%60)
		})
		c.key = func(r *row) int64 { return r.cpuTicks() }
		return c
	case "times", "cputimes":
		return numColumn("TIME", 8, func(r *row) int64 { return r.cpuTicks() / proc.Hz })
	case "etime":
		c := textColumn("ELAPSED", 11, right, func(r *row) string { return clock(r.elapsed(), false) })
		c.key = func(r *row) int64 { return r.elapsed() }
		return c
	case "etimes":
		return numColumn("ELAPSED", 7, func(r *row) int64 { return r.elapsed() })
	case "stime", "start_time":
		header := "STIME"
		if name == "start_time" {
			header = "START"
		}
		c := textColumn(header, 5, right, func(r *row) string { return r.ps.startText(r.start(), "15:04", "Jan02", "2006") })
		c.key = stat(proc.FieldStart)
		return c
	case "start":
		c := textColumn("STARTED", 8, right, func(r *row) string { return r.ps.startText(r.start(), "15:04:05", "Jan 02", " 2006") })
		c.key = stat(proc.FieldStart)
		return c
	case "bsdstart":
		c := textColumn("START", 6, right, func(r *row) string { return r.ps.startText(r.start(), "15:04", "Jan 02", " 2006") })
		c.key = stat(proc.FieldStart)
		return c
	case "lstart":
		c := textColumn("STARTED", 24, right, func(r *row) string { return r.lstart() })
		c.key = stat(proc.FieldStart)
		return c
	case "comm", "ucmd", "ucomm":
		header := "COMMAND"
		if name == "ucmd" {
			header = "CMD"
		}
		return textColumn(header, 15, cut, func(r *row) string { return r.indent + r.p.Comm })
	case "fname":
		return textColumn("COMMAND", 8, cut, func(r *row) string { return r.p.Comm })
	case "args", "cmd", "command":
		header := "COMMAND"
		if name == "cmd" {
			header = "CMD"
		}
		return textColumn(header, 27, cut, func(r *row) string { return r.indent + r.args() })
	case "stat":
		return textColumn("STAT", 4, cut, func(r *row) string { return r.stat() })
	case "state", "s":
		return textColumn("S", 1, cut, func(r *row) string { return string(r.p.State()) })
	case "pcpu", "%cpu":
		c := textColumn("%CPU", 4, right, func(r *row) string { return tenths(r.pcpu()) })
		c.key = func(r *row) int64 { return r.pcpu() }
		return c
	case "c":
		// procps writes C in two places, so that it pays no debt of the
		// line.
		c := numColumn("C", 2, func(r *row) int64 { return min(r.pcpu()/10, 99) })
		c.value = func(r *row) string { return fmt.Sprintf("%2d", min(r.pcpu()/10, 99)) }
		return c
	case "pmem", "%mem":
		// procps writes the whole part in two places at least, so that
		// the column pays no debt of the line.
		c := textColumn("%MEM", 4, right, func(r *row) string { return fmt.Sprintf("%4s", tenths(r.pmem())) })
		c.key = func(r *row) int64 { return r.pmem() }
		return c
	case "vsz", "vsize":
		return numColumn("VSZ", 6, func(r *row) int64 { return r.p.Field(proc.FieldVSize) / 1024 })
	case "rss", "rssize", "rsz":
		header := "RSS"
		if name == "rsz" {
			header = "RSZ"
		}
		return numColumn(header, 5, func(r *row) int64 { return r.rss() })
	case "size":
		return numColumn("SIZE", 5, func(r *row) int64 { return r.size() })
	case "sz":
		return numColumn("SZ", 5, func(r *row) int64 { return r.p.Field(proc.FieldVSize) / (pageKB * 1024) })
	case "trs":
		return numColumn("TRS", 4, func(r *row) int64 { return r.trs() })
	case "drs":
		return numColumn("DRS", 5, func(r *row) int64 { return r.drs() })
	case "m_trs":
		return numColumn("TRS", 5, func(r *row) int64 { return r.trs() })
	case "m_drs":
		return numColumn("DRS", 5, func(r *row) int64 { return r.drs() })
	case "m_size":
		return numColumn("SIZE", 5, func(r *row) int64 { return r.p.Field(proc.FieldVSize) })
	case "m_swap", "m_share", "vm_lib", "m_dt":
		// procps 4.0.7 knows these columns, and writes "-" in each.
		dash := func(*row) string { return "-" }
		switch name {
		case "m_swap":
			return textColumn("SWAP", 5, right, dash)
		case "m_share":
			return textColumn("SHRD", 5, right, dash)
		case "vm_lib":
			return textColumn("LIB", 5, right, dash)
		}
		return textColumn("DT", 4, right, dash)
	case "majflt", "maj_flt":
		header := "MAJFLT"
		if name == "maj_flt" {
			header = "MAJFL"
		}
		return numColumn(header, 6, stat(proc.FieldMajFlt))
	case "minflt", "min_flt":
		header := "MINFLT"
		if name == "min_flt" {
			header = "MINFL"
		}
		return numColumn(header, 6, stat(proc.FieldMinFlt))
	case "nice", "ni":
		c := textColumn("NI", 3, right, func(r *row) string {
			if pol := r.policy(); pol != 0 && pol != 3 {
				return "-"
			}
			return strconv.FormatInt(r.p.Field(proc.FieldNice), 10)
		})
		c.key = stat(proc.FieldNice)
		return c
	case "pri":
		return numColumn("PRI", 3, func(r *row) int64 { return 39 - r.p.Field(proc.FieldPriority) })
	case "opri":
		return numColumn("PRI", 3, func(r *row) int64 { return 60 + r.p.Field(proc.FieldPriority) })
	case "priority":
		return numColumn("PRI", 3, stat(proc.FieldPriority))
	case "rtprio":
		return textColumn("RTPRIO", 6, right, func(r *row) string {
			if r.policy() == 0 {
				return "-"
			}
			return strconv.FormatInt(r.p.Field(proc.FieldRTPrio), 10)
		})
	case "cls", "class", "policy":
		header, a := "CLS", left
		switch name {
		case "policy":
			header = "POL"
		case "cls":
			a = right
		}
		return textColumn(header, 3, a, func(r *row) string { return policyName(r.p.Field(proc.FieldPolicy)) })
	case "psr":
		return numColumn("PSR", 3, stat(proc.FieldProcessor))
	case "f", "flags":
		return numColumn("F", 1, func(r *row) int64 { return r.p.Field(proc.FieldFlags) >> 6 & 5 })
	case "wchan":
		return textColumn("WCHAN", 6, cut, func(r *row) string { return r.wchan() })
	case "addr":
		return textColumn("ADDR", 4, right, func(*row) string { return "-" })
	case "addr_1":
		return textColumn("ADDR", 1, left, func(*row) string { return "-" })
	case "label":
		return textColumn("LABEL", 31, left, func(r *row) string { return r.label() })
	case "pending", "blocked", "ignored", "caught":
		line := map[string]string{"pending": "SigPnd", "blocked": "SigBlk", "ignored": "SigIgn", "caught": "SigCgt"}[name]
		return textColumn(strings.ToUpper(name), 16, right, func(r *row) string {
			v, _ := r.p.Status(line)
			return v
		})
	}
	return nil
}

// idFunc returns a function that gives the ID name of a process: euid,
// ruid, suid, fuid, or the same for groups.
func idFunc(name string) func(r *row) int {
	line, i := "Uid", 1
	if strings.HasSuffix(name, "gid") {
		line = "Gid"
	}
	switch name[0] {
	case 'r':
		i = 0
	case 's':
		i = 2
	case 'f':
		i = 3
	}
	return func(r *row) int { return r.p.IDs(line)[i] }
}

// clock returns the seconds s as [DD-]HH:MM:SS when hours is true, and as
// [[DD-]HH:]MM:SS otherwise.
func clock(s int64, hours bool) string {
	d, h, m := s/86400, s/3600%24, s/60%60
	s %= 60
	switch {
	case d > 0:
		return fmt.Sprintf("%d-%02d:%02d:%02d", d, h, m, s)
	case hours || h > 0:
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// tenths returns n tenths as a decimal number with one digit after the
// point, or without it past 99.9.
func tenths(n int64) string {
	if n > 999 {
		return strconv.FormatInt(n/10, 10)
	}
	return fmt.Sprintf("%d.%d", n/10, n%10)
}

// policyName returns the short name of the scheduling policy n.
func policyName(n int64) string {
	switch n {
	case 0:
		return "TS"
	case 1:
		return "FF"
	case 2:
		return "RR"
	case 3:
		return "B"
	case 5:
		return "IDL"
	case 6:
		return "DLN"
	}
	return "?"
}

// startText returns the time t in the form now that fits its age: within a
// day, within a year, or older.
func (ps *lister) startText(t time.Time, day, year, older string) string {
	age := ps.now.Sub(t)
	switch {
	case age < 24*time.Hour:
		return t.Format(day)
	case age < 365*24*time.Hour:
		return t.Format(year)
	}
	return t.Format(older)
}
