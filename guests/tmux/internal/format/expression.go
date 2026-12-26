/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates format_replace_expression of format.c of tmux (D107).

package format

import (
	"math"
	"strings"
)

// arithmetic returns the result of a calculation with the two sides of a text,
// or nothing when the text or an argument is not valid.
func (s *state) arithmetic(m *modifier, text string) string {
	operator := m.args[0]
	switch operator {
	case "+", "-", "*", "/", "%", "m", "==", "!=", ">", "<", ">=", "<=":
	default:
		s.log("expression has no valid operator: '%s'", operator)
		return ""
	}

	fraction, precision := false, 0
	if len(m.args) >= 2 && strings.Contains(m.args[1], "f") {
		fraction, precision = true, 2
	}
	if len(m.args) >= 3 {
		n, err := number(m.args[2], -maxPrecision, maxPrecision)
		if err != nil {
			s.log("expression precision %s: %s", err.Error(), m.args[2])
			return ""
		}
		precision = int(n)
	}

	leftText, rightText, ok := s.chooseExpanded(text)
	if !ok {
		s.log("expression syntax error")
		return ""
	}
	left, ok := float(leftText)
	if !ok {
		s.log("expression left side is invalid: %s", leftText)
		return ""
	}
	right, ok := float(rightText)
	if !ok {
		s.log("expression right side is invalid: %s", rightText)
		return ""
	}
	if !fraction {
		var leftOK, rightOK bool
		left, leftOK = truncate(left)
		right, rightOK = truncate(right)
		if !leftOK || !rightOK {
			s.log("expression side is out of range")
			return ""
		}
	}
	s.log("expression left side is: %s", fixed(left, precision))
	s.log("expression right side is: %s", fixed(right, precision))

	result := calculate(operator, left, right)
	if !fraction {
		if result, ok = truncate(result); !ok {
			s.log("expression result is out of range")
			return ""
		}
	}
	value := fixed(result, precision)
	s.log("expression result is %s", value)
	return value
}

func calculate(operator string, left, right float64) float64 {
	truth := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	// Two numbers count as equal when they are this close.
	const near = 1e-9
	switch operator {
	case "+":
		return signNaN(left+right, left, right)
	case "-":
		return signNaN(left-right, left, right)
	case "*":
		return signNaN(left*right, left, right)
	case "/":
		return signNaN(left/right, left, right)
	case "==":
		return truth(math.Abs(left-right) < near)
	case "!=":
		return truth(math.Abs(left-right) > near)
	case ">":
		return truth(left > right)
	case "<":
		return truth(left < right)
	case ">=":
		return truth(left >= right)
	case "<=":
		return truth(left <= right)
	}
	if math.IsNaN(left) && math.IsNaN(right) && !math.Signbit(right) {
		return right
	}
	return signNaN(math.Mod(left, right), left, right)
}

// signNaN gives a result that is not a number the sign that it has on x86-64,
// where the reference runs (D108). It is the one of the first side that is not a
// number, or a minus when both sides are numbers. A user sees nan or -nan.
func signNaN(result, left, right float64) float64 {
	switch {
	case !math.IsNaN(result):
		return result
	case math.IsNaN(left):
		return left
	case math.IsNaN(right):
		return right
	}
	return math.Copysign(math.NaN(), -1)
}

// truncate removes the fraction of v. It reports false when the result does not
// fit in 64 bits.
func truncate(v float64) (float64, bool) {
	// The largest number of 64 bits has no float64, and the next one is 2^63.
	if math.IsNaN(v) || v >= 1<<63 || v < -1<<63 {
		return v, false
	}
	return float64(int64(v)), true
}
