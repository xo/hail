package termcolors

import (
	"strings"
	"testing"
)

// TestReadScheme checks the rules of a file scheme against what
// util-linux 2.42.4 gives on the host.
func TestReadScheme(t *testing.T) {
	tests := []struct {
		name, file string
		// want holds the sequence of each name of names, "-" for a name
		// that the scheme does not give.
		names string
		want  []string
		stale bool
	}{
		{"a name", "warn green\n", "warn", []string{"\x1b[32m"}, false},
		{"numbers", "warn 1;35\n", "warn", []string{"\x1b[1;35m"}, false},
		{"spaces", "  warn   green  extra\n", "warn", []string{"\x1b[32m"}, false},
		{"a tab after the space", "warn \tgreen\n", "warn", []string{"\x1b[32m"}, false},
		{"a tab alone", "warn\tgreen\n", "warn", []string{"-"}, false},
		{"no value", "time\nwarn \nerr red\n", "time warn err", []string{"-", "-", "\x1b[31m"}, false},
		{"a comment", "# a b\n#warn red\nwarn green", "warn", []string{"\x1b[32m"}, false},
		{"two lines of a name, the last", "warn green\nwarn red\n", "warn", []string{"\x1b[31m"}, false},
		{"two lines of a name, the first", "header red\nworkday green\nweekend 4\nweekend 7\ntoday 1\n", "weekend", []string{"\x1b[4m"}, false},
		{"an unknown name stops", "warn green\nsubsys nosuch\nerr red\n", "warn subsys err", []string{"\x1b[32m", "-", "-"}, true},
		{"a capital", "warn Green\nerr red\n", "warn err", []string{"-", "-"}, true},
		{"not a letter", "warn #x\nerr 1;x\n", "warn err", []string{"\x1b[#xm", "\x1b[1;xm"}, false},
		{"a carriage return", "warn 1\r\nerr red\r\n", "warn err", []string{"\x1b[1\rm", "-"}, true},
		{"escapes", `warn \e[7m\\\a\_\?\$\x` + "\n", "warn", []string{"\x1b[\x1b[7m\\\a ?\\$\\xm"}, false},
		{"a backslash at the end", "warn 1\\\n", "warn", []string{"\x1b[1\\m"}, false},
		{"reset", "warn reset\n", "warn", []string{"\x1b[0m"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := readScheme(strings.NewReader(tt.file))
			if c.stale != tt.stale {
				t.Errorf("stale = %t, want %t", c.stale, tt.stale)
			}
			c.stale = false
			for i, name := range strings.Fields(tt.names) {
				if got := c.Get(name, "-"); got != tt.want[i] {
					t.Errorf("Get(%q) = %q, want %q", name, got, tt.want[i])
				}
			}
		})
	}
}

// TestStale checks that the first lookup after a file that stopped at a
// bad name gives the default.
func TestStale(t *testing.T) {
	c := readScheme(strings.NewReader("time 35\nfoo nosuch\n"))
	if got := c.Get("time", "d"); got != "d" {
		t.Errorf("first Get = %q, want the default", got)
	}
	if got := c.Get("time", "d"); got != "\x1b[35m" {
		t.Errorf("second Get = %q, want the scheme", got)
	}
}
