package image

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

var full = flag.Bool("full", false, "compare all of the random input with C, and large images")

// source makes random input. The kinds of the input are the same for the port
// and for C.
type source struct {
	*rand.Rand
}

func newSource(seed uint64) source { return source{rand.New(rand.NewPCG(seed, 1))} }

func pick[T any](r source, list ...T) T { return list[r.IntN(len(list))] }

func (r source) oneIn(n int) bool { return r.IntN(n) == 0 }

func toHex(b []byte) string {
	if len(b) == 0 {
		return "-"
	}
	return hex.EncodeToString(b)
}

func deflate(b []byte) []byte {
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	_, _ = z.Write(b)
	_ = z.Close()
	return out.Bytes()
}

// damage changes some bytes.
func (r source) damage(b []byte) []byte {
	b = slices.Clone(b)
	for range 1 + r.IntN(3) {
		if len(b) == 0 {
			return b
		}
		i := r.IntN(len(b))
		switch r.IntN(5) {
		case 0:
			b[i] = byte(r.IntN(256))
		case 1:
			b = slices.Delete(b, i, min(len(b), i+1+r.IntN(4)))
		case 2:
			b = slices.Insert(b, i, byte(r.IntN(256)))
		case 3:
			b = b[:i]
		case 4:
			b[i] ^= 1 << r.IntN(8)
		}
	}
	return b
}

// sixel returns a SIXEL of about w times h pixels.
func (r source) sixel(w, h int) []byte {
	var s strings.Builder
	s.WriteByte('q')
	if r.oneIn(2) {
		fmt.Fprintf(&s, `"1;1;%d;%d`, r.IntN(w+1), r.IntN(h+1))
	}
	colours := 1 + r.IntN(6)
	for i := range colours {
		if r.oneIn(8) {
			continue
		}
		if r.oneIn(3) {
			fmt.Fprintf(&s, "#%d;1;%d;%d;%d", i, r.IntN(361), r.IntN(101), r.IntN(101))
		} else {
			fmt.Fprintf(&s, "#%d;2;%d;%d;%d", i, r.IntN(101), r.IntN(101), r.IntN(101))
		}
	}
	for y := 0; y < h; y += 6 {
		for range 1 + r.IntN(3) {
			fmt.Fprintf(&s, "#%d", r.IntN(colours+1))
			for x := 0; x < w; {
				n := 1 + r.IntN(w-x)
				c := byte('?' + r.IntN(64))
				if r.oneIn(3) {
					c = '~'
				}
				if n > 3 || r.oneIn(4) {
					fmt.Fprintf(&s, "!%d%c", n, c)
				} else {
					s.WriteString(strings.Repeat(string(c), n))
				}
				x += n
			}
			s.WriteByte('$')
		}
		s.WriteByte('-')
	}
	return []byte(s.String())
}

// hostileSIXEL returns a SIXEL with numbers and characters that do not belong
// there.
func (r source) hostileSIXEL() []byte {
	number := func() string {
		return pick(r, "", "0", "1", "2", "5", "17", "100", "101", "360", "361", "1023", "1024", "1025", "9999", "10000", "10001",
			"65535", "65536", "4294967295", "4294967296", "99999999999999999999999", "+3", "-3", " 7", "00000000000000000000000000000012",
			"0000000000000000000000000000012")
	}
	var s strings.Builder
	s.WriteString(pick(r, "q", "q", "q", "q", "", "p"))
	for range r.IntN(14) {
		switch r.IntN(9) {
		case 0:
			s.WriteByte('"')
			for i := range r.IntN(6) {
				if i > 0 {
					s.WriteByte(';')
				}
				s.WriteString(number())
			}
		case 1, 2:
			fmt.Fprintf(&s, "#%s", number())
			if r.oneIn(2) {
				fmt.Fprintf(&s, ";%s;%s;%s;%s", pick(r, "1", "2", number()), number(), number(), number())
			}
		case 3:
			fmt.Fprintf(&s, "!%s%c", number(), pick(r, '~', '?', 'A', '-', 0, 0xff))
		case 4:
			s.WriteString(strings.Repeat("-", 1+r.IntN(3)))
		case 5:
			s.WriteByte('$')
		case 6:
			s.WriteByte(byte(r.IntN(256)))
		default:
			s.WriteByte(byte('?' + r.IntN(64)))
		}
	}
	if r.oneIn(200) {
		s.WriteString(strings.Repeat("-", 1700))
	}
	return []byte(s.String())
}

