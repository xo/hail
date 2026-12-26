package image

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"io"
	"math"
)

// C tmux reads a PNG with the simplified interface of libpng, and asks for eight
// bits of sRGB with an alpha channel. image/png of the standard library gives
// other results, so this file reads the chunks and the rows itself:
//
//   - libpng ignores a chunk that has a fault when the picture does not need it.
//     image/png refuses many of these files.
//   - libpng changes the colours by the gamma of the file. A file with 16 bits
//     and no gamma counts as linear.
//
// One result differs. libpng 1.6.59 mixes the rows of an interlaced picture with
// 16 bits, and here they are right.

// maxPNGSide is the largest width and height that libpng reads.
const maxPNGSide = 1000000

// The colour types of a PNG. They are sets of the first three bits.
const (
	pngPalette = 1
	pngColour  = 2
	pngAlpha   = 4

	pngIndexed = pngPalette | pngColour
)

// The gammas of libpng have five digits after the point.
const (
	gammaOne    = 100000
	gammaSRGB   = 220000
	gammaFile   = 45455
	gammaLinear = gammaOne
	// maxGammaBits is how many bits of a sample of 16 bits count.
	maxGammaBits = 11
)

type pngReader struct {
	// data is what is not read yet.
	data []byte

	width, height uint32
	depth, colour byte
	interlaced    bool

	palette [256][4]byte
	entries int
	// hasPalette says that a PLTE was good. key is the colour that is
	// transparent, if hasKey is set.
	hasPalette, hasKey bool
	key                [3]uint16
	// gamma is the gamma of the file, or 0. significant is the most bits of a
	// colour that count, or 0.
	gamma       int32
	significant byte
	seen        map[string]bool

	// left is what is not read of the current IDAT. failed says that the file
	// ends too early or that a checksum of an IDAT is wrong.
	left   []byte
	failed bool
}

// next returns the name and the data of the next chunk. crc says whether the
// checksum agrees. ok is false when libpng gives up.
func (r *pngReader) next() (name string, body []byte, crc, ok bool) {
	if len(r.data) < 8 {
		return "", nil, false, false
	}
	size := binary.BigEndian.Uint32(r.data)
	name = string(r.data[4:8])
	for i := range 4 {
		if c := name[i] &^ 0x20; c < 'A' || c > 'Z' || i == 2 && name[i] != c {
			return "", nil, false, false
		}
	}
	if uint64(len(r.data)) < 12+uint64(size) {
		return "", nil, false, false
	}
	end := 8 + int(size)
	crc = crc32.ChecksumIEEE(r.data[4:end]) == binary.BigEndian.Uint32(r.data[end:])
	body = r.data[8:end]
	r.data = r.data[end+4:]
	return name, body, crc, true
}

// readPNG returns the pixels of a PNG, or nil.
func readPNG(data []byte, limit uint64) (pixels []byte, width, height uint32) {
	r := openPNG(data)
	if r == nil || uint64(r.width)*uint64(r.height) > limit/4 {
		return nil, 0, 0
	}
	pixels, ok := r.pixels()
	if !ok {
		return nil, 0, 0
	}
	return pixels, r.width, r.height
}

// openPNG reads what comes before the pixels. It returns nil for a fault.
func openPNG(data []byte) *pngReader {
	data, ok := bytes.CutPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	if !ok {
		return nil
	}
	r := &pngReader{data: data, seen: map[string]bool{}}
	if !r.header() {
		return nil
	}
	for {
		name, body, crc, ok := r.next()
		switch {
		case !ok:
			return nil
		case name == "IDAT":
			if !crc || r.colour == pngIndexed && !r.hasPalette {
				return nil
			}
			r.left = body
			return r
		case !r.setting(name, body, crc):
			return nil
		}
	}
}

// header reads the IHDR.
func (r *pngReader) header() bool {
	name, body, crc, ok := r.next()
	if !ok || !crc || name != "IHDR" || len(body) != 13 {
		return false
	}
	r.width, r.height = binary.BigEndian.Uint32(body), binary.BigEndian.Uint32(body[4:])
	r.depth, r.colour, r.interlaced = body[8], body[9], body[12] == 1
	if r.width == 0 || r.height == 0 || r.width > maxPNGSide || r.height > maxPNGSide {
		return false
	}
	switch r.depth {
	case 1, 2, 4:
		ok = r.colour == 0 || r.colour == pngIndexed
	case 8:
	case 16:
		ok = r.colour != pngIndexed
	default:
		ok = false
	}
	switch r.colour {
	case 0, pngColour, pngIndexed, pngAlpha, pngColour | pngAlpha:
	default:
		ok = false
	}
	return ok && body[10] == 0 && body[11] == 0 && body[12] <= 1
}

