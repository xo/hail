package sz

import (
	"encoding/binary"
	"io"
	"math/bits"
)

// The filters for code turn the relative targets of calls into absolute
// ones, so that calls of one function look the same to the coder. They
// follow the public domain files Bra.c, Bra86.c and BraIA64.c of the LZMA
// SDK.

// converter changes the start of buf in place and returns how many bytes it
// finished. It keeps its place between calls. The rest of buf comes again,
// with more bytes after it, and at the end of the data stays as it is.
type converter func(buf []byte) int

// newConverter returns the filter of the coder c, to encode or to decode, or
// nil when c is not such a filter.
func newConverter(c Coder, encode bool) (converter, error) {
	var pc uint32
	branch := func(f func(buf []byte, pc uint32, encode bool) int) converter {
		return func(buf []byte) int {
			n := f(buf, pc, encode)
			pc += uint32(n)
			return n
		}
	}
	var conv converter
	align := uint32(4)
	switch c.Method {
	case MethodDelta:
		if len(c.Props) != 1 {
			return nil, ErrMethod
		}
		return newDelta(int(c.Props[0])+1, encode), nil
	case MethodSwap2:
		return swapper(2), nil
	case MethodSwap4:
		return swapper(4), nil
	case MethodBCJ, MethodBCJ7z:
		conv, align = newX86(&pc, encode), 1
	case MethodPPC, MethodPPC7z:
		conv = branch(ppc)
	case MethodIA64, MethodIA647z:
		conv, align = branch(ia64), 16
	case MethodARM, MethodARM7z:
		conv = branch(arm)
	case MethodARMT, MethodARMT7z:
		conv, align = branch(armt), 2
	case MethodSPARC, MethodSPARC7z:
		conv = branch(sparc)
	case MethodARM64:
		conv = branch(arm64)
	default:
		return nil, nil
	}
	switch len(c.Props) {
	case 0:
	case 4:
		if pc = binary.LittleEndian.Uint32(c.Props); pc%align != 0 {
			return nil, ErrMethod
		}
	default:
		return nil, ErrMethod
	}
	return conv, nil
}

// newDelta returns the filter that takes each byte as the difference from
// the byte dist bytes before it.
func newDelta(dist int, encode bool) converter {
	state := make([]byte, dist)
	i := 0
	return func(buf []byte) int {
		for k, b := range buf {
			if encode {
				buf[k] = b - state[i]
				state[i] = b
			} else {
				state[i] += b
				buf[k] = state[i]
			}
			if i++; i == dist {
				i = 0
			}
		}
		return len(buf)
	}
}

// swapper returns the filter that turns around each group of n bytes.
func swapper(n int) converter {
	return func(buf []byte) int {
		size := len(buf) - len(buf)%n
		for i := 0; i < size; i += n {
			for a, b := i, i+n-1; a < b; a, b = a+1, b-1 {
				buf[a], buf[b] = buf[b], buf[a]
			}
		}
		return size
	}
}

// shift returns v moved by the place c, to encode or to decode.
func shift(v, c uint32, encode bool) uint32 {
	if encode {
		return v + c
	}
	return v - c
}

// arm converts the instruction BL of 32-bit ARM.
func arm(buf []byte, pc uint32, encode bool) int {
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		if buf[i+3] != 0xeb {
			continue
		}
		v := shift(binary.LittleEndian.Uint32(buf[i:]), (pc+uint32(i)+8)>>2, encode)
		binary.LittleEndian.PutUint32(buf[i:], v&0x00ffffff|0xeb000000)
	}
	return i
}

