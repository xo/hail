package jq

import (
	"strconv"
	"strings"
)

// locName is the variable of jq that holds the place of its use.
const locName = "$__loc__"

// expandLoc returns the program src with each use of $__loc__ outside a
// string and a comment replaced by its value, an object of the file
// "<top-level>" and the line of the use, as jq gives it. gojq does not
// have the variable.
func expandLoc(src string) string {
	if !strings.Contains(src, locName) {
		return src
	}
	var b strings.Builder
	line := 1
	// strs holds, for each string that is open, the depth of the
	// parentheses of its innermost interpolation \(...). An empty stack
	// is the program outside every string.
	var strs []int
	inString := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c == '\n' {
			line++
		}
		if inString {
			b.WriteByte(c)
			switch c {
			case '\\':
				if i+1 < len(src) {
					i++
					b.WriteByte(src[i])
					if src[i] == '(' {
						// An interpolation starts.
						strs = append(strs, 1)
						inString = false
					} else if src[i] == '\n' {
						line++
					}
				}
			case '"':
				inString = false
				strs = strs[:len(strs)-1]
			}
			continue
		}
		switch {
		case c == '#':
			// A comment runs to the end of the line. A backslash before
			// the newline continues it.
			for i < len(src) && src[i] != '\n' {
				if src[i] == '\\' && i+1 < len(src) {
					b.WriteByte(src[i])
					i++
					if src[i] == '\n' {
						line++
					}
				}
				b.WriteByte(src[i])
				i++
			}
			if i < len(src) {
				line++
				b.WriteByte('\n')
			}
			continue
		case c == '"':
			strs = append(strs, 0)
			inString = true
		case c == '(' && len(strs) > 0 && strs[len(strs)-1] > 0:
			strs[len(strs)-1]++
		case c == ')' && len(strs) > 0 && strs[len(strs)-1] > 0:
			strs[len(strs)-1]--
			if strs[len(strs)-1] == 0 {
				// The interpolation ends, and its string goes on.
				inString = true
			}
		case c == '$' && strings.HasPrefix(src[i:], locName) && !identByte(src, i+len(locName)):
			b.WriteString(`{"file":"<top-level>","line":`)
			b.WriteString(strconv.Itoa(line))
			b.WriteByte('}')
			i += len(locName) - 1
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// identByte reports whether src has a byte of a name at i.
func identByte(src string, i int) bool {
	if i >= len(src) {
		return false
	}
	c := src[i]
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
