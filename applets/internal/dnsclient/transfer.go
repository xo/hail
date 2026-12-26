//go:build !tinygo && !js && !wasip1

package dnsclient

import "encoding/binary"

// Transfer follows the messages of a transfer of a zone to find its end.
type Transfer struct {
	// IXFR says that the query asked for the changes alone.
	IXFR bool
	// Messages, Records and Bytes count what came.
	Messages, Records int
	Bytes             int64

	serial uint32
	// changes is true for a transfer of changes, and old says that the next
	// SOA starts the records to delete.
	changes, old bool
}

// Add adds the message m and reports whether it ends the transfer.
func (x *Transfer) Add(m *Message) bool {
	x.Messages++
	x.Bytes += int64(m.Size)
	rs := m.Answer
	for i := range rs {
		x.Records++
		first := x.Records == 1
		if rs[i].Type != TypeSOA {
			continue
		}
		serial := soaSerial(&rs[i])
		switch {
		case first:
			x.serial = serial
			// A server with nothing newer sends its SOA alone.
			if x.IXFR && len(rs) == 1 {
				return true
			}
		case x.IXFR && x.Records == 2:
			x.changes = true
		case !x.changes:
			return true
		case x.old && serial == x.serial:
			return true
		default:
			x.old = !x.old
		}
	}
	return false
}

// soaSerial returns the serial of the SOA r.
func soaSerial(r *Record) uint32 {
	b := r.Data()
	if len(b) < 20 {
		return 0
	}
	return binary.BigEndian.Uint32(b[len(b)-20:])
}
