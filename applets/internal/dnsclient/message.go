//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"codeberg.org/miekg/dns"
)

// The faults of a message. Each one wraps [ErrFormat].
var (
	// ErrFormat is the error of a message that does not follow RFC 1035.
	ErrFormat    = errors.New("bad message")
	errShort     = fmt.Errorf("unexpected end of input: %w", ErrFormat)
	errPointer   = fmt.Errorf("bad compression pointer: %w", ErrFormat)
	errLabelType = fmt.Errorf("bad label type: %w", ErrFormat)
)

// ErrClass is the error of a record whose class is not the one of the
// question.
var ErrClass = fmt.Errorf("%w: a record of another class", ErrFormat)

// ClassFault returns [ErrClass] when a record of m has another class than the
// question, which BIND takes for a fault of the message.
func (m *Message) ClassFault() error {
	if len(m.Question) == 0 || m.Question[0].Class == dns.ClassANY {
		return nil
	}
	for _, s := range m.sections() {
		for _, r := range *s {
			if r.Class != m.Question[0].Class && r.Type != dns.TypeSIG && r.Type != dns.TypeTSIG {
				return ErrClass
			}
		}
	}
	return nil
}

// FaultText returns the text of BIND for the error err of [Read].
func FaultText(err error) string {
	for _, e := range []error{errShort, errPointer, errLabelType} {
		if errors.Is(err, e) {
			s, _, _ := strings.Cut(e.Error(), ": ")
			return s
		}
	}
	return "FORMERR"
}

// IsPointerFault reports whether the error err of [Read] is about the
// compression of a name. BIND shows nothing of such a message.
func IsPointerFault(err error) bool {
	return errors.Is(err, errPointer) || errors.Is(err, errLabelType)
}

// headerLen is the length of the header of a message.
const headerLen = 12

// The bits of the flags of a header.
const (
	FlagQR = 1 << 15
	FlagAA = 1 << 10
	FlagTC = 1 << 9
	FlagRD = 1 << 8
	FlagRA = 1 << 7
	FlagZ  = 1 << 6
	FlagAD = 1 << 5
	FlagCD = 1 << 4
)

// Question is an entry of the section of questions.
type Question struct {
	Name  Name
	Type  uint16
	Class uint16
}

// Record is a record of a message.
type Record struct {
	Name  Name
	Type  uint16
	Class uint16
	TTL   uint32
	// RR is the record as the module read it.
	RR dns.RR

	// msg is the message up to the end of the record, and off the offset of
	// its data there. The data can hold compressed names.
	msg []byte
	off int
}

// EDNS holds the record OPT of a message.
type EDNS struct {
	Size    int
	Version int
	// Flags holds the bits of the flags, such as [FlagDO].
	Flags   uint16
	Options []Option

	// rcode holds the high bits of the response code.
	rcode int
}

// The bits of the flags of EDNS.
const (
	FlagDO = 1 << 15
	FlagCO = 1 << 14
)

// Option is an option of EDNS.
type Option struct {
	Code uint16
	Data []byte
}

// Message is a message that Read read.
type Message struct {
	ID    uint16
	Flags uint16

	Question   []Question
	Answer     []Record
	Authority  []Record
	Additional []Record
	// EDNS is the record OPT of the additional section, or nil. Additional
	// does not hold that record.
	EDNS *EDNS

	// Size is the length of the message, and Extra the number of the bytes
	// after its last record.
	Size, Extra int
	// counts holds the counts of the four sections in the header.
	counts [4]int
}

// Has reports whether the bit flag of the header is set.
func (m *Message) Has(flag uint16) bool {
	return m.Flags&flag != 0
}

// Opcode returns the opcode.
func (m *Message) Opcode() int {
	return int(m.Flags >> 11 & 0xf)
}

// Rcode returns the response code, with the high bits that EDNS gives.
func (m *Message) Rcode() int {
	rc := int(m.Flags & 0xf)
	if m.EDNS != nil {
		rc |= m.EDNS.rcode << 4
	}
	return rc
}

