package cformat

import (
	"testing"

	"github.com/xo/hail/internal/numeric"
)

// TestGroup checks the flag ' in a locale with a point between the thousands.
// The answers are those of printf of glibc.
func TestGroup(t *testing.T) {
	german := numeric.Locale{Point: ",", Thousands: "."}
	tests := []struct {
		spec Spec
		n    uint64
		want string
	}{
		{Spec{Flags: "'"}, 999, "999"},
		{Spec{Flags: "'"}, 1234567, "1.234.567"},
		{Spec{Flags: "'0", Width: 12, HasWidth: true}, 1234567, "0001.234.567"},
		{Spec{Flags: "'", Prec: 9, HasPrec: true}, 1234567, "001.234.567"},
		{Spec{}, 1234567, "1234567"},
	}
	for _, tt := range tests {
		tt.spec.Locale = german
		if got := Uint(tt.spec, 'u', tt.n); got != tt.want {
			t.Errorf("Uint(%+v, %d) = %q, want %q", tt.spec, tt.n, got, tt.want)
		}
	}
}