// chunk returns a chunk of a PNG.
func chunk(name string, data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	out = append(append(out, name...), data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

func (r source) bytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.IntN(256))
	}
	return b
}

type pngKind struct {
	depth, colour, channels int
}

var pngKinds = []pngKind{
	{1, 0, 1}, {2, 0, 1}, {4, 0, 1}, {8, 0, 1}, {16, 0, 1},
	{8, 2, 3}, {16, 2, 3},
	{1, 3, 1}, {2, 3, 1}, {4, 3, 1}, {8, 3, 1},
	{8, 4, 2}, {16, 4, 2}, {8, 6, 4}, {16, 6, 4},
}

// png returns a PNG that libpng reads well. Version 1.6.59 mixes the rows of an
// interlaced picture with 16 bits (png_image_read_direct_scaled copies a row that
// has only the pixels of one pass), and this package does not.
func (r source) png(w, h, odd int) []byte {
	for {
		b := r.anyPNG(w, h, odd)
		if len(b) < 29 || b[24] != 16 || b[28] != 1 {
			return b
		}
	}
}

// anyPNG returns a PNG of the size w, h with random pixels, and with chunks that
// matter for the colours. odd is how often something is wrong: one time in odd.
func (r source) anyPNG(w, h, odd int) []byte {
	k := pick(r, pngKinds...)
	interlaced := byte(b2i(r.oneIn(3)))
	header := binary.BigEndian.AppendUint32(nil, uint32(w))
	header = binary.BigEndian.AppendUint32(header, uint32(h))
	header = append(header, byte(k.depth), byte(k.colour), 0, 0, interlaced)
	if r.oneIn(odd * 2) {
		header[r.IntN(len(header))] = byte(r.IntN(20))
	}

	size := func() int {
		if r.oneIn(odd) {
			return r.IntN(9)
		}
		return -1
	}
	length := func(n int) int {
		if s := size(); s >= 0 {
			return s
		}
		return n
	}
	gamma := func() []byte {
		return binary.BigEndian.AppendUint32(nil, pick[uint32](r, 45455, 45455, 100000, 0, 1, 16, 22222, 43000, 47000, 55555, 200000, 5000000, 0x7fffffff, 0x80000000))
	}
	entries := pick(r, 1, 2, 4, 16, 100, 256, 1<<min(k.depth, 8))
	var settings [][]byte
	add := func(name string, data []byte) {
		if n := length(len(data)); n < len(data) {
			data = data[:n]
		}
		c := chunk(name, data)
		if r.oneIn(odd) {
			c[len(c)-1]++
		}
		settings = append(settings, c)
	}
	if k.colour == 3 || r.oneIn(8) {
		if r.oneIn(odd) {
			entries += 200
		}
		add("PLTE", r.bytes(entries*3))
	}
	before := len(settings)
	for range r.IntN(4) {
		switch r.IntN(8) {
		case 0:
			add("gAMA", gamma())
		case 1:
			add("sRGB", []byte{byte(r.IntN(5))})
		case 2:
			add("cICP", r.bytes(4))
		case 3:
			n := k.channels
			top := k.depth
			if k.colour == 3 {
				n, top = 3, 8
			}
			b := make([]byte, n)
			for i := range b {
				b[i] = byte(1 + r.IntN(top))
			}
			add("sBIT", b)
		case 4:
			b := r.bytes(6)
			if k.depth == 8 {
				b[0], b[2], b[4] = 0, 0, 0
			}
			add("bKGD", b)
		case 5:
			add(pick(r, "tEXt", "zTXt", "iCCP", "pHYs", "tIME", "abCd", "ABCD", "vpAg", "cHRM", "eXIf"), r.bytes(r.IntN(40)))
		default:
			switch k.colour {
			case 0:
				add("tRNS", []byte{0, byte(r.IntN(1 << min(k.depth, 8)))})
			case 2:
				add("tRNS", []byte{0, 1, 0, 1, 0, 1})
			default:
				add("tRNS", r.bytes(1+r.IntN(entries)))
			}
		}
	}
	// Some chunks count only before the palette.
	if before == 1 && r.oneIn(2) {
		r.Shuffle(len(settings), func(i, j int) { settings[i], settings[j] = settings[j], settings[i] })
	}

	var rows []byte
	reader := pngReader{width: uint32(w), height: uint32(h), interlaced: interlaced == 1}
	few := r.oneIn(2)
	for _, p := range reader.passes() {
		pw, ph := p.size(uint32(w), uint32(h))
		if pw == 0 {
			continue
		}
		for range ph {
			filter := byte(r.IntN(5))
			if r.oneIn(odd * 20) {
				filter = byte(r.IntN(256))
			}
			rows = append(rows, filter)
			row := r.bytes((int(pw)*k.depth*k.channels + 7) / 8)
			if few {
				for i := range row {
					row[i] &= 1
				}
			}
			rows = append(rows, row...)
		}
	}
	if r.oneIn(odd) {
		rows = append(rows, r.bytes(r.IntN(10))...)
	} else if r.oneIn(odd) {
		rows = rows[:r.IntN(len(rows)+1)]
	}
	data := deflate(rows)
	if r.oneIn(odd) {
		data = append(data, r.bytes(1+r.IntN(8))...)
	} else if r.oneIn(odd) {
		data = r.damage(data)
	}

	out := []byte("\x89PNG\r\n\x1a\n")
	out = append(out, chunk("IHDR", header)...)
	for _, s := range settings {
		out = append(out, s...)
	}
	for len(data) > 0 {
		n := len(data)
		if r.oneIn(2) {
			n = 1 + r.IntN(n)
		}
		c := chunk("IDAT", data[:n])
		if r.oneIn(odd * 2) {
			c[len(c)-2]++
		}
		out = append(out, c...)
		data = data[n:]
		if r.oneIn(odd * 2) {
			out = append(out, chunk(pick(r, "tEXt", "PLTE", "IDAT", "ABCD"), nil)...)
		}
	}
	if !r.oneIn(odd) {
		out = append(out, chunk("IEND", nil)...)
	}
	if r.oneIn(odd * 2) {
		out = r.damage(out)
	}
	return out
}

