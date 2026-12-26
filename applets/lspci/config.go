package lspci

import "encoding/binary"

// config is the start of the configuration space of a device: 64 bytes for a
// user without rights, 256 for a device of PCI, and 4096 for one of PCI
// Express. A device can put any byte here, so each decoder asks has before
// it reads, and a read past the end gives 0.
type config []byte

// The sizes of the parts of the configuration space.
const (
	headerSize   = 64
	cardbusSize  = 128
	standardSize = 256
	extendedSize = 4096
)

// The places of the fields that every header has, from the specification of
// PCI.
const (
	regVendor     = 0x00
	regDevice     = 0x02
	regCommand    = 0x04
	regStatus     = 0x06
	regRevision   = 0x08
	regProgIf     = 0x09
	regClass      = 0x0a
	regCacheLine  = 0x0c
	regLatency    = 0x0d
	regHeaderType = 0x0e
	regBIST       = 0x0f
	regBAR        = 0x10
	regIRQLine    = 0x3c
	regIRQPin     = 0x3d
)

// has reports whether the n bytes at the place at are there.
func (c config) has(at, n int) bool {
	return at >= 0 && n >= 0 && at <= len(c) && n <= len(c)-at
}

// u8 returns the byte at the place at.
func (c config) u8(at int) uint32 {
	if !c.has(at, 1) {
		return 0
	}
	return uint32(c[at])
}

// u16 returns the 16 bits at the place at.
func (c config) u16(at int) uint32 {
	if !c.has(at, 2) {
		return 0
	}
	return uint32(binary.LittleEndian.Uint16(c[at:]))
}

// u32 returns the 32 bits at the place at.
func (c config) u32(at int) uint32 {
	if !c.has(at, 4) {
		return 0
	}
	return binary.LittleEndian.Uint32(c[at:])
}

// from returns the bytes from the place at on, for the decoder of a
// capability, which then counts from its own start.
func (c config) from(at int) config {
	if at < 0 || at >= len(c) {
		return nil
	}
	return c[at:]
}

// headerType returns the kind of the header, without the bit of a device
// with more than one function.
func (c config) headerType() uint32 {
	return c.u8(regHeaderType) & 0x7f
}

// bits returns the n bits of v from the bit at on.
func bits(v uint32, at, n int) uint32 {
	return v >> at & (1<<n - 1)
}
