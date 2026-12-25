//go:build !tinygo && !js && !wasip1

package python

import (
	"reflect"
	"testing"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		args []string
		want command
	}{
		{[]string{"python3"}, command{mode: modeStdin}},
		{[]string{"python3", "-"}, command{mode: modeStdin, dash: true, args: []string{}}},
		{[]string{"python3", "-", "a"}, command{mode: modeStdin, dash: true, args: []string{"a"}}},
		{[]string{"python3", "-c", "pass", "a"}, command{mode: modeCommand, text: "pass", args: []string{"a"}}},
		{[]string{"python3", "-cpass"}, command{mode: modeCommand, text: "pass", args: []string{}}},
		{[]string{"python3", "-uBc", "pass"}, command{mode: modeCommand, text: "pass", unbuffered: true, args: []string{}}},
		{[]string{"python3", "-m", "json.tool", "-h"}, command{mode: modeModule, text: "json.tool", args: []string{"-h"}}},
		{[]string{"python3", "-W", "ignore", "-X", "utf8", "s.py", "-c"}, command{mode: modeFile, text: "s.py", args: []string{"-c"}}},
		{[]string{"python3", "-Wignore", "s.py"}, command{mode: modeFile, text: "s.py", args: []string{}}},
		{[]string{"python3", "--", "s.py"}, command{mode: modeFile, text: "s.py", args: []string{}}},
		{[]string{"python3", "-V"}, command{mode: modeVersion}},
		{[]string{"python3", "--version"}, command{mode: modeVersion}},
		{[]string{"python3", "-h"}, command{mode: modeHelp}},
	}
	for _, tt := range tests {
		c, err := parseArgs(tt.args)
		if err != nil {
			t.Errorf("%q: %v", tt.args, err)
			continue
		}
		if !reflect.DeepEqual(*c, tt.want) {
			t.Errorf("%q = %+v, want %+v", tt.args, *c, tt.want)
		}
	}
}

func TestParseArgsErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"python3", "-c"}, "Argument expected for the -c option"},
		{[]string{"python3", "-m"}, "Argument expected for the -m option"},
		{[]string{"python3", "-W"}, "Argument expected for the -W option"},
		{[]string{"python3", "-z"}, "Unknown option: -z"},
		{[]string{"python3", "--foo"}, "Unknown option: --foo"},
	}
	for _, tt := range tests {
		_, err := parseArgs(tt.args)
		if err == nil || err.Error() != tt.want || !isUsage(err) {
			t.Errorf("%q = %v, want %q", tt.args, err, tt.want)
		}
	}
}

func TestInLib(t *testing.T) {
	tests := []struct {
		name, want string
		ok         bool
	}{
		{"usr/lib/hail/python3.14", "", true},
		{"usr/lib/hail/python3.14/json/__init__.py", "json/__init__.py", true},
		{"usr/lib/hail/python3.145", "usr/lib/hail/python3.145", false},
		{"etc/passwd", "etc/passwd", false},
	}
	for _, tt := range tests {
		got, ok := inLib(tt.name)
		if got != tt.want || ok != tt.ok {
			t.Errorf("inLib(%q) = %q, %v, want %q, %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}