// armt converts the pair of instructions BL of Thumb.
func armt(buf []byte, pc uint32, encode bool) int {
	i := 0
	for ; i+4 <= len(buf); i += 2 {
		if buf[i+1]&0xf8 != 0xf0 || buf[i+3]&0xf8 != 0xf8 {
			continue
		}
		hi, lo := binary.LittleEndian.Uint16(buf[i:]), binary.LittleEndian.Uint16(buf[i+2:])
		v := shift(uint32(hi&0x7ff)<<11|uint32(lo&0x7ff), (pc+uint32(i)+4)>>1, encode)
		binary.LittleEndian.PutUint16(buf[i:], uint16(v>>11&0x7ff|0xf000))
		binary.LittleEndian.PutUint16(buf[i+2:], uint16(v&0x7ff|0xf800))
		i += 2
	}
	return i
}

// arm64 converts the instructions BL and ADRP of 64-bit ARM.
func arm64(buf []byte, pc uint32, encode bool) int {
	const flag = 1 << 20
	const mask = 1<<24 - flag<<1
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		v := binary.LittleEndian.Uint32(buf[i:])
		at := pc + uint32(i)
		if (v-0x94000000)&0xfc000000 == 0 {
			v = shift(v, at>>2, encode)
			binary.LittleEndian.PutUint32(buf[i:], v&0x03ffffff|0x94000000)
			continue
		}
		v -= 0x90000000
		if v&0x9f000000 != 0 {
			continue
		}
		if v += flag; v&mask != 0 {
			continue
		}
		z := shift(v&0xffffffe0|v>>26, at>>(12-3)&^7, encode)
		v = v&0x1f | 0x90000000 | z<<26
		v |= 0x00ffffe0 & (z&(flag<<1-1) - flag)
		binary.LittleEndian.PutUint32(buf[i:], v)
	}
	return i
}

// ppc converts the instruction BL of PowerPC.
func ppc(buf []byte, pc uint32, encode bool) int {
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		v := binary.BigEndian.Uint32(buf[i:])
		if v&0xfc000003 != 0x48000001 {
			continue
		}
		v = shift(v, pc+uint32(i), encode)
		binary.BigEndian.PutUint32(buf[i:], v&0x03ffffff|0x48000000)
	}
	return i
}

// sparc converts the instruction CALL of SPARC.
func sparc(buf []byte, pc uint32, encode bool) int {
	const flag = 1 << 22
	i := 0
	for ; i+4 <= len(buf); i += 4 {
		v := bits.RotateLeft32(binary.BigEndian.Uint32(buf[i:]), 2) + flag<<2 - 1
		if v&0xfe000003 != 0 {
			continue
		}
		v = shift(v, pc+uint32(i), encode)
		v = v&(flag<<3-1) - (flag<<2 - 1)
		binary.BigEndian.PutUint32(buf[i:], bits.RotateLeft32(v, -2))
	}
	return i
}

// ia64 converts the branches of IA-64, which lie in bundles of 16 bytes.
func ia64(buf []byte, pc uint32, encode bool) int {
	i := 0
	for ; i+16 <= len(buf); i += 16 {
		m := uint32(0x334b0000) >> (buf[i] & 0x1e) & 3
		if m == 0 {
			continue
		}
		at := (pc + uint32(i)) >> 4 << 1
		for ; m < 4; m++ {
			b := buf[i+int(m)*5-3:]
			t := uint32(binary.LittleEndian.Uint16(buf[i+int(m)*5-4:]))
			z := binary.LittleEndian.Uint32(b) >> m
			if t>>m&(0x70<<1) != 0 || (z-(0x5000000<<1))&(0xf000000<<1) != 0 {
				continue
			}
			v := z & (0x8fffff<<1 | 1)
			z ^= v
			v |= v & (1 << 24) >> 3
			v = shift(v, at, encode) & (0x1fffff<<1 | 1)
			v += 0x700000 << 1
			v &= 0x8fffff<<1 | 1
			low := binary.LittleEndian.Uint32(b) & (1<<m - 1)
			binary.LittleEndian.PutUint32(b, (z|v)<<m|low)
		}
	}
	return i
}

