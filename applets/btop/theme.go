package btop

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// depth is how many colors the terminal has.
type depth int

const (
	depth16 depth = iota
	depth256
	depthTrue
)

// color is a color as the terminal takes it: 0 for the default of the
// terminal, and otherwise a kind in the high byte and a value below it. The
// colors of a theme are lowered to the depth of the terminal when btop reads
// the theme, so that two colors that look the same are equal, and the screen
// sends nothing when one takes the place of the other.
type color uint32

const (
	kind16   = 1 << 24
	kind256  = 2 << 24
	kindTrue = 3 << 24
)

// levels holds the values of red, green and blue in the cube of 256 colors.
var levels = [6]int{0, 95, 135, 175, 215, 255}

// palette holds the usual values of the 16 colors of a terminal.
var palette = [16][3]int{
	{0, 0, 0}, {170, 0, 0}, {0, 170, 0}, {170, 85, 0}, {0, 0, 170}, {170, 0, 170}, {0, 170, 170}, {170, 170, 170},
	{85, 85, 85}, {255, 85, 85}, {85, 255, 85}, {255, 255, 85}, {85, 85, 255}, {255, 85, 255}, {85, 255, 255}, {255, 255, 255},
}

// distance returns how far the color a is from b.
func distance(a, b [3]int) int {
	d := 0
	for i := range a {
		d += (a[i] - b[i]) * (a[i] - b[i])
	}
	return d
}

// lower returns the color rgb for a terminal of the depth d.
func lower(rgb [3]int, d depth) color {
	switch d {
	case depthTrue:
		return color(kindTrue | rgb[0]<<16 | rgb[1]<<8 | rgb[2])
	case depth16:
		best := 0
		for i := range palette {
			if distance(palette[i], rgb) < distance(palette[best], rgb) {
				best = i
			}
		}
		return color(kind16 | best)
	}
	var cube [3]int
	var near [3]int
	for i, v := range rgb {
		for j, l := range levels {
			if abs(l-v) < abs(levels[cube[i]]-v) {
				cube[i] = j
			}
		}
		near[i] = levels[cube[i]]
	}
	// The 24 grays from 232 on are finer than those of the cube.
	gray := min(max((rgb[0]+rgb[1]+rgb[2])/3-3, 0)/10, 23)
	if g := 8 + 10*gray; distance([3]int{g, g, g}, rgb) < distance(near, rgb) {
		return color(kind256 | 232 + gray)
	}
	return color(kind256 | 16 + 36*cube[0] + 6*cube[1] + cube[2])
}

func abs(n int) int {
	return max(n, -n)
}

// code writes the parameters of SGR for c to b: those of the background when
// bg is true.
func (c color) code(b *strings.Builder, bg bool) {
	base := 30
	if bg {
		base = 40
	}
	v := int(c & 0xffffff)
	switch c &^ 0xffffff {
	case kind16:
		if v >= 8 {
			base += 60
			v -= 8
		}
		b.WriteString(strconv.Itoa(base + v))
	case kind256:
		b.WriteString(strconv.Itoa(base+8) + ";5;" + strconv.Itoa(v))
	case kindTrue:
		b.WriteString(strconv.Itoa(base+8) + ";2;" + strconv.Itoa(v>>16) + ";" + strconv.Itoa(v>>8&0xff) + ";" + strconv.Itoa(v&0xff))
	default:
		b.WriteString(strconv.Itoa(base + 9))
	}
}

// gradient holds a color for each value from 0 to 100.
type gradient [101]color

// at returns the color of the value v.
func (g *gradient) at(v int) color {
	return g[min(max(v, 0), 100)]
}

// theme holds the colors of a theme, by the names of a file .theme.
type theme struct {
	name  string
	one   map[string]color
	grads map[string]*gradient
}

// The names of the gradients. Each has the colors NAME_start, NAME_mid and
// NAME_end.
var gradientNames = []string{"temp", "cpu", "free", "cached", "available", "used", "download", "upload", "process"}

