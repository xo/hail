// Package superblock finds what a disk, a partition or an image of one
// holds: a file system, a swap area, a member of a RAID or of LVM, an
// encrypted volume, or a table of partitions. It reads the label, the UUID and
// the sizes of the content.
//
// Each format is written from its public description. The names and the order
// of the tags are those of blkid of util-linux 2.42.4 (D51), so that a script
// reads the same text.
//
// The content is hostile data. The package reads a limited number of pages,
// never outside the part that the caller names, and it checks each length and
// each offset that it takes from the content. The values of the tags are the
// bytes of the content, and can hold control characters.
package superblock

import (
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Tag is one fact about a content, such as LABEL and its text.
type Tag struct {
	Name, Value string
}

// The usages of a content.
const (
	FileSystem = "filesystem"
	RAID       = "raid"
	Crypto     = "crypto"
	Other      = "other"
)

// Options holds what a probe looks at.
type Options struct {
	// Offset and Size give the part of the data to read. A Size of 0 is the
	// rest of the data.
	Offset, Size int64
	// SectorSize is the size of a sector, or 0 for 512. A GPT counts in
	// sectors.
	SectorSize int
	// Session is the offset of the last session of a disc.
	Session int64
	// Skip reports whether a content of the type and the usage does not
	// count. It is nil when each content counts.
	Skip func(fstype, usage string) bool
}

// Content is one content that the data holds.
type Content struct {
	Type, Usage string
	Tags        []Tag
	// wiped is the size of the start of the device that a new content of this
	// type clears. A table of partitions in it is newer than the content.
	wiped int64
}

// Get returns the value of the tag, or "".
func (c *Content) Get(name string) string {
	return Get(c.Tags, name)
}

// Get returns the value of the tag in the list, or "".
func Get(tags []Tag, name string) string {
	for _, t := range tags {
		if t.Name == name {
			return t.Value
		}
	}
	return ""
}

func (c *Content) add(name, value string) {
	if value != "" {
		c.Tags = append(c.Tags, Tag{name, value})
	}
}

func (c *Content) addUint(name string, n uint64) {
	c.Tags = append(c.Tags, Tag{name, strconv.FormatUint(n, 10)})
}

// blockSizes adds the size of a block of the file system, and the smallest
// size that the system reads.
func (c *Content) blockSizes(fs, block uint64) {
	c.addUint("FSBLOCKSIZE", fs)
	c.addUint("BLOCK_SIZE", block)
}

// AmbiguousError is the error of data with more than one content. The rest
// of an old file system can be one of them.
type AmbiguousError struct {
	Contents []Content
}

// Error returns the message, with the types.
func (err *AmbiguousError) Error() string {
	list := make([]string, 0, len(err.Contents))
	for _, c := range err.Contents {
		list = append(list, c.Type)
	}
	return "more than one content: " + strings.Join(list, ", ")
}

// ErrNone is the error of data with no content that the package knows.
var ErrNone = errors.New("no known content")

// format is one format. probe returns nil when the data is not of it.
type format func(r *reader) *Content

// The formats, in the order of blkid. The first member of a RAID and the
// first encrypted volume end the search, because the rest of the data can
// belong to what the member or the volume holds.
var formats = [...]format{
	probeMD, probeBcachefs, probeLVM2, probeVerity, probeLUKS,
	probeFAT, probeSwap, probeXFS, probeExt, probeJFS, probeDisc,
	probeZFS, probeHFSPlus, probeNTFS, probeCramfs, probeRomfs, probeMinix,
	probeSquashfs, probeBtrfs, probeBFS, probeNILFS2, probeExFAT, probeF2FS,
	probeAPFS, probeEROFS,
}

// Types returns the types of a content that the package finds, in the order of
// the formats.
func Types() []string {
	return []string{
		"linux_raid_member", "bcachefs", "LVM2_member", "DM_verity_hash", "crypto_LUKS",
		"vfat", "swsuspend", "swap", "xfs", "ext4", "ext3", "ext2", "jbd", "jfs", "udf", "iso9660",
		"zfs_member", "hfsplus", "ntfs", "cramfs", "romfs", "minix", "squashfs", "squashfs3",
		"btrfs", "bfs", "nilfs2", "exfat", "f2fs", "apfs", "erofs",
	}
}

// Result is what a probe found.
type Result struct {
	// Content is the content, or nil.
	Content *Content
	// Table is the table of partitions, or nil.
	Table *Table
}

// Tags returns the tags of the content and of the table.
func (res *Result) Tags() []Tag {
	var tags []Tag
	if c := res.Content; c != nil {
		tags = append(tags, c.Tags...)
		tags = append(tags, Tag{"TYPE", c.Type}, Tag{"USAGE", c.Usage})
	}
	if t := res.Table; t != nil {
		if t.UUID != "" {
			tags = append(tags, Tag{"PTUUID", t.UUID})
		}
		tags = append(tags, Tag{"PTTYPE", t.Type})
	}
	return tags
}

// Probe finds the content and the table of partitions of r, which holds size
// bytes. A size of 0 is one that the caller does not know. Then the formats
// at the end of the data are not found. The error is ErrNone, an
// *AmbiguousError, or the error of a read.
func Probe(r io.ReaderAt, size int64, o Options) (*Result, error) {
	rd, err := newReader(r, size, o)
	if err != nil {
		return nil, err
	}
	var list []Content
	for _, f := range formats {
		c := f(rd)
		if c == nil || o.Skip != nil && o.Skip(c.Type, c.Usage) {
			continue
		}
		list = append(list, *c)
		if c.Usage == RAID || c.Usage == Crypto {
			// The volume hides the file system that was found before it.
			break
		}
	}
	var res Result
	switch {
	case len(list) > 1:
		return nil, &AmbiguousError{list}
	case len(list) == 1:
		res.Content = &list[0]
	}
	// A disk that is a member of a RAID as a whole has no table of its own.
	if c := res.Content; c == nil || c.Usage != RAID || c.wiped > 0 {
		res.Table = readTable(rd)
		if res.Table != nil && c != nil && c.wiped > 0 {
			res.Content = nil
		}
	}
	if res.Content == nil && res.Table == nil {
		if rd.err != nil {
			return nil, rd.err
		}
		return nil, ErrNone
	}
	return &res, nil
}

// ReadTable returns the table of partitions of r with its partitions.
func ReadTable(r io.ReaderAt, size int64, o Options) (*Table, error) {
	rd, err := newReader(r, size, o)
	if err != nil {
		return nil, err
	}
	t := readTable(rd)
	if t == nil {
		if rd.err != nil {
			return nil, rd.err
		}
		return nil, ErrNone
	}
	return t, nil
}

const (
	// pageSize is the unit of the reads. A disk of Windows or of a BSD
	// system reads whole sectors only.
	pageSize = 4096
	// maxPages is the most that a probe reads.
	maxPages = 2048
	// maxRead is the longest single part of the data that a format asks for.
	maxRead = 1 << 20
)

// reader reads parts of the data, and keeps the pages.
type reader struct {
	r          io.ReaderAt
	base, size int64
	sector     int64
	session    int64
	pages      map[int64][]byte
	// err is the first error of a read that is not the end of the data.
	err error
}

func newReader(r io.ReaderAt, size int64, o Options) (*reader, error) {
	if o.Offset < 0 || o.Size < 0 || o.Session < 0 || size < 0 || o.Offset > 1<<62 {
		return nil, errors.New("offset or size out of range")
	}
	if size > 0 {
		if o.Offset >= size {
			return nil, ErrNone
		}
		size -= o.Offset
	}
	if o.Size > 0 && (size == 0 || o.Size < size) {
		size = o.Size
	}
	rd := &reader{r: r, base: o.Offset, size: size, session: o.Session, sector: 512, pages: make(map[int64][]byte)}
	if s := int64(o.SectorSize); s >= 512 && s <= 64<<10 && s&(s-1) == 0 {
		rd.sector = s
	}
	return rd, nil
}

// at returns n bytes from the offset off, or nil when the data does not hold
// them all. The caller does not change the bytes.
func (r *reader) at(off int64, n int) []byte {
	if off < 0 || n <= 0 || n > maxRead || off > 1<<62 {
		return nil
	}
	if r.size > 0 && (off >= r.size || int64(n) > r.size-off) {
		return nil
	}
	off += r.base
	page, start := off/pageSize, int(off%pageSize)
	if b := r.page(page); start+n <= pageSize {
		if len(b) < start+n {
			return nil
		}
		return b[start : start+n : start+n]
	}
	out := make([]byte, 0, n)
	for len(out) < n {
		b := r.page(page)
		if len(b) <= start {
			return nil
		}
		out = append(out, b[start:min(len(b), start+n-len(out))]...)
		if len(out) < n && len(b) < pageSize {
			return nil
		}
		page, start = page+1, 0
	}
	return out
}

// page returns the page n of the data, which is short at the end.
func (r *reader) page(n int64) []byte {
	if b, ok := r.pages[n]; ok {
		return b
	}
	if len(r.pages) >= maxPages {
		return nil
	}
	b := make([]byte, pageSize)
	k, err := r.r.ReadAt(b, n*pageSize)
	if err != nil && !errors.Is(err, io.EOF) && r.err == nil {
		r.err = err
	}
	b = b[:max(0, min(k, pageSize))]
	r.pages[n] = b
	return b
}

// has reports whether the text s is at the offset off.
func (r *reader) has(off int64, s string) bool {
	return string(r.at(off, len(s))) == s
}

var (
	le = binary.LittleEndian
	be = binary.BigEndian
)

// isPower2 reports whether n is a power of two from lo to hi.
func isPower2(n, lo, hi uint64) bool {
	return n >= lo && n <= hi && n&(n-1) == 0
}

// allZero reports whether b holds only zeros.
func allZero(b []byte) bool {
	return !slices.ContainsFunc(b, func(c byte) bool { return c != 0 })
}
