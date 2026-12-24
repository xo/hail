// Package sftp speaks version 3 of the SSH file transfer protocol, as
// draft-ietf-secsh-filexfer-02 describes it, with the extensions of OpenSSH,
// which the file PROTOCOL of OpenSSH describes. It holds a [Server] and a
// [Client]. Both work over any reader and writer, so they need no SSH, and
// both reach files only through vfs. The applets sftp-server, sftp and scp
// use it (D47).
//
// Neither side trusts the other. Each packet has at most [MaxPacket] bytes,
// and the length is checked before the memory is taken. Each length and
// each count inside a packet is checked against the bytes that the packet
// still holds. The client refuses a name from a listing that is not a plain
// file name, so that a server cannot make it write outside its target.
package sftp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

const (
	// MaxPacket is the largest packet that either side takes, without the
	// four bytes of its length.
	MaxPacket = 256 * 1024
	// MaxData is the most data in one read or write.
	MaxData = MaxPacket - 1024

	// protocolVersion is the version of the protocol.
	protocolVersion = 3
)

// The types of a packet.
const (
	typeInit          = 1
	typeVersion       = 2
	typeOpen          = 3
	typeClose         = 4
	typeRead          = 5
	typeWrite         = 6
	typeLstat         = 7
	typeFstat         = 8
	typeSetstat       = 9
	typeFsetstat      = 10
	typeOpendir       = 11
	typeReaddir       = 12
	typeRemove        = 13
	typeMkdir         = 14
	typeRmdir         = 15
	typeRealpath      = 16
	typeStat          = 17
	typeRename        = 18
	typeReadlink      = 19
	typeSymlink       = 20
	typeStatus        = 101
	typeHandle        = 102
	typeData          = 103
	typeName          = 104
	typeAttrs         = 105
	typeExtended      = 200
	typeExtendedReply = 201
)

// The flags of an open.
const (
	openRead   = 0x01
	openWrite  = 0x02
	openAppend = 0x04
	openCreate = 0x08
	openTrunc  = 0x10
	openExcl   = 0x20
)

// Status is the status that a server gives.
type Status uint32

// The statuses of version 3.
const (
	StatusOK               Status = 0
	StatusEOF              Status = 1
	StatusNoSuchFile       Status = 2
	StatusPermissionDenied Status = 3
	StatusFailure          Status = 4
	StatusBadMessage       Status = 5
	StatusNoConnection     Status = 6
	StatusConnectionLost   Status = 7
	StatusUnsupported      Status = 8
)

// Error returns the text that the client of OpenSSH prints for s.
func (s Status) Error() string {
	switch s {
	case StatusOK:
		return "No error"
	case StatusEOF:
		return "End of file"
	case StatusNoSuchFile:
		return "No such file or directory"
	case StatusPermissionDenied:
		return "Permission denied"
	case StatusFailure:
		return "Failure"
	case StatusBadMessage:
		return "Bad message"
	case StatusNoConnection:
		return "No connection"
	case StatusConnectionLost:
		return "Connection lost"
	case StatusUnsupported:
		return "Operation unsupported"
	}
	return "Unknown status"
}

// message returns the text that the server of OpenSSH sends with s.
func (s Status) message() string {
	switch s {
	case StatusOK:
		return "Success"
	case StatusNoSuchFile:
		return "No such file"
	case StatusEOF, StatusPermissionDenied, StatusFailure, StatusBadMessage,
		StatusNoConnection, StatusConnectionLost, StatusUnsupported:
		return s.Error()
	}
	return "Unknown error"
}

// The flags of [Attr], which say what fields it holds.
const (
	AttrSize     = 0x00000001
	AttrIDs      = 0x00000002
	AttrPerm     = 0x00000004
	AttrTimes    = 0x00000008
	attrExtended = 0x80000000
)

// maxExtended is the most extended attributes of a file.
const maxExtended = 0x100000

// The type bits of the field Perm of [Attr], as st_mode of stat(2) holds
// them.
const (
	ModeType    = 0o170000
	ModeFIFO    = 0o010000
	ModeChar    = 0o020000
	ModeDir     = 0o040000
	ModeBlock   = 0o060000
	ModeRegular = 0o100000
	ModeLink    = 0o120000
	ModeSocket  = 0o140000
)

// Attr holds the attributes of a file. Flags says which fields count.
type Attr struct {
	Flags        uint32
	Size         uint64
	UID, GID     uint32
	Perm         uint32
	Atime, Mtime uint32
}

// IsDir reports whether a describes a directory.
func (a *Attr) IsDir() bool { return a.Perm&ModeType == ModeDir }

// IsRegular reports whether a describes a regular file.
func (a *Attr) IsRegular() bool { return a.Perm&ModeType == ModeRegular }

// IsLink reports whether a describes a symbolic link.
func (a *Attr) IsLink() bool { return a.Perm&ModeType == ModeLink }

// UnixMode returns the mode m as st_mode of stat(2) holds it.
func UnixMode(m fs.FileMode) uint32 {
	u := mode.FromFileMode(m)
	switch {
	case m&fs.ModeDir != 0:
		return u | ModeDir
	case m&fs.ModeSymlink != 0:
		return u | ModeLink
	case m&fs.ModeNamedPipe != 0:
		return u | ModeFIFO
	case m&fs.ModeSocket != 0:
		return u | ModeSocket
	case m&fs.ModeCharDevice != 0:
		return u | ModeChar
	case m&fs.ModeDevice != 0:
		return u | ModeBlock
	}
	return u | ModeRegular
}