// defaultTheme is the theme "Default" of hail. Its colors are those of hail,
// and not those of btop.
var defaultTheme = map[string]string{
	"main_bg": "#14171c", "main_fg": "#c5cbd3", "title": "#f2f4f7", "hi_fg": "#ff8f5a",
	"selected_bg": "#2d4a63", "selected_fg": "#ffffff", "inactive_fg": "#4d5561",
	"graph_text": "#7d8794", "meter_bg": "#343a44", "proc_misc": "#58b8a4",
	"cpu_box": "#4f8a7b", "mem_box": "#8a7a4f", "net_box": "#6a6aa5", "proc_box": "#96606b", "div_line": "#3a414c",
	"temp_start": "#5f9bd6", "temp_mid": "#c08bd8", "temp_end": "#f2557a",
	"cpu_start": "#53b987", "cpu_mid": "#e8c34f", "cpu_end": "#ec5f4c",
	"free_start": "#33593f", "free_mid": "#5c9a62", "free_end": "#93d48a",
	"cached_start": "#2b566b", "cached_mid": "#4590ac", "cached_end": "#79cbe6",
	"available_start": "#6b5a2a", "available_mid": "#b0913c", "available_end": "#f0cc66",
	"used_start": "#6e3a3f", "used_mid": "#b85b58", "used_end": "#f58a78",
	"download_start": "#3b3f7d", "download_mid": "#6a70c4", "download_end": "#a7b1ff",
	"upload_start": "#6b3566", "upload_mid": "#ab5b9d", "upload_end": "#f194d5",
}

// ttyTheme holds the numbers of the 16 colors of the theme "TTY". A number
// of -1 is the default of the terminal.
var ttyTheme = map[string]int{
	"main_bg": -1, "main_fg": 7, "title": 15, "hi_fg": 9, "selected_bg": 4, "selected_fg": 15,
	"inactive_fg": 8, "graph_text": 8, "meter_bg": 8, "proc_misc": 10,
	"cpu_box": 2, "mem_box": 3, "net_box": 5, "proc_box": 1, "div_line": 8,
	"temp_start": 4, "temp_mid": 5, "temp_end": 9, "cpu_start": 2, "cpu_mid": 11, "cpu_end": 9,
	"free_start": 2, "free_end": 10, "cached_start": 6, "cached_end": 14,
	"available_start": 3, "available_end": 11, "used_start": 1, "used_end": 9,
	"download_start": 4, "download_end": 12, "upload_start": 5, "upload_end": 13,
	"process_start": 7, "process_end": 8,
}

// newTTYTheme returns the theme "TTY".
func newTTYTheme() *theme {
	t := &theme{name: "TTY", one: make(map[string]color), grads: make(map[string]*gradient)}
	for k, v := range ttyTheme {
		if v >= 0 {
			t.one[k] = color(kind16 | v)
		} else {
			t.one[k] = 0
		}
	}
	for _, n := range gradientNames {
		g := new(gradient)
		start, end := t.one[n+"_start"], t.one[n+"_end"]
		mid, ok := t.one[n+"_mid"]
		for i := range g {
			switch {
			case ok && i >= 34 && i < 67:
				g[i] = mid
			case i >= 50:
				g[i] = end
			default:
				g[i] = start
			}
		}
		t.grads[n] = g
	}
	return t
}

// parseColor reads a color of a theme: "#RRGGBB", "#BW" for a gray, or three
// numbers from 0 to 255 with spaces.
func parseColor(s string) ([3]int, bool) {
	var rgb [3]int
	s = strings.TrimSpace(s)
	if h, ok := strings.CutPrefix(s, "#"); ok {
		if len(h) == 2 {
			h += h + h
		}
		n, err := strconv.ParseUint(h, 16, 32)
		if err != nil || len(h) != 6 {
			return rgb, false
		}
		return [3]int{int(n >> 16), int(n >> 8 & 0xff), int(n & 0xff)}, true
	}
	f := strings.Fields(s)
	if len(f) != 3 {
		return rgb, false
	}
	for i, v := range f {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 255 {
			return rgb, false
		}
		rgb[i] = n
	}
	return rgb, true
}

