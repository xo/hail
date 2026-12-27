package sigdie

import (
	"os"
	"slices"
	"strconv"
	"syscall"
	"testing"
)

func TestParseIgnored(t *testing.T) {
	for _, test := range []struct {
		value string
		want  []syscall.Signal
	}{
		{"7:10,12", []syscall.Signal{10, 12}},
		{"8:15", []syscall.Signal{15}},
		{"9:10", nil},
		{"10,12", nil},
		{"7:", nil},
		{"7:10,", nil},
		{"7:0", nil},
		{"7:-1", nil},
		{"7:4000", nil},
		{"x:10", nil},
		{"", nil},
	} {
		if got := parseIgnored(test.value, 7, 8); !slices.Equal(got, test.want) {
			t.Errorf("%q: got %v, want %v", test.value, got, test.want)
		}
	}
}

func TestIgnoredEnv(t *testing.T) {
	pid := strconv.Itoa(os.Getpid())
	for _, test := range []struct {
		sigs []syscall.Signal
		want string
	}{
		{nil, ""},
		{[]syscall.Signal{1, 2}, ""},
		{[]syscall.Signal{1, 13, 15}, ignoredVar + "=" + pid + ":13,15"},
	} {
		if got := IgnoredEnv(test.sigs); got != test.want {
			t.Errorf("%v: got %q, want %q", test.sigs, got, test.want)
		}
	}
}

func TestInheritRemovesTheVariable(t *testing.T) {
	for _, v := range []string{"", "1:x", strconv.Itoa(os.Getpid()) + ":99"} {
		t.Setenv(ignoredVar, v)
		Inherit()
		if got, ok := os.LookupEnv(ignoredVar); ok {
			t.Errorf("%q: the variable is still there: %q", v, got)
		}
	}
}
