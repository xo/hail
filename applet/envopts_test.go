package applet

import (
	"errors"
	"reflect"
	"testing"
)

func TestShellWords(t *testing.T) {
	tests := []struct {
		in   string
		want []string
		err  error
	}{
		{"", nil, nil},
		{"  -v\t-f  a ", []string{"-v", "-f", "a"}, nil},
		{`--exclude=a\ b`, []string{"--exclude=a b"}, nil},
		{`'a b' "c d"`, []string{"a b", "c d"}, nil},
		{`"a\"b\\c\d"`, []string{`a"b\c\d`}, nil},
		{`'a\b'`, []string{`a\b`}, nil},
		{`x''y ""`, []string{"xy", ""}, nil},
		{`$HOME #x`, []string{"$HOME", "#x"}, nil},
		{`'open`, nil, ErrQuote},
		{`"open`, nil, ErrQuote},
	}
	for _, test := range tests {
		got, err := ShellWords(test.in)
		if !errors.Is(err, test.err) || !reflect.DeepEqual(got, test.want) {
			t.Errorf("ShellWords(%q) = %q, %v, want %q, %v", test.in, got, err, test.want, test.err)
		}
	}
}

func TestEnvArgs(t *testing.T) {
	inv := &Invocation{Args: []string{"bzcat", "a"}, Env: Environ{"BZIP=-q", "BZIP2= -v\f-s "}}
	got, err := inv.EnvArgs(func(v string) ([]string, error) { return Fields(v), nil }, "BZIP2", "BZIP", "NONE")
	if want := []string{"bzcat", "-v", "-s", "-q", "a"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("EnvArgs = %q, %v, want %q", got, err, want)
	}
}

func TestLocale(t *testing.T) {
	tests := []struct {
		env      Environ
		category string
		want     string
		utf8     bool
	}{
		{nil, LCCtype, "", false},
		{Environ{"LANG=C.UTF-8"}, LCTime, "C.UTF-8", true},
		{Environ{"LANG=C.UTF-8", "LC_TIME=C"}, LCTime, "C", false},
		{Environ{"LANG=C.UTF-8", "LC_TIME=C"}, LCCtype, "C.UTF-8", true},
		{Environ{"LC_ALL=", "LC_CTYPE=en_US.utf8"}, LCCtype, "en_US.utf8", true},
		{Environ{"LC_ALL=POSIX", "LC_CTYPE=en_US.utf8"}, LCCtype, "POSIX", false},
	}
	for _, test := range tests {
		inv := &Invocation{Env: test.env}
		if got, utf8 := inv.Locale(test.category), inv.LocaleUTF8(test.category); got != test.want || utf8 != test.utf8 {
			t.Errorf("%q %s: %q %v, want %q %v", test.env, test.category, got, utf8, test.want, test.utf8)
		}
	}
}
