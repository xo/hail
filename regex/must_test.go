package regex

import (
	"slices"
	"testing"
)

// TestMust checks the texts that a search looks for before it matches.
func TestMust(t *testing.T) {
	for _, tt := range []struct {
		expr  string
		flags Flags
		want  []string
	}{
		{`(x+x+)+\1y`, 0, []string{"x", "y"}},
		{`(foo).*\1`, 0, []string{"foo"}},
		{`(foo)\1`, 0, []string{"foofoo"}},
		{`(foo)\1`, ICase, []string{"foofoo"}},
		{`(Foo)b\1`, ICase, []string{"foobfoo"}},
		{`(foo)?\1`, 0, []string{"foo"}},
		{`(a|b)\1`, 0, nil},
		{`(ab|ab)\1`, 0, []string{"abab"}},
		{`(ab|)\1c`, 0, []string{"c"}},
		{`(ab){2}\1x*`, 0, []string{"ababab"}},
		{`(ab){2,}\1x*c`, 0, []string{"ab", "c"}},
		{`(ab)+\1x*c`, 0, []string{"ab", "c"}},
		{`(ab){0}\1`, 0, []string{"ab"}},
		{`(.)\1`, 0, nil},
		{`^(a)\<\1$`, 0, []string{"aa"}},
		{`(é)\1`, UTF8, []string{"éé"}},
		{`(é)\1`, UTF8 | ICase, nil},
		{`(a)b.\1c.ddd.ee.ffff.\1`, 0, []string{"ffff", "ddd", "ab", "ac"}},
	} {
		re, err := Compile(tt.expr, tt.flags|Extended)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(re.must, tt.want) {
			t.Errorf("%q, flags %#x: %q, want %q", tt.expr, tt.flags, re.must, tt.want)
		}
	}
}
