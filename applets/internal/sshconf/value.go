package sshconf

import (
	"strconv"
	"strings"
	"time"
)

// ParseBool reads the words of a flag: yes, true, no and false.
func ParseBool(s string) (on, ok bool) {
	switch strings.ToLower(s) {
	case "yes", "true":
		return true, true
	case "no", "false":
		return false, true
	}
	return false, false
}

// maxSeconds is the longest time that ParseTime gives, as in OpenSSH.
const maxSeconds = 1<<31 - 1

// ParseTime reads a time such as "90", "10m" or "1h30m", in the units s, m,
// h, d and w of upper or lower case. "none" is not a time here.
func ParseTime(s string) (time.Duration, bool) {
	if s == "" {
		return 0, false
	}
	var total int64
	for s != "" {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		n, err := strconv.ParseInt(s[:i], 10, 32)
		if err != nil {
			return 0, false
		}
		unit := int64(1)
		s = s[i:]
		if s != "" {
			switch s[0] {
			case 's', 'S':
			case 'm', 'M':
				unit = 60
			case 'h', 'H':
				unit = 60 * 60
			case 'd', 'D':
				unit = 24 * 60 * 60
			case 'w', 'W':
				unit = 7 * 24 * 60 * 60
			default:
				return 0, false
			}
			s = s[1:]
		}
		if total += n * unit; total > maxSeconds {
			return 0, false
		}
	}
	return time.Duration(total) * time.Second, true
}

// Criteria reads the words of a line Match as pairs of a name in lower case
// and a value, which "=" or a blank separates. The names all, canonical and
// final have no value. A '!' before a name stays in the name.
func Criteria(words []string) ([][2]string, bool) {
	var out [][2]string
	for i := 0; i < len(words); i++ {
		name, value, found := strings.Cut(words[i], "=")
		name = strings.ToLower(name)
		switch strings.TrimPrefix(name, "!") {
		case "all", "canonical", "final", "invalid-user":
			if found {
				return nil, false
			}
			out = append(out, [2]string{name, ""})
			continue
		}
		if !found {
			if i++; i >= len(words) {
				return nil, false
			}
			value = words[i]
		}
		if value == "" {
			return nil, false
		}
		out = append(out, [2]string{name, value})
	}
	return out, len(out) > 0
}
