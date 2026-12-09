//go:build tinygo || !(amd64 || arm64 || loong64 || ppc64le || s390x)

package sum

// This file holds the CRC of cksum for TinyGo, and for Go on the
// processors where hash/crc32 has no instruction of the processor for its
// CRC. There the tables of crcTable are faster than the way of
// crc_fast.go.

// update returns the CRC crc after the bytes p.
func (h *crcHash) update(crc uint32, p []byte) uint32 {
	return h.table.update(crc, p)
}
