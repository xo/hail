// Package sz reads and writes the container .7z of 7-Zip, for the applet
// 7z. It follows the description of the format in DOC/7zFormat.txt and
// DOC/Methods.txt of 7-Zip 26.06.
//
// A .7z file holds packed streams and then a header, which is usually
// packed too. The header names folders. A folder is a chain of coders, such
// as BCJ, LZMA2 and AES-256, whose output is the data of one or more files,
// one after the other. The package calls such a chain a [Folder], as the
// format does. 7-Zip shows it as a block.
//
// Every count and every size in a header comes from outside. The reader
// checks each count against the bytes that the header still holds before it
// makes a slice of it, and each dictionary against the sizes of the streams.
package sz

import (
	"errors"
	"time"
)

// The errors of an archive. Each one is a state that 7-Zip shows in its own
// words.
var (
	// ErrFormat is the error of a file that is not a .7z file.
	ErrFormat = errors.New("is not archive")
	// ErrTruncated is the error of an archive that ends before its header.
	ErrTruncated = errors.New("unexpected end of archive")
	// ErrHeader is the error of a header that does not follow the format.
	ErrHeader = errors.New("headers error")
	// ErrHeaderCRC is the error of a header with a wrong CRC.
	ErrHeaderCRC = errors.New("wrong CRC of the header")
	// ErrPassword is the error of a header that the password does not
	// open.
	ErrPassword = errors.New("wrong password")
	// ErrMethod is the error of a coder that the package does not have.
	ErrMethod = errors.New("unsupported method")
	// ErrData is the error of packed data that no encoder writes.
	ErrData = errors.New("data error")
	// ErrDataEnd is the error of packed data that ends too soon.
	ErrDataEnd = errors.New("unexpected end of data")
	// ErrMemory is the error of a dictionary over the limit of the package.
	ErrMemory = errors.New("cannot allocate memory")
)

// The identifiers of the methods, from DOC/Methods.txt.
const (
	MethodCopy    = 0x00
	MethodDelta   = 0x03
	MethodBCJ     = 0x04
	MethodPPC     = 0x05
	MethodIA64    = 0x06
	MethodARM     = 0x07
	MethodARMT    = 0x08
	MethodSPARC   = 0x09
	MethodARM64   = 0x0a
	MethodRISCV   = 0x0b
	MethodLZMA2   = 0x21
	MethodSwap2   = 0x020302
	MethodSwap4   = 0x020304
	MethodLZMA    = 0x030101
	MethodBCJ7z   = 0x03030103
	MethodBCJ2    = 0x0303011b
	MethodPPC7z   = 0x03030205
	MethodIA647z  = 0x03030401
	MethodARM7z   = 0x03030501
	MethodARMT7z  = 0x03030701
	MethodSPARC7z = 0x03030805
	MethodPPMd    = 0x030401
	MethodDeflate = 0x040108
	MethodDefl64  = 0x040109
	MethodBZip2   = 0x040202
	MethodAES     = 0x06f10701
)

// The attributes of Windows of a file, and the bit of 7-Zip that says that
// the high 16 bits hold the mode of Unix.
const (
	AttrReadOnly  = 0x1
	AttrDirectory = 0x10
	AttrArchive   = 0x20
	AttrReparse   = 0x400
	AttrUnix      = 0x8000
)

// Coder is one step of a folder. It has NumIn packed streams and one stream
// of plain data.
type Coder struct {
	Method uint64
	Props  []byte
	NumIn  int
}

// Bind feeds the packed stream In from the plain stream of the coder Out.
// The packed streams of the coders of a folder have one count, from the
// first coder on.
type Bind struct {
	In, Out int
}

// Folder is a chain of coders, with the packed streams that it reads.
type Folder struct {
	Coders []Coder
	Binds  []Bind
	// Packed holds the packed stream of the coders that each packed
	// stream of the folder feeds.
	Packed []int
	// Sizes holds the size of the plain stream of each coder.
	Sizes []uint64
	// Files is the number of files in the folder.
	Files int

	crc    uint32
	hasCRC bool
	// first is the index of the first packed stream of the folder in the
	// archive.
	first int
}

// Encrypted reports whether the folder needs a password.
func (f *Folder) Encrypted() bool {
	for _, c := range f.Coders {
		if c.Method == MethodAES {
			return true
		}
	}
	return false
}

// main returns the index of the coder whose output is the data of the
// files, or -1.
func (f *Folder) main() int {
	for i := range f.Coders {
		if f.bindOut(i) < 0 {
			return i
		}
	}
	return -1
}

// bindOut returns the index of the bind that reads the output of the coder
// out, or -1.
func (f *Folder) bindOut(out int) int {
	for i, b := range f.Binds {
		if b.Out == out {
			return i
		}
	}
	return -1
}

// Size returns the size of the data of the folder.
func (f *Folder) Size() uint64 {
	if i := f.main(); i >= 0 {
		return f.Sizes[i]
	}
	return 0
}

// File is one member of an archive: a file, a folder of the file system, a
// link or an anti-item.
type File struct {
	Name string
	Size uint64
	// CRC is the CRC32 of the data, when HasCRC is true.
	CRC    uint32
	HasCRC bool
	// Attr holds the attributes, when HasAttr is true.
	Attr    uint32
	HasAttr bool
	// MTime, CTime and ATime are the times, or 0 where the archive has
	// none.
	MTime, CTime, ATime FileTime
	// Dir is true for a folder of the file system.
	Dir bool
	// Anti is true for an item that removes a file.
	Anti bool
	// Folder is the index of the folder that holds the data, or -1 for a
	// member without data.
	Folder int
}

// FileTime is a time as Windows counts it: units of 100 ns since the start
// of 1601 in UTC.
type FileTime uint64

// epoch is the number of seconds from 1601 to 1970.
const epoch = 11644473600

// FileTimeOf returns the time t as a FileTime, or 0 for a time before 1601.
func FileTimeOf(t time.Time) FileTime {
	sec := t.Unix() + epoch
	if sec < 0 || sec > 1<<63/10_000_000 {
		return 0
	}
	return FileTime(uint64(sec)*10_000_000 + uint64(t.Nanosecond()/100))
}

// Time returns the time in UTC.
func (t FileTime) Time() time.Time {
	return time.Unix(int64(t/10_000_000)-epoch, int64(t%10_000_000)*100).UTC()
}

// Fraction returns the units of 100 ns after the second.
func (t FileTime) Fraction() int {
	return int(t % 10_000_000)
}
