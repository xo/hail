package lsscsi

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// The names of a logical unit come from the page 0x83 of the vital product
// data, "Device Identification" (SPC-5, 7.7.6). The device sends it, so the
// decoder bounds each length.

// maxPage bounds the page. Its length has 16 bits.
const maxPage = 4 + 1<<16

// The kinds of designators.
const (
	kindT10  = 1
	kindEUI  = 2
	kindNAA  = 3
	kindName = 8
	kindUUID = 10
)

// designator is a name of a logical unit, of a port or of a target.
type designator struct {
	// codes is the form of the data, and of tells what it names: 0 for the
	// unit and 1 for a port of the target.
	codes, of, kind int
	data            []byte
}

// The values of the fields of a designator.
const (
	ofUnit, ofPort = 0, 1
	codesBinary    = 1
	codesUTF8      = 3
)

// The page starts with 4 bytes, and so does each designator.
const (
	pageID     = 0x83
	headSize   = 4
	vendorSize = 8
)

// readDesignators decodes the page b. It returns nil for a page that is
// shorter than its length says, or that is another page.
func readDesignators(b []byte) []designator {
	if len(b) < headSize || b[1] != pageID {
		return nil
	}
	n := int(binary.BigEndian.Uint16(b[2:]))
	b = b[headSize:]
	if n > len(b) {
		return nil
	}
	b = b[:n]
	var list []designator
	for len(b) >= headSize {
		size := int(b[3])
		if size > len(b)-headSize {
			break
		}
		list = append(list, designator{
			codes: int(b[0] & 0xf), of: int(b[1] >> 4 & 3), kind: int(b[1] & 0xf), data: b[headSize : headSize+size],
		})
		b = b[headSize+size:]
	}
	return list
}

// unitID is the name of a logical unit with the prefix of its kind, such as
// "naa.".
type unitID struct {
	prefix, text string
}

// text8 returns the characters of a name in the form of ASCII or UTF-8.
func (d designator) text8() string {
	s, _, _ := strings.Cut(string(d.data), "\x00")
	return s
}

// chooseUnit returns the best name of a logical unit. The order is NAA,
// EUI-64, UUID, the name of SCSI and the name with a vendor. A target whose
// port has a name of SCSI, as with iSCSI, puts the name of SCSI first.
func chooseUnit(list []designator) unitID {
	var best unitID
	rank := 0
	take := func(r int, id unitID) {
		if r > rank {
			best, rank = id, r
		}
	}
	named := slices.ContainsFunc(list, func(d designator) bool { return d.of == ofPort && d.kind == kindName })
	for _, d := range list {
		if d.of != ofUnit || len(d.data) == 0 {
			continue
		}
		switch {
		case d.kind == kindNAA && d.codes == codesBinary && (len(d.data) == 8 || len(d.data) == 16):
			take(6, unitID{"naa.", hex.EncodeToString(d.data)})
		case d.kind == kindEUI && d.codes == codesBinary && slices.Contains([]int{8, 12, 16}, len(d.data)):
			take(5, unitID{"eui.", hex.EncodeToString(d.data)})
		case d.kind == kindUUID && d.codes == codesBinary:
			const oneUUID = 1
			if len(d.data) != 18 || d.data[0]>>4 != oneUUID {
				take(3, unitID{"", "??"})
				continue
			}
			u := d.data[2:]
			take(3, unitID{"uuid.", fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:])})
		case d.kind == kindName && d.codes == codesUTF8:
			r := 2
			if named {
				r = 7
			}
			take(r, unitID{"", d.text8()})
		case d.kind == kindT10 && d.codes > codesBinary && len(d.data) >= vendorSize:
			take(1, unitID{"t10.", d.text8()})
		}
	}
	return best
}

// unitName returns the name of the logical unit d.
func (l *lister) unitName(d *device) unitID {
	b, _ := l.sys.Read(d.dir+"/vpd_pg83", maxPage)
	return chooseUnit(readDesignators(b))
}

// unitText returns the name of a logical unit in its column: its start after
// -u, its end after -uu, and the whole name after -U.
func (l *lister) unitText(id unitID) string {
	const width = 32
	s := id.text
	switch {
	case s == "":
		return fmt.Sprintf("%-*s  ", width, "none")
	case l.unit > 3:
		return id.prefix + s + "  "
	case l.unit > 2:
		return s + "  "
	case len(s) <= width:
		return fmt.Sprintf("%-*s  ", width, s)
	case l.unit > 1:
		return "_" + s[len(s)-width+1:] + "  "
	}
	return s[:width] + "_ "
}