// rgba returns pixels, where some are transparent.
func (r source) rgba(w, h int) []byte {
	b := make([]byte, w*h*4)
	how := r.IntN(4)
	for i := range w * h {
		x, y := i%w, i/w
		p := b[i*4:]
		switch how {
		case 0:
			copy(p, r.bytes(4))
		case 1:
			p[0], p[1], p[2], p[3] = byte(x*255/w), byte(y*255/h), byte((x+y)*3), 255
		case 2:
			p[0], p[1], p[2], p[3] = byte(x*4), 200, byte(y), byte(x*255/w)
		case 3:
			p[0], p[1], p[2], p[3] = 10, byte(r.IntN(3)*100), 250, 255
			if x < w/2 && y < h/2 {
				p[3] = 0
			}
		}
	}
	return b
}

// kittyUpload returns the sequences that send an image of about w times h pixels.
// keys is more control data.
func (r source) kittyUpload(w, h int, keys string) [][]byte {
	var data []byte
	control := keys
	switch r.IntN(4) {
	case 0:
		data = r.rgba(w, h)
		control += fmt.Sprintf(",s=%d,v=%d", w, h)
	case 1:
		data = r.bytes(w * h * 3)
		control += fmt.Sprintf(",f=24,s=%d,v=%d", w, h)
	case 2:
		data = r.rgba(w, h)
		control += fmt.Sprintf(",f=32,s=%d,v=%d", w, h)
		data = deflate(data)
		control += ",o=z"
	case 3:
		data = r.png(w, h, 50)
		control += ",f=100"
		if r.oneIn(2) {
			control += fmt.Sprintf(",o=z,S=%d", len(data))
			data = deflate(data)
		}
	}
	text := []byte(base64.StdEncoding.EncodeToString(data))
	if r.oneIn(4) {
		text = bytes.TrimRight(text, "=")
	}
	if r.oneIn(3) && len(text) > 8 {
		at := 4 * (1 + r.IntN(len(text)/4-1))
		last := "Gm=0;"
		if r.oneIn(3) {
			last = "Gq=1,m=0;"
		}
		return [][]byte{
			append([]byte("G"+control+",m=1;"), text[:at]...),
			append([]byte(last), text[at:]...),
		}
	}
	return [][]byte{append([]byte("G"+control+";"), text...)}
}

