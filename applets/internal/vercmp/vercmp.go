// Package vercmp compares names as versions, as sort -V and ls -v do, by
// the rules that the manual of GNU coreutils gives for version sort, which
// come from the version order of Debian. No code of GNU is in it. It holds
// the comparison of applets/sort, so that ls shares it.
package vercmp

import "bytes"

// Compare compares a and b as versions, and returns a negative number, 0
// or a positive number. A suffix such as ".tar.gz" counts only when the
// rest is equal. "." and ".." come first, then the names that start with
// a point.
func Compare(a, b []byte) int {
	if bytes.Equal(a, b) {
		return 0
	}
	switch {
	case len(a) == 0:
		return -1
	case len(b) == 0:
		return 1
	}
	// "." and ".." come first, then the hidden names.
	if r := dots(a) - dots(b); r != 0 {
		return r
	}
	if da, db := a[0] == '.', b[0] == '.'; da != db {
		if da {
			return -1
		}
		return 1
	}
	if a[0] == '.' {
		a, b = a[1:], b[1:]
	}
	pa, pb := prefixLen(a), prefixLen(b)
	r := verrevcmp(a[:pa], b[:pb])
	if r != 0 || pa == len(a) && pb == len(b) {
		return r
	}
	return verrevcmp(a, b)
}

// dots returns 1 for ".", 2 for "..", and 3 for any other name.
func dots(s []byte) int {
	switch string(s) {
	case ".":
		return 1
	case "..":
		return 2
	}
	return 3
}

// prefixLen returns the length of s without its suffix: the longest end of
// s that matches (\.[A-Za-z~][A-Za-z0-9~]*)*.
func prefixLen(s []byte) int {
	end := len(s)
	i := len(s)
	for {
		// Find a run of [A-Za-z0-9~] before i, that starts with a
		// letter or ~ after a point.
		j := i
		for j > 0 && (isAlnum(s[j-1]) || s[j-1] == '~') {
			j--
		}
		// The run must start with a letter or ~: move j forward to the
		// first such character after a point.
		k := j
		for k < i && '0' <= s[k] && s[k] <= '9' {
			k++
		}
		if k != j || k == i || j == 0 || s[j-1] != '.' {
			return end
		}
		i = j - 1
		end = i
	}
}

// order returns the weight of the character c in verrevcmp: a digit is 0,
// a letter is itself, ~ is below the end, and other characters come after
// the letters.
func order(s []byte, i int) int {
	if i >= len(s) {
		return 0
	}
	c := s[i]
	switch {
	case '0' <= c && c <= '9':
		return 0
	case 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
		return int(c)
	case c == '~':
		return -1
	}
	return int(c) + 256
}

// verrevcmp compares a and b in the version order of Debian.
func verrevcmp(a, b []byte) int {
	isDigit := func(s []byte, i int) bool { return i < len(s) && '0' <= s[i] && s[i] <= '9' }
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		first := 0
		for i < len(a) && !isDigit(a, i) || j < len(b) && !isDigit(b, j) {
			oa, ob := order(a, i), order(b, j)
			if oa != ob {
				return oa - ob
			}
			i++
			j++
		}
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}
		for isDigit(a, i) && isDigit(b, j) {
			if first == 0 {
				first = int(a[i]) - int(b[j])
			}
			i++
			j++
		}
		if isDigit(a, i) {
			return 1
		}
		if isDigit(b, j) {
			return -1
		}
		if first != 0 {
			return first
		}
	}
	return 0
}

// isAlnum reports whether ch is a letter or a digit of ASCII.
func isAlnum(ch byte) bool {
	return '0' <= ch && ch <= '9' || 'a' <= ch && ch <= 'z' || 'A' <= ch && ch <= 'Z'
}