// setting reads a chunk before the first IDAT. It returns false for a fault that
// libpng does not ignore.
func (r *pngReader) setting(name string, body []byte, crc bool) bool {
	if name == "PLTE" {
		return r.readPalette(body, crc)
	}
	if name[0]&0x20 == 0 {
		// No other chunk that a reader must know can be here.
		return false
	}
	if !crc || r.seen[name] {
		return true
	}
	switch name {
	case "tRNS":
		r.seen[name] = r.readTransparency(body)
	case "bKGD":
		r.seen[name] = r.isBackground(body)
	case "cICP":
		r.seen[name] = !r.hasPalette && len(body) == 4
	case "sBIT":
		r.seen[name] = !r.hasPalette && r.readSignificant(body)
	case "gAMA":
		if r.hasPalette || len(body) != 4 || binary.BigEndian.Uint32(body) > math.MaxInt32 {
			break
		}
		r.seen[name] = true
		if r.gamma == 0 {
			r.gamma = int32(binary.BigEndian.Uint32(body))
		}
	case "sRGB":
		if r.hasPalette || len(body) != 1 || body[0] > 3 {
			break
		}
		r.seen[name] = true
		if !r.seen["cICP"] || r.gamma == 0 {
			r.gamma = gammaFile
		}
	}
	return true
}

func (r *pngReader) readPalette(body []byte, crc bool) bool {
	needed := r.colour == pngIndexed
	switch {
	case needed && !crc:
		return false
	case r.hasPalette, r.colour&pngColour == 0, len(body) > 3*256, len(body)%3 != 0:
		return !needed
	case !needed && (r.seen["tRNS"] || r.seen["bKGD"]):
		return true
	}
	for i := range r.palette {
		r.palette[i] = [4]byte{3: 255}
	}
	r.entries = len(body) / 3
	if needed {
		r.entries = min(r.entries, 1<<r.depth)
	}
	if r.entries == 0 {
		return false
	}
	for i := range r.entries {
		copy(r.palette[i][:], body[3*i:3*i+3])
	}
	r.hasPalette = true
	return true
}

func (r *pngReader) readTransparency(body []byte) bool {
	switch r.colour {
	case 0:
		if len(body) != 2 {
			return false
		}
		r.key = [3]uint16{binary.BigEndian.Uint16(body)}
		r.hasKey = true
	case pngColour:
		if len(body) != 6 {
			return false
		}
		for i := range r.key {
			r.key[i] = binary.BigEndian.Uint16(body[2*i:])
		}
		r.hasKey = true
	case pngIndexed:
		if !r.hasPalette || len(body) == 0 || len(body) > r.entries {
			return false
		}
		for i, a := range body {
			r.palette[i][3] = a
		}
	default:
		return false
	}
	return true
}

// isBackground reports whether libpng accepts a bKGD, which has an effect on the
// chunks after it.
func (r *pngReader) isBackground(body []byte) bool {
	if r.colour&pngColour == 0 || r.colour == pngIndexed {
		return true
	}
	return len(body) == 6 && (r.depth > 8 || body[0]|body[2]|body[4] == 0)
}

func (r *pngReader) readSignificant(body []byte) bool {
	depth, n := r.depth, r.channels()
	if r.colour == pngIndexed {
		depth, n = 8, 3
	}
	if len(body) != n {
		return false
	}
	for _, b := range body {
		if b == 0 || b > depth {
			return false
		}
	}
	r.significant = body[0]
	if r.colour&pngColour != 0 {
		r.significant = max(body[0], body[1], body[2])
	}
	return true
}

func (r *pngReader) channels() int {
	switch r.colour {
	case pngColour:
		return 3
	case pngAlpha:
		return 2
	case pngColour | pngAlpha:
		return 4
	}
	return 1
}

// Read gives the data of the IDAT chunks, which follow each other.
func (r *pngReader) Read(p []byte) (int, error) {
	for len(r.left) == 0 {
		name, body, crc, ok := r.next()
		if !ok || !crc || name != "IDAT" {
			r.failed = true
			return 0, io.ErrUnexpectedEOF
		}
		r.left = body
	}
	n := copy(p, r.left)
	r.left = r.left[n:]
	return n, nil
}