// newX86 returns the filter for the instructions CALL and JMP of x86, with
// its place in pc.
func newX86(pc *uint32, encode bool) converter {
	// state holds which of the last three bytes were the start of an
	// instruction that the filter did not convert.
	var state uint32
	top := func(b byte) bool {
		return b == 0 || b == 0xff
	}
	allowed := [8]bool{true, true, true, false, true, false, false, false}
	bit := [8]uint32{0, 1, 2, 2, 3, 3, 3, 3}
	return func(buf []byte) int {
		if len(buf) < 5 {
			return 0
		}
		mask := state & 7
		base := *pc + 5
		pos, prev := 0, -1
		for {
			for pos < len(buf)-4 && buf[pos]&0xfe != 0xe8 {
				pos++
			}
			if pos >= len(buf)-4 {
				break
			}
			if d := pos - prev; d > 3 {
				mask = 0
			} else {
				mask = mask << (d - 1) & 7
				if mask != 0 && (!allowed[mask] || top(buf[pos+4-int(bit[mask])])) {
					prev = pos
					mask = mask<<1&7 | 1
					pos++
					continue
				}
			}
			prev = pos
			if !top(buf[pos+4]) {
				mask = mask<<1&7 | 1
				pos++
				continue
			}
			src := binary.LittleEndian.Uint32(buf[pos+1:])
			var dest uint32
			for {
				dest = shift(src, base+uint32(pos), encode)
				if mask == 0 {
					break
				}
				index := bit[mask] * 8
				if !top(byte(dest >> (24 - index))) {
					break
				}
				src = dest ^ (1<<(32-index) - 1)
			}
			binary.LittleEndian.PutUint32(buf[pos+1:], dest&0x00ffffff|-(dest>>24&1)<<24)
			pos += 5
		}
		if d := pos - prev; d > 3 {
			state = 0
		} else {
			state = mask << (d - 1) & 7
		}
		*pc += uint32(pos)
		return pos
	}
}

// filterReader gives the data of r after the converter conv.
type filterReader struct {
	r    io.Reader
	conv converter
	buf  []byte
	// buf[start:ready] is converted, and buf[ready:end] is not.
	start, ready, end int
	err               error
}

// filterSize is the size of the buffer of a filter.
const filterSize = 64 << 10

func newFilterReader(r io.Reader, conv converter) io.Reader {
	return &filterReader{r: r, conv: conv, buf: make([]byte, filterSize)}
}

func (f *filterReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for f.start == f.ready {
		if f.err != nil {
			if f.ready == f.end {
				return 0, f.err
			}
			// The end of the data, which no filter changes.
			f.ready = f.end
			break
		}
		f.end = copy(f.buf, f.buf[f.ready:f.end])
		f.start, f.ready = 0, 0
		n, err := f.r.Read(f.buf[f.end:])
		f.end += n
		f.err = err
		if n > 0 {
			f.ready = f.conv(f.buf[:f.end])
		}
	}
	n := copy(p, f.buf[f.start:f.ready])
	f.start += n
	return n, nil
}

// filterWriter writes what it gets to w after the converter conv.
type filterWriter struct {
	w    io.WriteCloser
	conv converter
	buf  []byte
	end  int
}

func newFilterWriter(w io.WriteCloser, conv converter) io.WriteCloser {
	return &filterWriter{w: w, conv: conv, buf: make([]byte, filterSize)}
}

func (f *filterWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n := copy(f.buf[f.end:], p)
		f.end += n
		p = p[n:]
		total += n
		if f.end < len(f.buf) {
			break
		}
		done := f.conv(f.buf)
		if _, err := f.w.Write(f.buf[:done]); err != nil {
			return total, err
		}
		f.end = copy(f.buf, f.buf[done:])
	}
	return total, nil
}

// Close converts and writes the rest, and closes the writer below.
func (f *filterWriter) Close() error {
	f.conv(f.buf[:f.end])
	if _, err := f.w.Write(f.buf[:f.end]); err != nil {
		return err
	}
	return f.w.Close()
}
