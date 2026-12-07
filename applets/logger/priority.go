package logger

import (
	"fmt"
	"strconv"
	"strings"
)

// facilities returns the names of the facilities of syslog and their codes,
// as syslog.h names them.
func facilities() map[string]int {
	return map[string]int{
		"kern": 0, "user": 1 << 3, "mail": 2 << 3, "daemon": 3 << 3, "auth": 4 << 3, "security": 4 << 3,
		"syslog": 5 << 3, "lpr": 6 << 3, "news": 7 << 3, "uucp": 8 << 3, "cron": 9 << 3,
		"authpriv": 10 << 3, "ftp": 11 << 3, "local0": 16 << 3, "local1": 17 << 3, "local2": 18 << 3,
		"local3": 19 << 3, "local4": 20 << 3, "local5": 21 << 3, "local6": 22 << 3, "local7": 23 << 3,
		"mark": 24 << 3,
	}
}

// levels returns the names of the levels of syslog. none is the internal
// value 0x10 of syslog.h, of which only the low bits count.
func levels() map[string]int {
	return map[string]int{
		"emerg": 0, "panic": 0, "alert": 1, "crit": 2, "err": 3, "error": 3, "warning": 4, "warn": 4,
		"notice": 5, "info": 6, "debug": 7, "none": 0x10,
	}
}

// priority reads the priority s of -p: FACILITY.LEVEL, or LEVEL with the
// facility user. A name or a number is allowed for each part. The facility
// kern turns into user, since only the kernel logs as kern.
func priority(s string, _ int) (int, error) {
	fac := 1 << 3
	lvl := s
	if f, l, ok := strings.Cut(s, "."); ok {
		code, found := lookup(f, facilities(), func(n int) bool {
			_, known := codeName(n)
			return n&7 == 0 && known
		})
		if !found {
			return 0, fmt.Errorf("unknown facility name: %s", f)
		}
		if code != 0 {
			fac = code
		}
		lvl = l
	}
	code, found := lookup(lvl, levels(), func(n int) bool { return n <= 7 })
	if !found {
		return 0, fmt.Errorf("unknown priority name: %s", lvl)
	}
	return fac | code&7, nil
}

// lookup finds the name s in names, without regard to case, or reads it as
// a number in base 10 that valid allows.
func lookup(s string, names map[string]int, valid func(int) bool) (int, bool) {
	if code, ok := names[strings.ToLower(s)]; ok {
		return code, true
	}
	if s == "" || strings.TrimLeft(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || !valid(n) {
		return 0, false
	}
	return n, true
}

// codeName returns a name of the facility code, and whether it has one.
func codeName(code int) (string, bool) {
	for name, c := range facilities() {
		if c == code {
			return name, true
		}
	}
	return "", false
}
