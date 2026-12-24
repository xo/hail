package sshkey

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Forever is the end of a certificate that never ends.
const Forever = math.MaxUint64

// ParseDuration reads a length of time in seconds, such as 90, 1h30m or 2w,
// as convtime of OpenSSH does. A part of a second is left out.
func ParseDuration(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	total, seconds := 0.0, false
	for s != "" {
		n := len(s) - len(strings.TrimLeft(s, "0123456789."))
		v, err := strconv.ParseFloat(s[:n], 64)
		if n == 0 || err != nil {
			return 0, false
		}
		num, unit := s[:n], byte(0)
		if s = s[n:]; s != "" {
			unit, s = s[0], s[1:]
		}
		mul := 1.0
		switch unit {
		case 0, 's', 'S':
			if seconds {
				return 0, false
			}
			seconds = true
		case 'm', 'M':
			mul = 60
		case 'h', 'H':
			mul = 60 * 60
		case 'd', 'D':
			mul = 24 * 60 * 60
		case 'w', 'W':
			mul = 7 * 24 * 60 * 60
		default:
			return 0, false
		}
		if strings.Contains(num, ".") && (mul > 1 || strings.HasSuffix(num, ".")) {
			return 0, false
		}
		total += v * mul
	}
	if total > math.MaxInt32 {
		return 0, false
	}
	return int64(total), true
}

// FormatDuration returns the length of time sec in the short form of
// fmt_timeframe of OpenSSH, such as 01:30:00, 2d04h00m or 01w2d03h. The
// form has at most 8 characters, and a longer one loses its end.
func FormatDuration(sec uint64) string {
	m, s := sec/60, sec%60
	h, m := m/60, m%60
	d, h := h/24, h%24
	w, d := d/7, d%7
	var out string
	switch {
	case w > 0:
		out = fmt.Sprintf("%02dw%dd%02dh", w, d, h)
	case d > 0:
		out = fmt.Sprintf("%dd%02dh%02dm", d, h, m)
	default:
		out = fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return out[:min(len(out), 8)]
}

// ParseTime reads a time in the form YYYYMMDD, YYYYMMDDHHMM or
// YYYYMMDDHHMMSS in the zone loc, or in UTC after a Z or UTC at its end.
func ParseTime(s string, loc *time.Location) (uint64, bool) {
	switch {
	case len(s) > 1 && strings.EqualFold(s[len(s)-1:], "Z"):
		s, loc = s[:len(s)-1], time.UTC
	case len(s) > 3 && strings.EqualFold(s[len(s)-3:], "UTC"):
		s, loc = s[:len(s)-3], time.UTC
	}
	if len(s) != 8 && len(s) != 12 && len(s) != 14 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	t, err := time.ParseInLocation("20060102150405"[:len(s)], s, loc)
	if err != nil {
		return 0, false
	}
	return uint64(t.Unix()), true
}

// FormatTime returns the time t in the zone loc as OpenSSH prints it, such
// as 2026-12-25T10:00:00.
func FormatTime(t uint64, loc *time.Location) string {
	return time.Unix(int64(min(t, math.MaxInt64)), 0).In(loc).Format("2006-01-02T15:04:05")
}

// FormatValidity returns when a certificate from after to before is valid,
// as ssh-keygen -L prints it: "forever", "before TIME", "after TIME" or
// "from TIME to TIME".
func FormatValidity(after, before uint64, loc *time.Location) string {
	switch {
	case after == 0 && before == Forever:
		return "forever"
	case after == 0:
		return "before " + FormatTime(before, loc)
	case before == Forever:
		return "after " + FormatTime(after, loc)
	}
	return "from " + FormatTime(after, loc) + " to " + FormatTime(before, loc)
}
