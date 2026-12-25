package mode

import (
	"errors"
	"testing"
)

// TestApply checks modes against what GNU chmod 9.12 gave on 2026-12-06,
// with the umask 022, and those of an operator with a number against chmod
// 9.13 on 2026-12-25.
func TestApply(t *testing.T) {
	tests := []struct {
		old  uint32
		dir  bool
		mode string
		want uint32
	}{
		{0o777, false, "=r", 0o444},
		{0o777, false, "=", 0},
		{0o000, false, "+w", 0o200},
		{0o000, false, "a+w", 0o222},
		{0o777, false, "-w", 0o577},
		{0o644, false, "u+x,g=u", 0o774},
		{0o644, false, "g=u,o-r", 0o660},
		{0o4755, false, "u=rwx", 0o755},
		{0o2755, false, "g=rx", 0o755},
		{0o644, false, "+X", 0o644},
		{0o744, false, "+X", 0o755},
		{0o644, true, "+X", 0o755},
		{0o2755, true, "755", 0o2755},
		{0o2755, true, "0755", 0o2755},
		{0o2755, true, "00755", 0o755},
		{0o2755, true, "=rx", 0o2555},
		{0o2755, true, "u=rwx", 0o2755},
		{0o2755, true, "g-s", 0o755},
		{0o755, false, "+t", 0o1755},
		{0o755, false, "o+t", 0o1755},
		{0o755, false, "u+t", 0o755},
		{0o755, false, "g+s", 0o2755},
		{0o755, false, "o+s", 0o755},
		{0o644, false, "u=g", 0o444},
		{0o640, false, "o=u-w", 0o644},
		{0o6755, true, "=", 0o6000},
		{0o6755, false, "=", 0},
		{0o644, false, "+s", 0o6644},
		{0o644, false, "a=rwx,-x", 0o666},
		{0o644, false, "ug=w", 0o224},
		{0o644, false, "u+rws", 0o4644},
		{0o644, false, "u-g+w", 0o244},
		{0o777, true, "+t", 0o1777},
		{0o644, false, "u+", 0o644},
		{0o2751, true, "=2755", 0o2755},
		{0o2751, true, "=755", 0o755},
		{0o640, false, "=755", 0o755},
		{0o2751, true, "=7777,-5022", 0o2755},
		{0o2751, true, "-7022", 0o751},
		{0o640, false, "+2000", 0o2640},
		{0o640, false, "=,=1", 0o1},
	}
	for _, tt := range tests {
		m, err := Parse(tt.mode)
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.mode, err)
			continue
		}
		if got := m.Apply(tt.old, tt.dir, 0o022); got != tt.want {
			t.Errorf("%o %q (dir %t) = %o, want %o", tt.old, tt.mode, tt.dir, got, tt.want)
		}
	}
}

// TestInvalid checks the modes that GNU chmod refuses.
func TestInvalid(t *testing.T) {
	for _, s := range []string{"", "xyz", "9", "8", "77777", "u+rwz", ",", "a", "u", "+u,", "u+z", "07778", "u+w,", "u=7", "=7u", "=8", "=17777"} {
		if _, err := Parse(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%q): error = %v, want ErrInvalid", s, err)
		}
	}
}

// TestString checks the letters of a mode.
func TestString(t *testing.T) {
	for mode, want := range map[uint32]string{
		0o755:  "rwxr-xr-x",
		0o4755: "rwsr-xr-x",
		0o4644: "rwSr--r--",
		0o2750: "rwxr-s---",
		0o1777: "rwxrwxrwt",
		0o1776: "rwxrwxrwT",
		0:      "---------",
	} {
		if got := String(mode); got != want {
			t.Errorf("String(%o) = %s, want %s", mode, got, want)
		}
	}
}
