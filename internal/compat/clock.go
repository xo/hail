package compat

import (
	"path"
	"slices"
	"unicode"
)

// clockCases names the cases whose answer holds the date or the time at
// which they ran, by the path of their YAML file under the folder of cases,
// with "/".
//
// brush runs each case under bash and under brush at the same moment, so
// such a case compares two renderings of one time. A golden answer holds the
// time of the recording, and the shell under test runs later. Neither the
// recorder nor the harness can run bash at a fixed time without a library
// that fakes the clock of every program, so the recorder marks the parts of
// these answers as clock parts, and Compare compares them by form
// (clockForm). The other cases that read the clock, such as "Simple date",
// compare the shell with date(1) inside the case, and need no mark.
var clockCases = map[string][]string{
	"compat/prompt.yaml": {
		"Date format with year",
		"Date format: glibc flags and modifiers",
	},
}

// ClockParts returns the parts of the answer to a case that depend on the
// time at which it ran. file is the path of the YAML file under the folder
// of cases, with "/", such as "compat/prompt.yaml".
func ClockParts(file, name string) []string {
	if slices.Contains(clockCases[path.Clean(file)], name) {
		return []string{"stdout"}
	}
	return nil
}

// clockForm returns text without what depends on the clock, so that two
// renderings of different times in one format give the same form. Each run
// of digits becomes "9", and each run of blanks becomes one space, because
// a field such as %e or %12B pads a value of another width with more
// blanks. Each run of letters becomes "A" when all are upper case, "a" when
// all are lower case, "Aa" for a capital and then lower case, and "aA" for
// another mix, so that a flag that changes the case of a name still counts.
// All other text stays as it is.
func clockForm(text []byte) []byte {
	runes := []rune(string(text))
	var out []rune
	for i := 0; i < len(runes); {
		j := i + 1
		switch r := runes[i]; {
		case r >= '0' && r <= '9':
			for j < len(runes) && runes[j] >= '0' && runes[j] <= '9' {
				j++
			}
			out = append(out, '9')
		case r == ' ':
			for j < len(runes) && runes[j] == ' ' {
				j++
			}
			out = append(out, ' ')
		case unicode.IsLetter(r):
			for j < len(runes) && unicode.IsLetter(runes[j]) {
				j++
			}
			out = append(out, []rune(letterForm(runes[i:j]))...)
		default:
			out = append(out, r)
		}
		i = j
	}
	return []byte(string(out))
}

// letterForm returns the form of a run of letters, for clockForm.
func letterForm(word []rune) string {
	upper, lower := 0, 0
	for _, r := range word {
		if unicode.IsUpper(r) {
			upper++
		} else {
			lower++
		}
	}
	switch {
	case lower == 0:
		return "A"
	case upper == 0:
		return "a"
	case upper == 1 && unicode.IsUpper(word[0]):
		return "Aa"
	}
	return "aA"
}