// AttrOf returns the attributes of the file that fi describes.
func AttrOf(fi fs.FileInfo) Attr {
	a := Attr{
		Flags: AttrSize | AttrIDs | AttrPerm | AttrTimes,
		Size:  uint64(fi.Size()),
		Perm:  UnixMode(fi.Mode()),
		Mtime: uint32(fi.ModTime().Unix()),
	}
	a.Atime = a.Mtime
	if st, ok := vfs.StatOf(fi); ok {
		a.UID, a.GID = uint32(st.UID), uint32(st.GID)
		a.Atime = uint32(st.Atime.Unix())
	}
	return a
}

// times returns the times of a.
func (a *Attr) times() (atime, mtime time.Time) {
	return time.Unix(int64(a.Atime), 0), time.Unix(int64(a.Mtime), 0)
}

// packet is a packet that is written. The first four bytes hold its length.
type packet []byte

// newPacket starts a packet of the type typ, with room for size bytes more
// than its head.
func newPacket(typ byte, size int) packet {
	p := make(packet, 5, 5+size)
	p[4] = typ
	return p
}

func (p *packet) u32(v uint32) { *p = binary.BigEndian.AppendUint32(*p, v) }

func (p *packet) u64(v uint64) { *p = binary.BigEndian.AppendUint64(*p, v) }

func (p *packet) str(s string) {
	p.u32(uint32(len(s)))
	*p = append(*p, s...)
}

func (p *packet) bytes(b []byte) {
	p.u32(uint32(len(b)))
	*p = append(*p, b...)
}

func (p *packet) attr(a Attr) {
	a.Flags &^= attrExtended
	p.u32(a.Flags)
	if a.Flags&AttrSize != 0 {
		p.u64(a.Size)
	}
	if a.Flags&AttrIDs != 0 {
		p.u32(a.UID)
		p.u32(a.GID)
	}
	if a.Flags&AttrPerm != 0 {
		p.u32(a.Perm)
	}
	if a.Flags&AttrTimes != 0 {
		p.u32(a.Atime)
		p.u32(a.Mtime)
	}
}

// finish sets the length, and returns the bytes to write.
func (p packet) finish() []byte {
	binary.BigEndian.PutUint32(p, uint32(len(p)-4))
	return p
}

// The errors of a packet that cannot be read, with the texts of OpenSSH.
var (
	errIncomplete = errors.New("incomplete message")
	errFormat     = errors.New("invalid format")
)

// parser reads the fields of a packet. After the first error, each method
// returns a zero value.
type parser struct {
	b   []byte
	err error
}

// take returns the next n bytes, which stay part of the packet.
func (r *parser) take(n uint32) []byte {
	if r.err == nil && uint64(n) > uint64(len(r.b)) {
		r.err = errIncomplete
	}
	if r.err != nil {
		return nil
	}
	b := r.b[:n:n]
	r.b = r.b[n:]
	return b
}

func (r *parser) u8() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *parser) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (r *parser) u64() uint64 {
	if b := r.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

// bytes returns a string of bytes, which stays part of the packet.
func (r *parser) bytes() []byte { return r.take(r.u32()) }

// str returns a string that is a name or a text. A NUL byte is an error,
// except at the end, where OpenSSH drops it.
func (r *parser) str() string {
	b := r.bytes()
	if n := len(b); n > 0 && b[n-1] == 0 {
		b = b[:n-1]
	}
	s := string(b)
	if r.err == nil && strings.IndexByte(s, 0) >= 0 {
		r.err = errFormat
		return ""
	}
	return s
}

func (r *parser) attr() Attr {
	a := Attr{Flags: r.u32()}
	if a.Flags&AttrSize != 0 {
		a.Size = r.u64()
	}
	if a.Flags&AttrIDs != 0 {
		a.UID = r.u32()
		a.GID = r.u32()
	}
	if a.Flags&AttrPerm != 0 {
		a.Perm = r.u32()
	}
	if a.Flags&AttrTimes != 0 {
		a.Atime = r.u32()
		a.Mtime = r.u32()
	}
	if a.Flags&attrExtended != 0 {
		n := r.u32()
		if r.err == nil && n > maxExtended {
			r.err = errFormat
		}
		for i := uint32(0); i < n && r.err == nil; i++ {
			r.str()
			r.bytes()
		}
	}
	return a
}

// tooLongError is the error of a packet that is longer than [MaxPacket].
type tooLongError uint32

func (e tooLongError) Error() string {
	return fmt.Sprintf("Received message too long %d", uint32(e))
}

// readPacket reads one packet from r into buf, or into new memory when buf
// is too small, and returns it without its length. It returns io.EOF only
// at the start of a packet. The length is checked before the memory is
// taken.
func readPacket(r io.Reader, buf []byte) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > MaxPacket {
		return nil, tooLongError(n)
	}
	if uint32(cap(buf)) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	if _, err := io.ReadFull(r, buf); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buf, nil
}