// ReadByte makes zlib read only the bytes that it needs.
func (r *pngReader) ReadByte() (byte, error) {
	var b [1]byte
	_, err := r.Read(b[:])
	return b[0], err
}

// pass is the pixels of a step of an interlaced file: the first one, and the
// distance between two of them.
type pass struct{ x, y, dx, dy uint32 }

func (r *pngReader) passes() []pass {
	if !r.interlaced {
		return []pass{{0, 0, 1, 1}}
	}
	return []pass{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}
}

// size returns the pixels of the pass in a picture of w times h.
func (p pass) size(w, h uint32) (pw, ph uint32) {
	if w <= p.x || h <= p.y {
		return 0, 0
	}
	return (w - p.x + p.dx - 1) / p.dx, (h - p.y + p.dy - 1) / p.dy
}

// pixels reads the rows. ok is false for a fault, and the result is then nil if
// the fault is before the last row.
func (r *pngReader) pixels() (out []byte, ok bool) {
	bits := uint64(r.channels()) * uint64(r.depth)
	var total uint64
	for _, p := range r.passes() {
		w, h := p.size(r.width, r.height)
		if w > 0 {
			total += (1 + (uint64(w)*bits+7)/8) * uint64(h)
		}
	}
	if total > uint64(len(r.left)+len(r.data))*maxExpansion {
		return nil, false
	}
	z, err := zlib.NewReader(r)
	if err != nil {
		return nil, false
	}

	out = make([]byte, uint64(r.width)*uint64(r.height)*4)
	convert := r.converter()
	// A row and the one before it. Each starts with the byte of the filter.
	size := 1 + (uint64(r.width)*bits+7)/8
	row, last := make([]byte, size), make([]byte, size)
	for _, p := range r.passes() {
		w, h := p.size(r.width, r.height)
		if w == 0 {
			continue
		}
		n := 1 + (uint64(w)*bits+7)/8
		clear(last)
		for y := range h {
			if _, err := io.ReadFull(z, row[:n]); err != nil {
				return nil, false
			}
			if !unfilter(row[:n], last[:n], int(bits+7)/8) {
				return nil, false
			}
			at := (uint64(p.y+y*p.dy)*uint64(r.width) + uint64(p.x)) * 4
			for x := range w {
				convert(row[1:n], x, out[at:at+4])
				at += uint64(p.dx) * 4
			}
			row, last = last, row
		}
	}

	// More data than the picture needs does no harm, and then a wrong checksum
	// does not either. The end of the stream must be there. libpng also takes
	// some streams with a fault after the last pixel that end up here as bad,
	// because compress/flate reads ahead: it can say so before it gives the
	// data that comes before the fault.
	extra, err := io.Copy(io.Discard, z)
	return out, !r.failed && (err == nil || extra > 0)
}

// unfilter undoes the filter of a row, where bpp bytes make a pixel.
func unfilter(row, last []byte, bpp int) bool {
	filter := row[0]
	row, last = row[1:], last[1:]
	switch filter {
	case 0:
	case 1:
		for i := bpp; i < len(row); i++ {
			row[i] += row[i-bpp]
		}
	case 2:
		for i := range row {
			row[i] += last[i]
		}
	case 3:
		for i := range row {
			left := 0
			if i >= bpp {
				left = int(row[i-bpp])
			}
			row[i] += byte((left + int(last[i])) / 2)
		}
	case 4:
		for i := range row {
			var a, c int
			if i >= bpp {
				a, c = int(row[i-bpp]), int(last[i-bpp])
			}
			row[i] += paeth(a, int(last[i]), c)
		}
	default:
		return false
	}
	return true
}

// paeth returns the one of a, b and c that is the nearest to a+b-c.
func paeth(a, b, c int) byte {
	pa, pb, pc := max(b-c, c-b), max(a-c, c-a), max(a+b-2*c, 2*c-a-b)
	switch {
	case pa <= pb && pa <= pc:
		return byte(a)
	case pb <= pc:
		return byte(b)
	}
	return byte(c)
}

