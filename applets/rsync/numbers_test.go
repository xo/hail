package rsync

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/hail/vfs"
)

// TestSigns compares numbers with those of rsync 3.5.3 in locales of glibc.
func TestSigns(t *testing.T) {
	c := numeric.Locale{}
	english := numeric.Locale{Thousands: ","}
	swiss := numeric.Locale{Thousands: "’"}
	german := numeric.Locale{Point: ",", Thousands: "."}
	french := numeric.Locale{Point: ",", Thousands: "\u202f"}
	pashto := numeric.Locale{Point: "٫", Thousands: "٬"}
	for _, test := range []struct {
		locale numeric.Locale
		level  int
		want   string
	}{
		{c, 0, "-1234567 1000.50"},
		{c, 1, "-1,234,567 1,000.50"},
		{c, 2, "-1.23M 1.00K"},
		{english, 1, "-1,234,567 1,000.50"},
		{swiss, 1, "-1,234,567 1,000.50"},
		{german, 0, "-1234567 1000,50"},
		{german, 1, "-1.234.567 1.000,50"},
		{german, 2, "-1,23M 1,00K"},
		{german, 3, "-1,18Mi 1.000,50"},
		{french, 1, "-1.234.567 1.000,50"},
		{pashto, 1, "-1.234.567 1.000٫50"},
		{pashto, 2, "-1٫23M 1٫00K"},
	} {
		g := newSigns(test.locale)
		if got := g.number(-1234567, test.level) + " " + g.decimal(1000.5, test.level); got != test.want {
			t.Errorf("%q, level %d: got %q, and want %q", test.locale.Decimal(), test.level, got, test.want)
		}
	}
	for _, test := range []struct {
		locale numeric.Locale
		in     string
		want   int64
	}{
		{c, "1.5K", 1536}, {c, "1,5K", -1}, {english, "1,234", -1}, {english, "1.5K", 1536},
		{german, "1,5K", 1536}, {german, "1.5K", 1536}, {german, ",5K", 512}, {german, "2,5K+1", 2561},
		{german, "1.234.567", -1}, {german, "1,5,6K", -1}, {german, "1٫5K", -1},
		{pashto, "1٫5K", 1536}, {pashto, "1,5K", 1536}, {pashto, "1.5K", 1536},
	} {
		p := &parser{o: newOptions(func() numeric.Locale { return test.locale })}
		n, ok := p.size(test.in, 'b')
		if !ok {
			n = -1
		}
		if n != test.want {
			t.Errorf("%q, %q: got %d, and want %d", test.locale.Decimal(), test.in, n, test.want)
		}
	}
	if got := padLeft("1٫18M", 8); got != "  1٫18M" {
		t.Errorf("padLeft gives %q", got)
	}
}

// TestNumeric makes sure that a run follows the locale of LC_NUMERIC.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	for _, dir := range []string{"s", "tmp"} {
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, size := range map[string]int{"s/mid": 1500, "s/three": 3000} {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(bytes.Repeat([]byte("x"), size)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	applettest.CommaLocale(t, mem)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for _, test := range []struct {
		env  applet.Environ
		size string
		want []string
	}{
		{applettest.NumericEnv(mem), "1,5K", []string{"mid 1.500 1,50K\n", "\nTotal file size: 4.500 bytes\n", ",00 bytes/sec\n", "  speedup is 2,", "      1.500B 100%"}},
		{applet.Environ{"LC_ALL=C"}, "1.5K", []string{"mid 1,500 1.50K\n", "\nTotal file size: 4,500 bytes\n", ".00 bytes/sec\n", "  speedup is 2.", "      1,500B 100%"}},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args:  []string{"rsync", "-rI", "--stats", "--info=progress", "--max-size=" + test.size, "--out-format=%n %'l %''l", "s/", "d"},
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, FS: mem, Dir: "/", Env: test.env,
		}
		if st := Rsync.Run(ctx, inv).Status; st != 0 {
			t.Fatalf("%s: the status is %d: %s", test.size, st, out.String())
		}
		for _, want := range test.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: the output has no %q: %s", test.size, want, out.String())
			}
		}
		if _, err := fs.Stat(mem, "d/three"); err == nil {
			t.Errorf("%s: the large file is in the copy", test.size)
		}
	}
}
