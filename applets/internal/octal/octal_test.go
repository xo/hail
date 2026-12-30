package octal

import "testing"

func TestEscape(t *testing.T) {
	const s = "a\nb\\é\xff\x1b[0m\u009b\t"
	for _, test := range []struct {
		set  string
		tty  bool
		want string
	}{
		{"", false, s},
		{"\n\\", false, `a\012b\134é` + "\xff\x1b[0m\u009b\t"},
		{"\n", true, `a\012b\é\377\033[0m\302\233\011`},
	} {
		if got := Escape(s, test.set, test.tty); got != test.want {
			t.Errorf("Escape(%q, %v) = %q, want %q", test.set, test.tty, got, test.want)
		}
	}
}