// converter returns the function that writes the pixel x of a row to out.
func (r *pngReader) converter() func(row []byte, x uint32, out []byte) {
	correct8, correct16 := r.gammaTables()
	n := uint32(r.channels())
	alpha := r.colour&pngAlpha != 0 && r.colour != pngIndexed

	switch {
	case r.colour == pngIndexed:
		for i := range r.entries {
			for j := range 3 {
				r.palette[i][j] = correct8(r.palette[i][j])
			}
		}
		return func(row []byte, x uint32, out []byte) {
			copy(out, r.palette[bitsAt(row, x, r.depth)][:])
		}
	case r.depth < 8:
		scale := 255 / (1<<r.depth - 1)
		key := byte(r.key[0]) & (1<<r.depth - 1)
		return func(row []byte, x uint32, out []byte) {
			v := bitsAt(row, x, r.depth)
			c := correct8(v * byte(scale))
			out[0], out[1], out[2], out[3] = c, c, c, 255
			if r.hasKey && v == key {
				out[3] = 0
			}
		}
	}

	return func(row []byte, x uint32, out []byte) {
		var v [4]uint16
		for i := range n {
			if r.depth == 8 {
				v[i] = uint16(row[x*n+i])
			} else {
				v[i] = binary.BigEndian.Uint16(row[(x*n+i)*2:])
			}
		}
		colours := n
		out[3] = 255
		if alpha {
			colours--
			if out[3] = byte(v[colours]); r.depth == 16 {
				out[3] = scale16(v[colours])
			}
		} else if r.hasKey {
			same := true
			for i := range n {
				key := r.key[i]
				if r.depth == 8 {
					key &= 0xff
				}
				same = same && v[i] == key
			}
			if same {
				out[3] = 0
			}
		}
		for i := range colours {
			if r.depth == 8 {
				out[i] = correct8(byte(v[i]))
			} else {
				out[i] = correct16(v[i])
			}
		}
		if colours == 1 {
			out[1], out[2] = out[0], out[0]
		}
	}
}

// bitsAt returns the number x of a row, where each has depth bits.
func bitsAt(row []byte, x uint32, depth byte) byte {
	bit := x * uint32(depth)
	return row[bit/8] >> (8 - uint32(depth) - bit%8) & byte(1<<depth-1)
}

// scale16 makes 8 bits of 16 (png_do_scale_16_to_8).
func scale16(v uint16) byte {
	return byte((uint32(v)*255 + 32895) >> 16)
}

// isSignificant reports whether libpng corrects for this gamma.
func isSignificant(gamma int32) bool {
	return gamma < gammaOne-5000 || gamma > gammaOne+5000
}

// toGamma returns v as a gamma, or 0 when it is too large.
func toGamma(v float64) int32 {
	if v = math.Floor(v + .5); v <= math.MaxInt32 && v >= math.MinInt32 {
		return int32(v)
	}
	return 0
}

// correct returns v, which is at most limit, to the power of gamma.
func correct(v, limit uint32, gamma int32) uint32 {
	if v == 0 || v >= limit {
		return v
	}
	p := math.Pow(float64(v)/float64(limit), float64(gamma)*.00001)
	return uint32(math.Floor(float64(float64(limit)*p) + .5))
}

// gammaTables returns the functions that change a colour of 8 or 16 bits in the
// file to one of 8 bits in sRGB (png_build_gamma_table).
func (r *pngReader) gammaTables() (func(byte) byte, func(uint16) byte) {
	gamma := r.gamma
	if gamma == 0 {
		gamma = gammaFile
		if r.depth == 16 {
			gamma = gammaLinear
		}
	}
	total := math.Floor(float64(gamma)*gammaSRGB/gammaOne + .5)
	if total <= math.MaxInt32 && !isSignificant(int32(total)) {
		return func(v byte) byte { return v }, scale16
	}
	correction := toGamma(1e15 / gammaSRGB / float64(gamma))
	if r.depth < 16 {
		var table [256]byte
		for i := range table {
			table[i] = byte(i)
			if isSignificant(correction) {
				table[i] = byte(correct(uint32(i), 255, correction))
			}
		}
		return func(v byte) byte { return table[v] }, nil
	}

	// The low bits of a sample do not count.
	shift := uint32(16 - maxGammaBits)
	if r.significant > 0 && r.significant < 16 {
		shift = min(max(shift, 16-uint32(r.significant)), 8)
	}
	inverse := toGamma(1e10 / float64(correction))
	top := uint32(1)<<(16-shift) - 1
	table := make([]byte, 0, top+1)
	for i := range uint32(255) {
		// bound is the first input after the ones that give i.
		bound := correct(i*257+128, 65535, inverse)
		bound = (bound*top+32768)/65535 + 1
		for uint32(len(table)) < bound {
			table = append(table, byte(i))
		}
	}
	for uint32(len(table)) <= top {
		table = append(table, 255)
	}
	return nil, func(v uint16) byte { return table[v>>shift] }
}
