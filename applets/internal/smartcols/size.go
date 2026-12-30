package smartcols

import (
	"fmt"
	"strconv"
	"strings"
)

// Size returns the size n in bytes with a unit of one letter, as
// size_to_human_string of util-linux writes it: 0B, 512M, 238.5G. The sign of
// the fraction is a point. A caller changes it for a locale with a comma, and
// keeps it in JSON.
func Size(n uint64) string {
	const letters = "BKMGTPE"
	exp := 0
	for shift := 10; shift <= 60; shift += 10 {
		if n < 1<<shift {
			break
		}
		exp = shift
	}
	if exp == 0 {
		return strconv.FormatUint(n, 10) + "B"
	}
	dec := n >> exp
	frac := n & (1<<exp - 1)
	if frac != 0 {
		// The fraction in thousandths, rounded to tenths.
		if frac >= (1<<64-1)/1000 {
			frac = frac / 1024 * 1000 / (1 << (exp - 10))
		} else {
			frac = frac * 1000 / (1 << exp)
		}
		frac = (frac + 50) / 100 * 10
		if frac == 100 {
			dec++
			frac = 0
		}
	}
	c := letters[exp/10]
	if frac == 0 {
		return fmt.Sprintf("%d%c", dec, c)
	}
	s := fmt.Sprintf("%d.%02d", dec, frac)
	return strings.TrimSuffix(s, "0") + string(c)
}