// Read reads the message b. When the message ends too early or is wrong in
// another way, it returns the header and the records before the fault, and an
// error that wraps [ErrFormat]. The message is nil when b holds no header. The
// message keeps b.
func Read(b []byte) (*Message, error) {
	if len(b) < headerLen {
		return nil, errShort
	}
	m := &Message{
		ID:    binary.BigEndian.Uint16(b),
		Flags: binary.BigEndian.Uint16(b[2:]),
		Size:  len(b),
	}
	for i := range m.counts {
		m.counts[i] = int(binary.BigEndian.Uint16(b[4+2*i:]))
	}
	off, err := m.walk(b)
	m.Extra = len(b) - off
	if err != nil {
		return m, wrapFormat(err)
	}
	return m, m.typed(b[:off])
}

// walk reads the questions and the records of the message b, without the
// types of their data. It returns the offset that it reached.
func (m *Message) walk(b []byte) (int, error) {
	off := headerLen
	for range m.counts[0] {
		n, o, err := readName(b, off)
		if err != nil {
			return off, err
		}
		if o+4 > len(b) {
			return o, errShort
		}
		m.Question = append(m.Question, Question{n, binary.BigEndian.Uint16(b[o:]), binary.BigEndian.Uint16(b[o+2:])})
		off = o + 4
	}
	// A question is at least 5 bytes and a record at least 11, so the length
	// of the message bounds the loops, whatever the counts say.
	for i, s := range m.sections() {
		for range m.counts[i+1] {
			r, o, err := readRecord(b, off)
			if err != nil {
				return o, err
			}
			*s = append(*s, r)
			off = o
		}
	}
	return off, nil
}

// sections returns the sections of the records.
func (m *Message) sections() [3]*[]Record {
	return [...]*[]Record{&m.Answer, &m.Authority, &m.Additional}
}

// Count returns the number that the header gives for a section: 0 for the
// questions, 1 for the answers, 2 for the authority and 3 for the rest.
func (m *Message) Count(section int) int {
	return m.counts[section]
}

// wrapFormat returns err as an error that wraps [ErrFormat].
func wrapFormat(err error) error {
	if errors.Is(err, ErrFormat) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrFormat, err)
}

// readRecord reads the record at the offset off of the message b, without the
// types of its data. It returns the offset that it reached.
func readRecord(b []byte, off int) (Record, int, error) {
	n, o, err := readName(b, off)
	if err != nil {
		return Record{}, off, err
	}
	off = o
	if off+10 > len(b) {
		return Record{}, off, errShort
	}
	end := off + 10 + int(binary.BigEndian.Uint16(b[off+8:]))
	if end > len(b) {
		return Record{}, off + 10, errShort
	}
	return Record{
		Name:  n,
		Type:  binary.BigEndian.Uint16(b[off:]),
		Class: binary.BigEndian.Uint16(b[off+2:]),
		TTL:   binary.BigEndian.Uint32(b[off+4:]),
		msg:   b[:end:end],
		off:   off + 10,
	}, end, nil
}

// typed reads the data of the records of m with the module, from the message
// b without its extra bytes, and moves the record OPT to m.EDNS.
func (m *Message) typed(b []byte) error {
	d := &dns.Msg{Data: append(binary.BigEndian.AppendUint16(make([]byte, 0, len(b)+2), uint16(len(b))), b...)}
	// The module refuses a message for an option of EDNS that it does not
	// understand. So it does not see an OPT at the end, where every server
	// puts it. The name of that OPT is one byte before its type.
	if n := len(m.Additional); n > 0 {
		if r := &m.Additional[n-1]; r.Type == dns.TypeOPT && r.Name == Root {
			d.Data = d.Data[:2+r.off-11]
			binary.BigEndian.PutUint16(d.Data, uint16(len(d.Data)-2))
			binary.BigEndian.PutUint16(d.Data[2+10:], uint16(n-1))
		}
	}
	if err := d.Unpack(); err != nil {
		if m.cut() {
			return fmt.Errorf("%w: %w", ErrFormat, errShort)
		}
		return fmt.Errorf("%w: %w", ErrFormat, err)
	}
	if len(d.Answer) != len(m.Answer) || len(d.Ns) != len(m.Authority) {
		return ErrFormat
	}
	for i := range m.Answer {
		m.Answer[i].RR = d.Answer[i]
	}
	for i := range m.Authority {
		m.Authority[i].RR = d.Ns[i]
	}
	// The module moves OPT, TSIG and SIG(0) out of the additional section.
	left, extra := m.Additional, d.Extra
	m.Additional = nil
	for _, r := range left {
		switch r.Type {
		case dns.TypeOPT:
			e, err := readEDNS(r)
			if err != nil {
				return err
			}
			m.EDNS = e
			continue
		case dns.TypeTSIG, dns.TypeSIG:
			for _, p := range d.Pseudo {
				if dns.RRToType(p) == r.Type {
					r.RR = p
				}
			}
		default:
			if len(extra) == 0 {
				return ErrFormat
			}
			r.RR, extra = extra[0], extra[1:]
		}
		if r.RR == nil {
			return ErrFormat
		}
		m.Additional = append(m.Additional, r)
	}
	return nil
}

