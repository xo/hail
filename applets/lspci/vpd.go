package lspci

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// This file writes the vital product data of a card, which is a list of
// resources: the name of the product, fields that nobody can write, and
// fields that a user can. The form comes from the specification of PCI.

// maxVital bounds the vital product data, whose addresses have 15 bits.
const maxVital = 1 << 15

// The kinds of a resource.
const (
	vitalEnd       = 0x0f
	vitalName      = 0x82
	vitalReadOnly  = 0x90
	vitalReadWrite = 0x91
)

// vitalData writes the vital product data b.
func (l *lister) vitalData(b []byte) {
	if len(b) == 0 || b[0] == 0xff {
		l.printf("\t\tNot readable\n")
		return
	}
	at := 0
	// left returns the bytes from at on, or nil at the end.
	for at < len(b) {
		tag, head, length := b[at], 1, int(b[at]&7)
		if tag&0x80 != 0 {
			// The length of a long resource is 0 when it is not there.
			head, length = 3, 0
			if at+3 <= len(b) {
				length = int(binary.LittleEndian.Uint16(b[at+1:]))
			}
		} else {
			tag >>= 3
		}
		start := min(at+head, len(b))
		if start+length > len(b) {
			length = 0
			if tag != vitalName {
				break
			}
		}
		part := b[start : start+length]
		switch {
		case b[at]&0x80 == 0 && tag == vitalEnd:
			l.printf("\t\tEnd\n")
			return
		case b[at]&0x80 == 0:
			l.printf("\t\tUnknown small resource type %02x, will not decode more.\n", tag)
			return
		case tag == vitalName:
			l.printf("\t\tProduct Name: %s\n", vitalText(part))
		case tag == vitalReadOnly, tag == vitalReadWrite:
			l.printf("\t\t%s fields:\n", map[bool]string{true: "Read-only", false: "Read/write"}[tag == vitalReadOnly])
			l.vitalFields(b, start, start+length)
		default:
			l.printf("\t\tUnknown large resource type %02x, will not decode more.\n", tag&0x7f)
			return
		}
		at = start + length
	}
	l.printf("\t\tNo end tag found\n")
}

// The ways to write a field.
const (
	fieldText = iota
	fieldBytes
	fieldChecksum
	fieldFree
)

// vitalField returns the name of the field key and the way to write it.
func vitalField(key string) (string, int) {
	switch key {
	case "PN":
		return "Part number", fieldText
	case "EC":
		return "Engineering changes", fieldText
	case "SN":
		return "Serial number", fieldText
	case "MN":
		return "Manufacture ID", fieldText
	case "FN":
		return "FRU", fieldText
	case "NA":
		return "Network address", fieldText
	case "RM":
		return "Firmware version", fieldText
	case "ZZ":
		return "Product specific", fieldText
	case "YA":
		return "Asset tag", fieldText
	case "CP":
		return "Extended capability", fieldBytes
	case "RV":
		return "Reserved", fieldChecksum
	case "RW":
		return "Read-write area", fieldFree
	}
	switch key[0] {
	case 'V':
		return "Vendor specific", fieldText
	case 'Y':
		return "System specific", fieldText
	}
	return "Unknown", fieldBytes
}

// vitalFields writes the fields in the bytes of b from at to end. A checksum
// counts every byte from the start of b.
func (l *lister) vitalFields(b []byte, at, end int) {
	for at+3 <= end {
		key, length := string(b[at:at+2]), int(b[at+2])
		at += 3
		if at+length > end {
			return
		}
		data := b[at : at+length]
		name, way := vitalField(key)
		l.printf("\t\t\t[%s] %s: ", vitalText([]byte(key)), name)
		switch way {
		case fieldText:
			l.printf("%s\n", vitalText(data))
		case fieldChecksum:
			// The byte of the sum is the first one of the field.
			var sum byte
			for _, c := range b[:min(at+1, len(b))] {
				sum += c
			}
			state := "bad"
			if sum == 0 && length > 0 {
				state = "good"
			}
			l.printf("checksum %s, %d byte(s) reserved\n", state, length-1)
		case fieldFree:
			l.printf("%d byte(s) free\n", length)
		default:
			for i, c := range data {
				l.printf("%s%02x", text(i > 0, " "), c)
			}
			l.printf("\n")
		}
		at += length
	}
}

// vitalText returns the text b with an escape for each control character.
func vitalText(b []byte) string {
	var s strings.Builder
	for _, c := range b {
		switch {
		case c == 0:
			// A text ends at its first zero byte.
			return s.String()
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&s, "\\x%02x", c)
		default:
			s.WriteByte(c)
		}
	}
	return s.String()
}
