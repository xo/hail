package infocmp

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// quickdump returns the compiled form of ti, for -Q. mode is 1 for hexadecimal
// digits, 2 for base64, and 3 for both.
func (f *format) quickdump(ti *terminfo.Terminfo, mode int) (string, error) {
	// A new value has the characters for lines in their order.
	c := &terminfo.Terminfo{
		Names: ti.Names, Bools: ti.Bools, BoolsM: ti.BoolsM, Nums: ti.Nums, NumsM: ti.NumsM,
		Strings: ti.Strings, StringsM: ti.StringsM,
		ExtBools: ti.ExtBools, ExtBoolsM: ti.ExtBoolsM, ExtBoolNames: ti.ExtBoolNames,
		ExtNums: ti.ExtNums, ExtNumNames: ti.ExtNumNames,
		ExtStrings: ti.ExtStrings, ExtStringsM: ti.ExtStringsM, ExtStringNames: ti.ExtStringNames,
	}
	if acs := ti.Strings[terminfo.AcsChars]; acs != nil && len(acs) == 0 {
		// Encode takes the empty string of a new value for an absent one.
		same := *ti
		c = &same
	}
	if !f.extended {
		c = tinfo.Plain(c)
	}
	code, err := c.Encode()
	if err != nil {
		return "", fmt.Errorf("compiling the entry: %w", err)
	}
	var b strings.Builder
	column := 0
	// add adds a text that no line splits.
	add := func(s string) {
		if s == "" {
			return
		}
		if column > 0 && column+len(s) > f.width {
			b.WriteByte('\n')
			column = 0
		}
		b.WriteString(s)
		column += len(s)
	}
	if mode&1 != 0 {
		add("hex:")
		s := strings.ToUpper(hex.EncodeToString(code))
		for i := 0; i < len(s); i += 2 {
			add(s[i : i+2])
		}
	}
	if mode&2 != 0 {
		if b.Len() > 0 {
			// As in ncurses, the first line of the second form is shorter.
			add("\n")
		}
		add("b64:")
		s := base64.URLEncoding.EncodeToString(code)
		pad := strings.TrimLeft(s, strings.TrimRight(s, "="))
		s = s[:len(s)-len(pad)]
		for len(s) > 0 {
			// Three bytes give four characters, and the last two stay together.
			for _, n := range [...]int{1, 1, 2} {
				n = min(n, len(s))
				add(s[:n])
				s = s[n:]
			}
		}
		add(pad)
	}
	return b.String() + "\n", nil
}