// newTheme returns the theme with the colors vals for a terminal of the
// depth d. A color that vals does not have comes from the default theme.
func newTheme(name string, vals map[string]string, d depth) *theme {
	t := &theme{name: name, one: make(map[string]color), grads: make(map[string]*gradient)}
	rgbs := make(map[string][3]int)
	get := func(k string) ([3]int, bool) {
		v, ok := vals[k]
		if !ok {
			// Themes for an older btop lack the newer names.
			switch k {
			case "graph_text", "meter_bg":
				v, ok = vals["inactive_fg"]
			case "process_start":
				v, ok = vals["main_fg"]
			case "process_end":
				v, ok = vals["inactive_fg"]
			}
		}
		if !ok {
			v = defaultTheme[k]
		}
		return parseColor(v)
	}
	for k := range defaultTheme {
		if rgb, ok := get(k); ok {
			rgbs[k], t.one[k] = rgb, lower(rgb, d)
		}
	}
	for _, n := range gradientNames {
		start, _ := get(n + "_start")
		mid, hasMid := get(n + "_mid")
		end, hasEnd := get(n + "_end")
		if !hasEnd {
			// A color alone fills the whole gradient.
			if end = start; hasMid {
				end = mid
			}
		}
		g := new(gradient)
		for i := range g {
			a, b, at, of := start, end, i, 100
			if hasMid && hasEnd {
				if b, of = mid, 50; i > 50 {
					a, b, at = mid, end, i-50
				}
			}
			var rgb [3]int
			for j := range rgb {
				rgb[j] = a[j] + (b[j]-a[j])*at/of
			}
			g[i] = lower(rgb, d)
		}
		t.grads[n] = g
	}
	return t
}

// parseTheme reads the text of a file .theme, whose lines have the form
// theme[name]="color".
func parseTheme(text string) map[string]string {
	vals := make(map[string]string)
	for line := range strings.Lines(text) {
		line, ok := strings.CutPrefix(strings.TrimSpace(line), "theme[")
		if !ok {
			continue
		}
		k, v, ok := strings.Cut(line, "]")
		v, isValue := strings.CutPrefix(strings.TrimSpace(v), "=")
		if !ok || !isValue {
			continue
		}
		v = strings.TrimSpace(v)
		if q := v; len(q) > 0 && (q[0] == '"' || q[0] == '\'') {
			v, _, _ = strings.Cut(q[1:], q[:1])
		} else if f := strings.Fields(q); len(f) > 0 {
			v = f[0]
		}
		vals[strings.TrimSpace(k)] = v
	}
	return vals
}

// systemThemes holds the folders in which packages of btop put themes.
var systemThemes = []string{
	"/usr/local/share/btop/themes", "/usr/share/btop/themes",
	"/opt/homebrew/share/btop/themes", "/opt/local/share/btop/themes", "/usr/pkg/share/btop/themes",
}

// maxThemes bounds the themes that btop lists.
const maxThemes = 4096

// themes returns the names of the themes: "Default" and "TTY", and then the
// files .theme of the folders dirs, each name once.
func themes(inv *applet.Invocation, dirs []string) []string {
	var names []string
	for _, d := range dirs {
		fsys, rel, err := inv.Resolve(d)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, rel)
		if err != nil {
			continue
		}
		for _, e := range entries {
			n := e.Name()
			if strings.HasSuffix(n, ".theme") && !strings.ContainsAny(n, "\"\n\r") && len(names) < maxThemes {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	return append([]string{"Default", "TTY"}, slices.Compact(names)...)
}

// loadTheme returns the theme name, from the first of the folders dirs that
// has it. The name can have the suffix .theme or not, and can be a path, as
// an older btop writes it. A theme that is not there gives the default theme
// and an error.
func loadTheme(inv *applet.Invocation, name string, dirs []string, d depth) (*theme, error) {
	switch name {
	case "", "Default":
		return newTheme("Default", defaultTheme, d), nil
	case "TTY":
		return newTTYTheme(), nil
	}
	file := path.Base(name)
	if !strings.HasSuffix(file, ".theme") {
		file += ".theme"
	}
	var paths []string
	if strings.HasPrefix(name, "/") {
		paths = append(paths, name)
	}
	for _, dir := range dirs {
		paths = append(paths, path.Join(dir, file))
	}
	for _, p := range paths {
		if b, err := readFile(inv, p); err == nil {
			return newTheme(file, parseTheme(string(b)), d), nil
		}
	}
	return newTheme("Default", defaultTheme, d), fmt.Errorf("theme %q: %w", name, fs.ErrNotExist)
}
