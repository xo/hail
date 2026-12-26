package btop

import (
	"math"
	"strconv"
)

// maxHistory is how many samples a history keeps. A cell shows two samples.
const maxHistory = 2048

// history holds the last samples of a value, the newest at the end.
type history struct {
	v []float32
}

// push adds a sample.
func (h *history) push(v float64) {
	if len(h.v) == 2*maxHistory {
		h.v = h.v[:copy(h.v, h.v[maxHistory:])]
	}
	h.v = append(h.v, float32(v))
}

// last returns the newest sample, or 0.
func (h *history) last() float64 {
	if len(h.v) == 0 {
		return 0
	}
	return float64(h.v[len(h.v)-1])
}

// top returns the largest of the last n samples.
func (h *history) top(n int) float64 {
	m := float32(0)
	for _, v := range h.v[max(len(h.v)-n, 0):] {
		m = max(m, v)
	}
	return float64(m)
}

// The dots of a character of braille, from the bottom up, for the left and
// the right column of dots.
var (
	leftDots  = [5]rune{0, 0x40, 0x44, 0x46, 0x47}
	rightDots = [5]rune{0, 0x80, 0xa0, 0xb0, 0xb8}
	leftDown  = [5]rune{0, 0x01, 0x03, 0x07, 0x47}
	rightDown = [5]rune{0, 0x08, 0x18, 0x38, 0xb8}
)

// The blocks for the heights 0 to 2 of the left and the right half, from the
// bottom up and from the top down.
var (
	blocksUp   = [3][3]rune{{' ', '▗', '▐'}, {'▖', '▄', '▟'}, {'▌', '▙', '█'}}
	blocksDown = [3][3]rune{{' ', '▝', '▐'}, {'▘', '▀', '▜'}, {'▌', '▛', '█'}}
	shades     = [5]rune{' ', '░', '▒', '▒', '█'}
)

// graph is what canvas.graph draws.
type graph struct {
	hist *history
	// top is the value at the full height.
	top float64
	// symbols is braille, block or tty.
	symbols string
	colors  *gradient
	// down draws the graph from the top down.
	down bool
	// clear leaves the cells without a sample as they are, also in a graph
	// of one row.
	clear bool
}

// graph draws g in the w columns and h rows from x and y on. A graph of one
// row has the color of each value, and a higher one the color of each row.
func (c *canvas) graph(x, y, w, h int, g graph) {
	steps := 4
	if g.symbols == "block" {
		steps = 2
	}
	if w <= 0 || h <= 0 || g.top <= 0 {
		return
	}
	// height returns the dots of the sample i, counted from the newest, and
	// its value in percent, or -1 for a sample that is not there.
	height := func(i int) (dots, percent int) {
		n := len(g.hist.v) - 1 - i
		if n < 0 {
			return -1, 0
		}
		p := min(max(float64(g.hist.v[n])/g.top, 0), 1)
		return max(int(math.Round(p*float64(h*steps))), 1), int(math.Round(p * 100))
	}
	for col := range w {
		i := 2 * (w - 1 - col)
		right, rp := height(i)
		left, lp := height(i + 1)
		if left < 0 && right < 0 && (h > 1 || g.clear) {
			continue
		}
		if h == 1 && !g.clear {
			// A small graph has a line at the bottom from the start.
			left, right = max(left, 1), max(right, 1)
		}
		for row := range h {
			// level is the row from the side where the graph starts.
			level := h - 1 - row
			if g.down {
				level = row
			}
			a, b := min(max(left-level*steps, 0), steps), min(max(right-level*steps, 0), steps)
			if a == 0 && b == 0 {
				continue
			}
			st := style{fg: g.colors.at(max(lp, rp))}
			if h > 1 {
				st.fg = g.colors.at((level + 1) * 100 / h)
			}
			c.set(x+col, y+row, symbol(g.symbols, a, b, g.down), st)
		}
	}
}

// symbol returns the character for the heights a and b of its halves.
func symbol(symbols string, a, b int, down bool) rune {
	switch {
	case symbols == "block" && down:
		return blocksDown[a][b]
	case symbols == "block":
		return blocksUp[a][b]
	case symbols == "tty":
		return shades[(a+b+1)/2]
	case down:
		return 0x2800 + leftDown[a] + rightDown[b]
	}
	return 0x2800 + leftDots[a] + rightDots[b]
}

// meter draws a bar of w cells that is full up to percent.
func (c *canvas) meter(x, y, w int, percent float64, colors *gradient, empty color) {
	full := int(math.Round(min(max(percent, 0), 100) * float64(w) / 100))
	for i := range w {
		st := style{fg: empty}
		if i < full {
			st.fg = colors.at((i + 1) * 100 / w)
		}
		c.set(x+i, y, '■', st)
	}
}

// units counts in the units of the options.
type units struct {
	// ten counts by 1000, and not by 1024.
	ten bool
}

// scale returns v below 1000 and the number of its unit.
func (u units) scale(v float64) (float64, int) {
	base := 1024.0
	if u.ten {
		base = 1000
	}
	n := 0
	for v >= 999.5 && n < 8 {
		v /= base
		n++
	}
	return v, n
}

const unitNames = " KMGTPEZY"

// size returns v bytes with three digits, as in "5.14 GiB".
func (u units) size(v float64) string {
	n, unit := u.scale(v)
	if unit == 0 {
		return strconv.Itoa(int(n)) + " Byte"
	}
	if u.ten {
		return digits(n) + " " + unitNames[unit:unit+1] + "B"
	}
	return digits(n) + " " + unitNames[unit:unit+1] + "iB"
}

// bits returns v bits per second, as in "24.4 Kibps".
func (u units) bits(v float64) string {
	n, unit := u.scale(v)
	if unit == 0 {
		return strconv.Itoa(int(n)) + " bitps"
	}
	if u.ten {
		return digits(n) + " " + unitNames[unit:unit+1] + "bps"
	}
	return digits(n) + " " + unitNames[unit:unit+1] + "ibps"
}

// short returns v bytes in at most four columns, as in "5.2M" and "68M".
func (u units) short(v float64) string {
	n, unit := u.scale(v)
	if unit == 0 {
		return strconv.Itoa(int(n)) + "B"
	}
	prec := 0
	if n < 9.95 {
		prec = 1
	}
	return strconv.FormatFloat(n, 'f', prec, 64) + unitNames[unit:unit+1]
}

// digits returns v, which is below 1000, with three digits.
func digits(v float64) string {
	switch {
	case v < 9.995:
		return strconv.FormatFloat(v, 'f', 2, 64)
	case v < 99.95:
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	return strconv.FormatFloat(v, 'f', 0, 64)
}

// percent returns v with at most two digits after the point, in a form of
// at most four columns: "0.0", "12.3" and "100".
func percent(v float64) string {
	if v < 99.95 {
		return strconv.FormatFloat(max(v, 0), 'f', 1, 64)
	}
	return strconv.FormatFloat(v, 'f', 0, 64)
}

// roundTop returns the least of 1, 2 and 5 times a power of ten that is at
// least v, in the unit of u, for the top of a graph.
func (u units) roundTop(v float64) float64 {
	base := 1024.0
	if u.ten {
		base = 1000
	}
	unit := 1.0
	for v/unit > 500 && unit < 1e24 {
		unit *= base
	}
	for _, s := range []float64{1, 2, 5, 10, 20, 50, 100, 200, 500} {
		if v <= s*unit {
			return s * unit
		}
	}
	return v
}