// kittyPlace returns control data that says where an image goes.
func (r source) kittyPlace() string {
	var s strings.Builder
	key := func(name string, top int) {
		if r.oneIn(3) {
			fmt.Fprintf(&s, ",%s=%d", name, r.IntN(top))
		}
	}
	key("p", 4)
	key("x", 12)
	key("y", 12)
	key("w", 40)
	key("h", 40)
	key("X", 10)
	key("Y", 20)
	key("c", 9)
	key("r", 6)
	key("C", 2)
	key("q", 4)
	return s.String()
}

// hostileKitty returns a sequence with keys and values that do not belong there.
func (r source) hostileKitty() []byte {
	var s strings.Builder
	s.WriteByte('G')
	for i := range r.IntN(6) {
		if i > 0 || r.oneIn(20) {
			s.WriteByte(',')
		}
		if r.oneIn(8) {
			s.WriteString(pick(r, "", "a", "a=", "=", "==1", "a:1", "\x00", "zz=1", "i=1\x00,i=2", "G=1"))
			continue
		}
		s.WriteByte(pick(r, []byte("aaaftodSsvxywhXYcriIpqmCzUPQHVJ")...))
		s.WriteByte('=')
		s.WriteString(pick(r, "0", "1", "1", "2", "3", "24", "32", "100", "T", "t", "d", "p", "q", "z", "a", "A", "i", "I", "x", "TT",
			"-1", "-0", "+1", " 1", "1 ", "01", "0x1", "65535", "65536", "4294967295", "4294967296", "-2147483648", "-2147483649",
			"2147483648", "9223372036854775808", "99999999999999999999999", "+", "\t3", "\v3", "\n4", "_1", "1_0"))
	}
	if r.oneIn(2) {
		s.WriteByte(';')
		s.WriteString(pick(r, "", "AAAA", "/////w==", "////", "A", "AA", "A=", "A A A A", "////////////////", ";", "AAAA====", "AAA=AAAA", "*"))
	}
	return []byte(s.String())
}

