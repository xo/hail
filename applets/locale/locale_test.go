package locale

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of locale and compares the answers with locale of
// the GNU C library.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Locale)
}

// TestLocale runs what differs from locale of glibc.
func TestLocale(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  []string
		want string
	}{
		{"the locales", []string{"-a"}, nil, "C\nC.utf8\nPOSIX\n"},
		{"the character sets", []string{"-m"}, nil, "ANSI_X3.4-1968\nUTF-8\n"},
		{"a locale that no system has", []string{"charmap"}, []string{"LANG=xx_XX.utf8"}, "UTF-8\n"},
		{"another locale that no system has", []string{"charmap"}, []string{"LANG=xx"}, "ANSI_X3.4-1968\n"},
		{"one category in UTF-8", []string{"-k", "charmap", "time-codeset"}, []string{"LC_TIME=C.UTF-8"},
			"charmap=\"ANSI_X3.4-1968\"\ntime-codeset=\"UTF-8\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, msg bytes.Buffer
			res := Locale.Run(context.Background(), &applet.Invocation{
				Args: append([]string{"locale"}, tt.args...), Applet: "locale", FS: vfs.NewMem(), Dir: "/", Env: applet.Environ(tt.env), Stdout: &out, Stderr: &msg,
			})
			if out.String() != tt.want || msg.Len() > 0 || res.Status != 0 {
				t.Errorf("got %q, %q and %d", out.String(), msg.String(), res.Status)
			}
		})
	}
}

// TestQuotes gives a value that a shell can read in another way. locale writes
// it so that eval gives the same value.
func TestQuotes(t *testing.T) {
	inv := &applet.Invocation{Env: applet.Environ([]string{"LANG=a b$(x)", "LC_TIME=c'd"})}
	got := variables(inv)
	for _, want := range []string{`LANG=a\ b\$\(x\)` + "\n", `LC_CTYPE="a b\$(x)"` + "\n", `LC_TIME=c\'d` + "\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not in %q", want, got)
		}
	}
}

// TestNumbers checks the keywords of a locale with other signs in a number. The
// text is that of locale of glibc 2.44 for de_DE.UTF-8.
func TestNumbers(t *testing.T) {
	mem := vfs.NewMem()
	applettest.CommaLocale(t, mem)
	var out, msg bytes.Buffer
	res := Locale.Run(context.Background(), &applet.Invocation{
		Args: []string{"locale", "-k", "LC_NUMERIC"}, Applet: "locale", FS: mem, Dir: "/",
		Env: applettest.NumericEnv(mem), Stdout: &out, Stderr: &msg,
	})
	want := "decimal_point=\",\"\nthousands_sep=\".\"\ngrouping=3\nnumeric-decimal-point-wc=44\nnumeric-thousands-sep-wc=46\n"
	if !strings.HasPrefix(out.String(), want) || msg.Len() > 0 || res.Status != 0 {
		t.Errorf("got %q, %q and %d, want %q at the start", out.String(), msg.String(), res.Status, want)
	}
}