// cut drops the first record whose data is wrong and the records after it,
// for a message that the module refuses. It reports whether the data of that
// record ends too early.
func (m *Message) cut() (short bool) {
	bad := false
	for _, s := range m.sections() {
		for i, r := range *s {
			if !r.valid() {
				*s = (*s)[:i]
				m.Extra = m.Size - r.off
				bad, short = true, r.parse(BIND, Style{}).short
				break
			}
		}
		if bad {
			break
		}
	}
	opt := m.Additional[:0:0]
	for _, r := range m.Additional {
		if r.Type != dns.TypeOPT {
			opt = append(opt, r)
		} else if e, err := readEDNS(r); err == nil {
			m.EDNS = e
		}
	}
	m.Additional = opt
	return short
}

// readEDNS reads the record OPT r.
func readEDNS(r Record) (*EDNS, error) {
	e := &EDNS{
		Size:    int(r.Class),
		Version: int(r.TTL >> 16 & 0xff),
		Flags:   uint16(r.TTL),
		rcode:   int(r.TTL >> 24),
	}
	for d := r.msg[r.off:]; len(d) > 0; {
		if len(d) < 4 {
			return nil, errShort
		}
		n := int(binary.BigEndian.Uint16(d[2:]))
		if len(d) < 4+n {
			return nil, errShort
		}
		e.Options = append(e.Options, Option{binary.BigEndian.Uint16(d), d[4 : 4+n]})
		d = d[4+n:]
	}
	return e, nil
}

// Query is a message to send.
type Query struct {
	ID    uint16
	Flags uint16
	// Question is the question, or nil for a message with a header alone.
	Question *Question
	// Authority holds the records of the authority section, such as the SOA
	// of a transfer.
	Authority []dns.RR
	// EDNS is the record OPT, or nil.
	EDNS *EDNS
}

// Pack returns the message q in the form of the wire.
func (q *Query) Pack() ([]byte, error) {
	m := &dns.Msg{Ns: q.Authority}
	m.Options = dns.MsgOptionPackExpand
	if err := m.Pack(); err != nil {
		return nil, fmt.Errorf("packing the query: %w", err)
	}
	rest := m.Data[dns.MsgPrefixSize+headerLen:]
	b := make([]byte, headerLen, 512)
	binary.BigEndian.PutUint16(b, q.ID)
	binary.BigEndian.PutUint16(b[2:], q.Flags)
	binary.BigEndian.PutUint16(b[8:], uint16(len(q.Authority)))
	if q.Question != nil {
		b[5] = 1
		b = append(b, q.Question.Name...)
		b = binary.BigEndian.AppendUint16(b, q.Question.Type)
		b = binary.BigEndian.AppendUint16(b, q.Question.Class)
	}
	b = append(b, rest...)
	if e := q.EDNS; e != nil {
		b[11] = 1
		b = append(b, 0)
		b = binary.BigEndian.AppendUint16(b, dns.TypeOPT)
		b = binary.BigEndian.AppendUint16(b, uint16(e.Size))
		b = append(b, byte(e.rcode), byte(e.Version))
		b = binary.BigEndian.AppendUint16(b, e.Flags)
		n := 0
		for _, o := range e.Options {
			n += 4 + len(o.Data)
		}
		b = binary.BigEndian.AppendUint16(b, uint16(n))
		for _, o := range e.Options {
			b = binary.BigEndian.AppendUint16(b, o.Code)
			b = binary.BigEndian.AppendUint16(b, uint16(len(o.Data)))
			b = append(b, o.Data...)
		}
	}
	if len(b) > dns.MaxMsgSize {
		return nil, fmt.Errorf("a query of %d bytes is too long: %w", len(b), ErrFormat)
	}
	return b, nil
}