// scenario returns the lines of a story on one screen.
func (r source) scenario(steps int) []string {
	sx, sy := 6+r.IntN(20), 3+r.IntN(10)
	lines := []string{fmt.Sprintf("new %d %d %d", sx, sy, pick(r, 0, 3, 30))}
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	apc := func(parser int, list ...[]byte) {
		for _, b := range list {
			add("apc %d %s", parser, toHex(b))
		}
	}
	tty := func(i int) {
		x, y := pick(r, 0, 5, 8, 10), pick(r, 0, 7, 12, 20)
		add("tty %d %d %d %d %d", i, pick(r, 0, 1, 1, 2, 2, 3)|r.IntN(8)*4&^32, pick(r, 256, 256, 16, 8, 2, -1), x, y)
	}
	add("win %d %d", pick(r, 0, 4, 8, 9), pick(r, 0, 6, 16, 17))
	if r.oneIn(4) {
		add("opt %d %d %d", pick(r, 4000, 100000, 1<<26), pick(r, 1, 3, 5, 1000), pick(r, 0, 5000, 20000, 1<<30))
	}
	tty(0)
	tty(1)
	alternate := false
	draw := func(i int) {
		if r.oneIn(2) {
			add("draw %d 0 0 %d %d", i, sx, sy)
			return
		}
		x, y := r.IntN(sx), r.IntN(sy)
		add("draw %d %d %d %d %d", i, x, y, 1+r.IntN(sx-x), 1+r.IntN(sy-y))
	}
	for range steps {
		w, h := 1+r.IntN(60), 1+r.IntN(60)
		if r.oneIn(3) {
			add("cur %d %d", r.IntN(sx+1), r.IntN(sy))
		}
		upper := r.IntN(sy)
		lower := upper + r.IntN(sy-upper)
		x, y := r.IntN(sx), r.IntN(sy)
		switch r.IntN(24) {
		case 0, 1, 2:
			add("dcs %d %s", r.IntN(3), toHex(r.sixel(w, h)))
		case 3, 4:
			id := pick(r, "", ",i=1", ",i=2", ",i=3", ",i=4294967295")
			apc(r.IntN(2), r.kittyUpload(w, h, "a=T"+id+r.kittyPlace())...)
		case 5:
			apc(r.IntN(2), r.kittyUpload(w, h, pick(r, "a=t", "a=t", "a=q", "m=0")+fmt.Sprintf(",i=%d", r.IntN(4)))...)
		case 6, 7, 8:
			apc(r.IntN(2), fmt.Appendf(nil, "Ga=p,i=%d%s", 1+r.IntN(3), r.kittyPlace()))
		case 9:
			apc(r.IntN(2), fmt.Appendf(nil, "Ga=d,d=%s,i=%d,p=%d", pick(r, "a", "A", "i", "I", "I", "z"), r.IntN(4), r.IntN(3)))
		case 10:
			apc(r.IntN(2), r.hostileKitty())
		case 11:
			add("region %d %d", upper, lower)
		case 12:
			add("grid %s %d %d", pick(r, "up", "up", "down"), upper, lower)
		case 13:
			add("grid clear %d %d %d %d", x, y, 1+r.IntN(sx-x), 1+r.IntN(sy-y))
		case 14:
			add("grid %s %d %d", pick(r, "insl", "dell"), y, 1+r.IntN(sy-y))
		case 15:
			add("grid %s %d %d %d", pick(r, "inslr", "dellr"), lower, upper, 1+r.IntN(lower-upper+1))
		case 16:
			add("grid %s %d %d %d", pick(r, "insc", "delc"), x, y, 1+r.IntN(sx-x))
		case 17:
			switch r.IntN(8) {
			case 0:
				add("grid clearhistory")
			case 1:
				add("grid viewhistory")
			case 2:
				add("grid collect %d", r.IntN(2))
			case 3, 4:
				if !alternate {
					add("grid reflow %d", sx)
				}
			default:
				if !alternate {
					sx = 6 + r.IntN(24)
					add("grid width %d", sx)
					add("cur 0 0")
				}
			}
		case 18:
			alternate = !alternate
			add("alt %d", b2i(alternate))
		case 19:
			add("copy %d %d %d %d", x, y, 1+r.IntN(sx-x), 1+r.IntN(sy))
		case 20:
			i := r.IntN(2)
			switch r.IntN(6) {
			case 0:
				tty(i)
			case 1:
				add("size %d", i)
			case 2:
				add("release %d %d", i, r.IntN(2))
			case 3:
				add("end %d", i)
			default:
				add("scroll %d %d %d %d %d %d", i, pick(r, 0, 3, 3, 5), upper+1, sx+3, lower-upper+1, r.IntN(5)-2)
			}
		default:
			draw(r.IntN(2))
		}
		if r.oneIn(3) {
			draw(r.IntN(2))
		}
		if r.oneIn(4) {
			for i := range 2 {
				add("text %d %d %d", i, r.IntN(sx), r.IntN(sy+2))
			}
		}
	}
	return lines
}

