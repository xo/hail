package superblock

import (
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	// discStart is where the list of the descriptors of a disc starts.
	discStart = 32 << 10
	discBlock = 2048
	// maxDescriptors is the most descriptors that a probe reads.
	maxDescriptors = 64
)

// probeDisc finds UDF, and ISO 9660. A disc with both is a UDF.
func probeDisc(r *reader) *Content {
	if c := probeUDF(r); c != nil {
		return c
	}
	return probeISO(r)
}

// udfSizes holds the sizes of a block of UDF.
var udfSizes = [...]int64{512, 1024, 2048, 4096, 8192, 16384, 32768}

// probeUDF finds UDF.
func probeUDF(r *reader) *Content {
	for _, step := range [...]int64{discBlock, 4096, 8192, 16384, 32768} {
		if !udfNamed(r, step) {
			continue
		}
		for _, size := range udfSizes {
			if step != max(size, discBlock) {
				continue
			}
			if c := udfAt(r, size); c != nil {
				return c
			}
		}
	}
	return nil
}

// udfNamed reports whether the list of descriptors names UDF.
func udfNamed(r *reader, step int64) bool {
	inside := false
	for i := range int64(maxDescriptors) {
		b := r.at(r.session+discStart+i*step, 7)
		if b == nil {
			return false
		}
		switch string(b[1:6]) {
		case "BEA01":
			inside = true
		case "NSR02", "NSR03":
			return inside
		case "TEA01":
			return false
		case "BOOT2", "CD001", "CDW02":
		default:
			return false
		}
	}
	return false
}

// udfAnchorAt returns the descriptor at the block n that leads to the others.
// It holds the number of its block.
func udfAnchorAt(r *reader, size, n int64) []byte {
	b := r.at(n*size, 512)
	if b == nil || le.Uint16(b) != udfAnchor {
		return nil
	}
	if int64(le.Uint32(b[12:])) != n {
		return nil
	}
	return b
}

// The types of the descriptors of UDF.
const (
	udfPrimary    = 1
	udfAnchor     = 2
	udfLogical    = 6
	udfEnd        = 8
	udfIntegrity  = 9
	udfLastAnchor = 256
)

func udfAt(r *reader, size int64) *Content {
	session := r.session / size
	anchors := []int64{session + udfLastAnchor}
	if r.size > 0 {
		last := r.size/size - 1
		anchors = append(anchors, last-udfLastAnchor, last)
	}
	anchors = append(anchors, session+512)
	for _, n := range anchors {
		if n <= 0 {
			continue
		}
		b := udfAnchorAt(r, size, n)
		if b == nil {
			continue
		}
		if c := udfVolume(r, size, int64(le.Uint32(b[20:])), int64(le.Uint32(b[16:]))/size); c != nil {
			return c
		}
	}
	return nil
}

// udfVolume reads count descriptors of a volume from the block first.
func udfVolume(r *reader, size, first, count int64) *Content {
	var primary, logical []byte
	for i := range min(count, maxDescriptors) {
		b := r.at((first+i)*size, 512)
		if b == nil {
			break
		}
		kind := le.Uint16(b)
		if kind != 0 && int64(le.Uint32(b[12:])) != first+i {
			return nil
		}
		switch {
		case kind == udfPrimary && primary == nil:
			primary = b
		case kind == udfLogical && logical == nil:
			logical = b
		}
		if primary != nil && logical != nil || kind == udfEnd {
			break
		}
	}
	if primary == nil && logical == nil || logical != nil && label(logical[217:240]) != "*OSTA UDF Compliant" {
		return nil
	}
	c := &Content{Type: "udf", Usage: FileSystem}
	if primary != nil {
		name := udfString(primary[24:56], primary[200:264])
		c.add("VOLUME_ID", name)
		set := udfString(primary[72:200], primary[200:264])
		c.add("UUID", udfUUID(set))
		c.add("VOLUME_SET_ID", set)
		id := label(primary[345:368])
		if id == "" {
			// The program that wrote the volume.
			id = label(primary[389:412])
		}
		c.add("APPLICATION_ID", strings.TrimPrefix(id, "*"))
		if logical == nil {
			c.add("LABEL", name)
		}
	}
	version := uint16(0)
	if logical != nil {
		volume := udfString(logical[84:212], logical[20:84])
		c.add("LABEL", volume)
		c.add("LOGICAL_VOLUME_ID", volume)
		version = le.Uint16(logical[240:])
		if v := udfRevision(r, size, int64(le.Uint32(logical[436:])), int64(le.Uint32(logical[432:]))/size); v != 0 {
			version = v
		}
	}
	if version != 0 {
		c.add("VERSION", fmt.Sprintf("%x.%02x", version>>8, version&0xff))
	}
	c.blockSizes(uint64(size), uint64(size))
	return c
}

// udfRevision returns the revision of UDF that a system must know to read
// and to write the volume. It is in the last descriptor of the integrity.
func udfRevision(r *reader, size, first, count int64) uint16 {
	var version uint16
	for i := range min(count, maxDescriptors) {
		b := r.at((first+i)*size, 512)
		if b == nil || le.Uint16(b) != udfIntegrity {
			break
		}
		at := 80 + 8*uint64(le.Uint32(b[72:]))
		if n := le.Uint32(b[76:]); n < 46 || at+46 > 512 {
			break
		}
		version = max(le.Uint16(b[at+40:]), le.Uint16(b[at+42:]))
	}
	return version
}