func TestScenarios(t *testing.T) {
	t.Parallel()
	bin := build(t)
	n := 400
	if !*full {
		n = 60
	}
	lines := make([]string, 0, n*200)
	for seed := range n {
		lines = append(lines, newSource(uint64(seed)).scenario(60)...)
	}
	lines = append(lines, "new 5 5 5")
	got := compare(t, bin, lines, true)
	has := func(s string) int { return answered(got, func(a string) bool { return strings.Contains(a, s) }) }
	t.Logf("%d lines: %d with a SIXEL, %d with an upload, %d with an answer, %d that made room",
		len(lines), has(" S 1b"), has(" P 1b5f47613d74"), has("reply"), has("clients"))
	if left := has("left"); left > 0 {
		t.Errorf("%d scenarios left images behind", left)
	}
}

// isLateFault reports whether line is a PNG that C takes and this package does
// not, because the compressed data has a fault after the last pixel. If the
// pixels are there, they must be the same.
func isLateFault(line, want string) bool {
	f := strings.Split(line, " ")
	if f[0] != "png" || strings.HasPrefix(want, "none") {
		return false
	}
	b, err := hex.DecodeString(f[2])
	if err != nil {
		return false
	}
	r := openPNG(b)
	if r == nil {
		return false
	}
	out, ok := r.pixels()
	d := driver{}
	d.pixels(out, int(r.width), int(r.height))
	return !ok && (out == nil || d.out.String() == want)
}

func TestReaders(t *testing.T) {
	t.Parallel()
	bin := build(t)
	good := func(s string) bool { return !strings.HasPrefix(s, "none") }
	for _, test := range []struct {
		name string
		n    int
		make func(r source) string
	}{
		{"SIXEL", 5000, func(r source) string { return "parse " + toHex(r.sixel(1+r.IntN(50), 1+r.IntN(40))) }},
		{"damaged SIXEL", 10000, func(r source) string { return "parse " + toHex(r.damage(r.sixel(1+r.IntN(30), 1+r.IntN(20)))) }},
		{"hostile SIXEL", 30000, func(r source) string { return "parse " + toHex(r.hostileSIXEL()) }},
		{"PNG", 10000, func(r source) string {
			return "png 1000000 " + toHex(r.png(1+r.IntN(30), 1+r.IntN(30), 1000000))
		}},
		{"damaged PNG", 40000, func(r source) string {
			return fmt.Sprintf("png %d %s", pick(r, 1000000, 1000), toHex(r.png(1+r.IntN(12), 1+r.IntN(12), 12)))
		}},
		{"raw", 10000, func(r source) string {
			w, h, format := r.IntN(12), r.IntN(12), pick(r, 24, 32, 32, 8)
			data := r.bytes(w * h * format / 8)
			z := r.oneIn(2)
			if z {
				data = deflate(data)
			}
			if r.oneIn(4) {
				data = r.damage(data)
			}
			return fmt.Sprintf("raw %d %d %d %d %d %s", pick(r, 1000000, 400), format, w, h, b2i(z), toHex(data))
		}},
		{"base64", 40000, func(r source) string {
			text := []byte(base64.StdEncoding.EncodeToString(r.bytes(r.IntN(12))))
			switch r.IntN(4) {
			case 0:
				text = bytes.TrimRight(text, "=")
			case 1:
				text = r.damage(text)
			case 2:
				for range 1 + r.IntN(3) {
					text = slices.Insert(text, r.IntN(len(text)+1), pick[byte](r, ' ', '\n', '=', 0, 'A', '\v'))
				}
			}
			return fmt.Sprintf("base64 %d %s", pick(r, 1000, 1000, 5), toHex(text))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if !*full {
				test.n /= 10
			}
			lines := []string{"new 5 5 5"}
			for i := range test.n {
				lines = append(lines, test.make(newSource(uint64(i))))
			}
			late := 0
			got := compareExcept(t, bin, lines, false, func(line, want string) bool {
				if !isLateFault(line, want) {
					return false
				}
				late++
				return true
			})
			t.Logf("%d inputs, %d are good, C takes %d more with a fault after the pixels", test.n, answered(got[1:], good), late)
			if late > test.n/200 {
				t.Errorf("%d differences are too many", late)
			}
		})
	}
}