// udfString reads a field of text of a fixed length. Its last byte is the
// number of bytes in use, and its first byte the bits of a character. set
// names the characters.
func udfString(b, set []byte) string {
	if set[0] != 0 || label(set[1:]) != "OSTA Compressed Unicode" {
		return ""
	}
	n := min(int(b[len(b)-1]), len(b)-1)
	if n < 1 {
		return ""
	}
	switch b[0] {
	case 8, 254:
		return latin1(b[1:n])
	case 16, 255:
		return label16(b[1:n], be.Uint16)
	}
	return ""
}

// udfUUID makes the UUID of a volume from the name of its set, with the rule
// that the manual page udflabel(8) gives. It has 16 hexadecimal digits.
func udfUUID(set string) string {
	if len(set) < 8 {
		return ""
	}
	digits := 0
	for digits < min(len(set), 16) && strings.IndexByte("0123456789abcdefABCDEF", set[digits]) >= 0 {
		digits++
	}
	switch {
	case digits == 16:
		return strings.ToLower(set[:16])
	case digits < 8:
		return hex.EncodeToString([]byte(set[:8]))
	case len(set) < 12:
		return ""
	}
	return strings.ToLower(set[:8]) + hex.EncodeToString([]byte(set[8:12]))
}

// The types of the descriptors of ISO 9660.
const (
	isoBoot          = 0
	isoPrimary       = 1
	isoSupplementary = 2
	isoEnd           = 255
)

// probeISO finds ISO 9660, also with the names of Joliet.
func probeISO(r *reader) *Content {
	var primary, joliet, boot []byte
	for i := range int64(maxDescriptors) {
		b := r.at(r.session+discStart+i*discBlock, 1024)
		if b == nil || string(b[1:6]) != "CD001" || b[0] == isoEnd {
			break
		}
		switch {
		case b[0] == isoBoot && boot == nil:
			boot = b
		case b[0] == isoPrimary && primary == nil:
			primary = b
		case b[0] == isoSupplementary && joliet == nil:
			switch string(b[88:91]) {
			case "%/@", "%/C", "%/E":
				joliet = b
			}
		}
	}
	if primary == nil {
		return nil
	}
	// The first record of the root folder is the folder.
	block := int64(le.Uint16(primary[128:]))
	if !isPower2(uint64(block), 512, 4096) {
		return nil
	}
	root := r.at(int64(le.Uint32(primary[158:]))*block, 34)
	if root == nil || root[0] < 34 {
		return nil
	}
	c := &Content{Type: "iso9660", Usage: FileSystem}
	c.blockSizes(uint64(block), uint64(block))
	c.addUint("FSSIZE", uint64(le.Uint32(primary[80:]))*uint64(block))
	for _, f := range [...]struct {
		name  string
		at, n int
	}{
		{"SYSTEM_ID", 8, 32}, {"VOLUME_SET_ID", 190, 128}, {"PUBLISHER_ID", 318, 128},
		{"DATA_PREPARER_ID", 446, 128}, {"APPLICATION_ID", 574, 128},
	} {
		var wide []byte
		if joliet != nil {
			wide = joliet[f.at : f.at+f.n]
		}
		if wide != nil && f.name != "VOLUME_SET_ID" && label16(wide, be.Uint16) == "" {
			wide = nil
		}
		if s := isoString(primary[f.at:f.at+f.n], wide); !strings.HasPrefix(s, "_") {
			c.add(f.name, s)
		}
	}
	id := isoTime(primary[830:847])
	if id == "" {
		id = isoTime(primary[813:830])
	}
	c.add("UUID", id)
	if boot != nil {
		c.add("BOOT_SYSTEM_ID", label(boot[7:39]))
	}
	var wide []byte
	if joliet != nil {
		c.add("VERSION", "Joliet Extension")
		wide = joliet[40:72]
	}
	c.add("LABEL", isoString(primary[40:72], wide))
	return c
}

// isoString returns the text of a field, which wide holds in UTF-16 for a disc
// with the names of Joliet. That one has room for half of the characters, so
// b counts when wide holds its first half.
func isoString(b, wide []byte) string {
	merge := len(wide) > 0
	for i := range len(wide) / 2 {
		// Joliet does not allow these characters, so it has another one.
		merge = merge && (be.Uint16(wide[i*2:]) == uint16(b[i]) || b[i] < ' ' || strings.IndexByte(`*/:;?\`, b[i]) >= 0)
	}
	if wide != nil && !merge {
		return strings.TrimLeft(label16(wide, be.Uint16), space)
	}
	return strings.TrimLeft(label(b), space)
}

// isoTime returns the date b as the UUID of a disc, or "" for a date that is
// not set.
func isoTime(b []byte) string {
	zero := true
	for _, c := range b[:16] {
		if c != '0' && c != 0 {
			zero = false
		}
	}
	if zero {
		return ""
	}
	s := string(b)
	return s[:4] + "-" + s[4:6] + "-" + s[6:8] + "-" + s[8:10] + "-" + s[10:12] + "-" + s[12:14] + "-" + s[14:16]
}