// TestUploadBytes compares an upload to a terminal byte for byte. Random pixels do
// not get smaller, so neither side compresses them.
func TestUploadBytes(t *testing.T) {
	t.Parallel()
	r := newSource(1)
	lines := make([]string, 0, 16)
	lines = append(lines, "new 20 10 0", "win 8 16", "tty 0 1 256 8 16")
	for i, size := range [][2]int{{8, 16}, {16, 48}, {32, 32}, {24, 48}, {40, 80}} {
		w, h := size[0], size[1]
		lines = append(lines, fmt.Sprintf("apc 0 %s", toHex(fmt.Appendf(nil, "Ga=T,C=1,i=%d,s=%d,v=%d;%s", i+1, w, h,
			base64.StdEncoding.EncodeToString(r.bytes(w*h*4))))), "draw 0 0 0 20 10")
	}
	got := compare(t, build(t), lines, false)
	if n := answered(got, func(s string) bool { return strings.Contains(s, toHex([]byte("f=32,s="))) }); n != 5 {
		t.Errorf("%d uploads without compression, want 5", n)
	}
}

// TestLargeImages compares images that are larger than an upload to a terminal or
// than the cache for SIXEL.
func TestLargeImages(t *testing.T) {
	t.Parallel()
	if !*full {
		t.Skip("large images take many seconds, -full compares them")
	}
	r := newSource(7)
	pixel := base64.StdEncoding.EncodeToString(r.rgba(5, 5))
	place := func(format string, args ...any) string {
		return "apc 0 " + toHex([]byte("G"+fmt.Sprintf(format, args...)+";"+pixel))
	}
	draw := []string{"draw 0 0 0 1500 3", "draw 0 1200 1 200 2", "draw 1 0 0 1500 3", "draw 1 1240 0 20 3"}
	lines := make([]string, 0, 32)
	lines = append(lines, "new 1500 3 5", "win 8 16", "tty 0 1 256 8 16", "tty 1 2 256 8 16", place("a=T,i=1,s=5,v=5,c=1400,r=2,C=1"))
	lines = append(lines, draw...)
	lines = append(lines, "cur 100 1", place("a=T,i=2,s=5,v=5,c=1300,C=1"))
	lines = append(lines, draw...)

	// The cells of the terminal are ten times those of the window. The first
	// two images fill the cache, and the last one is too large for it.
	lines = append(lines, "new 200 60 0", "opt 268435456 1000 1073741824", "win 8 16", "tty 1 2 256 80 160")
	for i, size := range [][2]int{{420, 420}, {420, 420}, {590, 600}} {
		lines = append(lines, "cur 0 0", "dcs 0 "+toHex(r.sixel(size[0], size[1])), fmt.Sprintf("draw 1 %d 2 3 2", i))
	}
	got := compare(t, build(t), lines, true)
	if last := got[len(got)-1]; !strings.Contains(last, " S 1b") {
		t.Errorf("no SIXEL of the largest image: %.200s", last)
	}
}

func TestInterlacedPNG(t *testing.T) {
	t.Parallel()
	const w, h = 11, 9
	r := newSource(3)
	rows := r.bytes(w * h * 8)
	file := func(interlaced byte) []byte {
		header := binary.BigEndian.AppendUint32(nil, w)
		header = append(binary.BigEndian.AppendUint32(header, h), 16, 6, 0, 0, interlaced)
		var data []byte
		p := pngReader{interlaced: interlaced == 1}
		for _, p := range p.passes() {
			pw, ph := p.size(w, h)
			for y := range ph {
				if pw == 0 {
					continue
				}
				data = append(data, 0)
				for x := range pw {
					at := ((p.y+y*p.dy)*w + p.x + x*p.dx) * 8
					data = append(data, rows[at:at+8]...)
				}
			}
		}
		return slices.Concat([]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", header), chunk("IDAT", deflate(data)), chunk("IEND", nil))
	}
	want, _, _ := decodePNG(file(0), 1<<20, false, 0)
	got, gw, gh := decodePNG(file(1), 1<<20, false, 0)
	if want == nil || gw != w || gh != h || !bytes.Equal(got, want) {
		t.Errorf("the interlaced picture of %d times %d differs from the other one", gw, gh)
	}
}
