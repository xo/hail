package xz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/internal/numeric"
)

// This file holds --list, which follows list.c of xz. It reads the
// streams of a .xz file from its end, as lzma_file_info_decoder does, and
// reads no compressed data. -vv, which reads each block header, is not
// supported.

// listStream is one stream of a .xz file.
type listStream struct {
	// offset and plainOffset are the offsets of the stream in the file
	// and in the uncompressed data.
	offset, plainOffset int64
	// size is the size of the stream without its padding, and plain
	// the size of its uncompressed data.
	size, plain int64
	check       int
	padding     int64
	blocks      []record
}

// listFile is what --list finds in one file.
type listFile struct {
	streams []listStream
	// size is the size of the file, and plain the size of all its
	// uncompressed data.
	size, plain int64
}

// checks returns the set of the checks of f, with bit i for the check i.
func (f *listFile) checks() uint32 {
	var c uint32
	for _, s := range f.streams {
		c |= 1 << s.check
	}
	return c
}

// blockCount returns the number of blocks in f.
func (f *listFile) blockCount() int {
	n := 0
	for _, s := range f.streams {
		n += len(s.blocks)
	}
	return n
}

// padding returns the size of all the stream padding in f.
func (f *listFile) padding() int64 {
	var n int64
	for _, s := range f.streams {
		n += s.padding
	}
	return n
}

// listTotals sums the files that --list showed.
type listTotals struct {
	files, streams, blocks int64
	size, plain, padding   int64
	checks                 uint32
}

// The errors that lzma_file_info_decoder gives.
var (
	errListFormat = errors.New("File format not recognized")
	errListData   = errors.New("Compressed data is corrupt")
)

// readerAt gives io.ReaderAt for a file that can only seek.
type readerAt struct {
	r io.ReadSeeker
}

func (r readerAt) ReadAt(p []byte, off int64) (int, error) {
	if _, err := r.r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.r, p)
}

// list shows what the .xz file name holds, as list_file of xz does.
func (x *xzer) list(name string) {
	if x.verbosity >= vVerbose && !x.o.robot && (x.filesTotal != 1 || name != stdinName) {
		x.printName(name)
	}
	if name == stdinName {
		x.errorf("--list does not support reading from standard input")
		return
	}
	f, err := x.inv.OpenFile(name, 0, 0)
	if err != nil {
		x.errorf("%s: %s", x.mask(name), errText(err))
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		x.errorf("%s: %s", x.mask(name), errText(err))
		return
	}
	if !x.srcOK(name, fi) {
		return
	}
	var ra io.ReaderAt
	switch r := f.(type) {
	case io.ReaderAt:
		ra = r
	case io.ReadSeeker:
		ra = readerAt{r}
	default:
		x.errorf("%s: %s", x.mask(name), errText(errors.ErrUnsupported))
		return
	}
	lf, err := readListFile(ra, fi)
	if err != nil {
		var re *readError
		if errors.As(err, &re) {
			x.errorf("%s: Read error: %s", x.mask(name), errText(re.err))
		} else {
			x.errorf("%s: %s", x.mask(name), err)
		}
		return
	}
	switch {
	case x.o.robot:
		x.listRobot(name, lf)
	case x.verbosity <= vWarning:
		x.listBasic(name, lf)
	default:
		x.listAdvanced(lf)
	}
	t := &x.totals
	t.files++
	t.streams += int64(len(lf.streams))
	t.blocks += int64(lf.blockCount())
	t.size += lf.size
	t.plain += lf.plain
	t.padding += lf.padding()
	t.checks |= lf.checks()
}

// printName writes the name of the file before its listing, as
// print_filename of xz does in list mode.
func (x *xzer) printName(name string) {
	if x.namePrinted {
		_ = x.out.WriteByte('\n')
	}
	x.namePrinted = true
	if x.filesTotal == 0 {
		fmt.Fprintf(x.out, "%s (%d)\n", x.mask(name), x.filesPos)
	} else {
		fmt.Fprintf(x.out, "%s (%d/%d)\n", x.mask(name), x.filesPos, x.filesTotal)
	}
}

// readListFile reads the streams of the file r with the information fi
// from its end.
func readListFile(r io.ReaderAt, fi fs.FileInfo) (*listFile, error) {
	size := fi.Size()
	switch {
	case size <= 0:
		return nil, errors.New("File is empty")
	case size < 2*12:
		return nil, errors.New("Too small to be a valid .xz file")
	}
	read := func(off int64, n int64) ([]byte, error) {
		b := make([]byte, n)
		if _, err := r.ReadAt(b, off); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, errListData
			}
			return nil, &readError{err}
		}
		return b, nil
	}
	head, err := read(0, 12)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(head[:6], headerMagic) {
		return nil, errListFormat
	}
	lf := &listFile{size: size}
	pos := size
	for pos > 0 {
		// Stream padding comes in words of four zero bytes.
		var padding int64
		for pos >= 4 {
			w, err := read(pos-4, 4)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(w, []byte{0, 0, 0, 0}) {
				break
			}
			pos -= 4
			padding += 4
		}
		if pos < 2*12 {
			return nil, errListData
		}
		foot, err := read(pos-12, 12)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(foot[10:], footerMagic) || crc32.ChecksumIEEE(foot[4:10]) != le32(foot) || foot[8] != 0 || foot[9] > 15 {
			return nil, errListData
		}
		indexSize := (int64(le32(foot[4:8])) + 1) * 4
		if indexSize > pos-24 {
			return nil, errListData
		}
		index, err := read(pos-12-indexSize, indexSize)
		if err != nil {
			return nil, err
		}
		blocks, err := parseIndex(index)
		if err != nil {
			return nil, err
		}
		s := listStream{check: int(foot[9]), padding: padding, blocks: blocks}
		var data int64
		for _, b := range blocks {
			data += int64((b.unpadded + 3) &^ 3)
			s.plain += int64(b.uncompressed)
		}
		s.size = 12 + data + indexSize + 12
		start := pos - s.size
		if data < 0 || start < 0 {
			return nil, errListData
		}
		head, err := read(start, 12)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(head[:6], headerMagic) || crc32.ChecksumIEEE(head[6:8]) != le32(head[8:]) || !bytes.Equal(head[6:8], foot[8:10]) {
			return nil, errListData
		}
		s.offset = start
		lf.streams = append(lf.streams, s)
		lf.plain += s.plain
		pos = start
	}
	// The streams were read from the end.
	for i, j := 0, len(lf.streams)-1; i < j; i, j = i+1, j-1 {
		lf.streams[i], lf.streams[j] = lf.streams[j], lf.streams[i]
	}
	var plain int64
	for i := range lf.streams {
		lf.streams[i].plainOffset = plain
		plain += lf.streams[i].plain
	}
	return lf, nil
}

// parseIndex reads the records of the index b of a stream.
func parseIndex(b []byte) ([]record, error) {
	if len(b) < 8 || b[0] != 0 || crc32.ChecksumIEEE(b[:len(b)-4]) != le32(b[len(b)-4:]) {
		return nil, errListData
	}
	body := b[1 : len(b)-4]
	uvarint := func() (uint64, bool) {
		v, n := binary.Uvarint(body)
		// An .xz number takes at most 9 bytes, and ends without a
		// zero byte.
		if n <= 0 || n > 9 || n > 1 && body[n-1] == 0 {
			return 0, false
		}
		body = body[n:]
		return v, true
	}
	count, ok := uvarint()
	if !ok || count > uint64(len(body)/2) {
		return nil, errListData
	}
	records := make([]record, 0, count)
	for range count {
		var r record
		if r.unpadded, ok = uvarint(); !ok || r.unpadded < 5 || r.unpadded > 1<<62 {
			return nil, errListData
		}
		if r.uncompressed, ok = uvarint(); !ok || r.uncompressed > 1<<62 {
			return nil, errListData
		}
		records = append(records, r)
	}
	if len(body) > 3 {
		return nil, errListData
	}
	for _, c := range body {
		if c != 0 {
			return nil, errListData
		}
	}
	return records, nil
}

// checkNames holds the names of the checks, by their ID.
var checkNames = [16]string{"None", "CRC32", "Unknown-2", "Unknown-3", "CRC64", "Unknown-5", "Unknown-6",
	"Unknown-7", "Unknown-8", "Unknown-9", "SHA-256", "Unknown-11", "Unknown-12", "Unknown-13", "Unknown-14", "Unknown-15"}

// checkList returns the names of the checks in the set c, joined by sep.
func checkList(c uint32, sep string) string {
	if c == 0 {
		c = 1
	}
	var names []string
	for i, n := range checkNames {
		if c&(1<<i) != 0 {
			names = append(names, n)
		}
	}
	return strings.Join(names, sep)
}

// ratio returns the ratio of the sizes, as get_ratio of xz does.
func ratio(compressed, plain int64) string {
	if plain == 0 {
		return "---"
	}
	r := float64(compressed) / float64(plain)
	if r > 9.999 {
		return "---"
	}
	return fmt.Sprintf("%.3f", r)
}

// ratio returns the ratio of the sizes with the decimal sign of the locale,
// for a person. The output of --robot keeps the point.
func (x *xzer) ratio(compressed, plain int64) string {
	return x.signs().Swap(ratio(compressed, plain))
}

// group returns v with the digits in groups, as the locale writes them.
func (x *xzer) group(v int64) string {
	return x.signs().Group(strconv.FormatInt(v, 10))
}

// signs returns the signs of the locale of numbers, and asks for them once.
func (x *xzer) signs() numeric.Locale {
	if x.numbers == nil {
		l := x.inv.Numbers()
		x.numbers = &l
	}
	return *x.numbers
}

// niceBytes writes v as niceSize, and adds the bytes from 10000 up.
func (x *xzer) niceBytes(v int64) string {
	s := x.niceSize(v)
	if v >= 10000 {
		s += " (" + x.group(v) + " B)"
	}
	return s
}

// listBasic writes the line of the file f, as print_info_basic of xz does.
func (x *xzer) listBasic(name string, f *listFile) {
	if !x.headingDone {
		x.headingDone = true
		fmt.Fprintln(x.out, "Strms  Blocks   Compressed Uncompressed  Ratio  Check   Filename")
	}
	fmt.Fprintf(x.out, "%5s %7s  %11s  %11s  %5s  %-7s %s\n", x.group(int64(len(f.streams))), x.group(int64(f.blockCount())), x.niceSize(f.size),
		x.niceSize(f.plain), x.ratio(f.size, f.plain), checkList(f.checks(), ","), x.mask(name))
}

// listSummary writes the lines that print_adv_helper of xz writes.
func (x *xzer) listSummary(streams, blocks, size, plain int64, checks uint32, padding int64) {
	fmt.Fprintf(x.out, "  %-18s %s\n", "Streams:", x.group(streams))
	fmt.Fprintf(x.out, "  %-18s %s\n", "Blocks:", x.group(blocks))
	fmt.Fprintf(x.out, "  %-18s %s\n", "Compressed size:", x.niceBytes(size))
	fmt.Fprintf(x.out, "  %-18s %s\n", "Uncompressed size:", x.niceBytes(plain))
	fmt.Fprintf(x.out, "  %-18s %s\n", "Ratio:", x.ratio(size, plain))
	fmt.Fprintf(x.out, "  %-18s %s\n", "Check:", checkList(checks, ", "))
	fmt.Fprintf(x.out, "  %-18s %s\n", "Stream Padding:", x.niceBytes(padding))
}

// listAdvanced writes the tables of the file f, as print_info_adv of xz
// does for -v.
func (x *xzer) listAdvanced(f *listFile) {
	x.listSummary(int64(len(f.streams)), int64(f.blockCount()), f.size, f.plain, f.checks(), f.padding())
	fmt.Fprintf(x.out, "  Streams:\n    %6s %9s %15s %15s %15s %15s  %5s  %-10s %7s\n",
		"Stream", "Blocks", "CompOffset", "UncompOffset", "CompSize", "UncompSize", "Ratio", "Check", "Padding")
	for i, s := range f.streams {
		fmt.Fprintf(x.out, "    %6s %9s %15s %15s %15s %15s  %5s  %-10s %7s\n", x.group(int64(i+1)), x.group(int64(len(s.blocks))), x.group(s.offset),
			x.group(s.plainOffset), x.group(s.size), x.group(s.plain), x.ratio(s.size, s.plain), checkNames[s.check], x.group(s.padding))
	}
	if f.blockCount() == 0 {
		return
	}
	fmt.Fprintf(x.out, "  Blocks:\n    %6s %9s %15s %15s %15s %15s  %5s  %s\n",
		"Stream", "Block", "CompOffset", "UncompOffset", "TotalSize", "UncompSize", "Ratio", "Check")
	for i, s := range f.streams {
		off, plain := s.offset+12, s.plainOffset
		for j, b := range s.blocks {
			total := int64((b.unpadded + 3) &^ 3)
			fmt.Fprintf(x.out, "    %6s %9s %15s %15s %15s %15s  %5s  %s\n", x.group(int64(i+1)), x.group(int64(j+1)), x.group(off), x.group(plain), x.group(total),
				x.group(int64(b.uncompressed)), x.ratio(total, int64(b.uncompressed)), checkNames[s.check])
			off += total
			plain += int64(b.uncompressed)
		}
	}
}

// listRobot writes the lines of the file f for --robot, as
// print_info_robot of xz does.
func (x *xzer) listRobot(name string, f *listFile) {
	fmt.Fprintf(x.out, "name\t%s\n", x.mask(name))
	fmt.Fprintf(x.out, "file\t%d\t%d\t%d\t%d\t%s\t%s\t%d\n", len(f.streams), f.blockCount(), f.size, f.plain,
		ratio(f.size, f.plain), checkList(f.checks(), ","), f.padding())
	if x.verbosity < vVerbose {
		return
	}
	for i, s := range f.streams {
		fmt.Fprintf(x.out, "stream\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t%s\t%d\n", i+1, len(s.blocks), s.offset,
			s.plainOffset, s.size, s.plain, ratio(s.size, s.plain), checkNames[s.check], s.padding)
	}
	n := 0
	for i, s := range f.streams {
		off, plain := s.offset+12, s.plainOffset
		for j, b := range s.blocks {
			n++
			total := int64((b.unpadded + 3) &^ 3)
			fmt.Fprintf(x.out, "block\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t%s\n", i+1, j+1, n, off, plain, total,
				b.uncompressed, ratio(total, int64(b.uncompressed)), checkNames[s.check])
			off += total
			plain += int64(b.uncompressed)
		}
	}
}

// listTotals writes the totals after the files, as list_totals of xz does.
func (x *xzer) listTotals() {
	t := &x.totals
	switch {
	case x.o.robot:
		fmt.Fprintf(x.out, "totals\t%d\t%d\t%d\t%d\t%s\t%s\t%d\t%d\n", t.streams, t.blocks, t.size, t.plain,
			ratio(t.size, t.plain), checkList(t.checks, ","), t.padding, t.files)
	case t.files <= 1:
	case x.verbosity <= vWarning:
		fmt.Fprintln(x.out, strings.Repeat("-", 79))
		files := "files"
		if t.files == 1 {
			files = "file"
		}
		fmt.Fprintf(x.out, "%5s %7s  %11s  %11s  %5s  %-7s %s %s\n", x.group(t.streams), x.group(t.blocks), x.niceSize(t.size),
			x.niceSize(t.plain), x.ratio(t.size, t.plain), checkList(t.checks, ","), x.group(t.files), files)
	default:
		fmt.Fprintf(x.out, "\nTotals:\n  %-18s %s\n", "Number of files:", x.group(t.files))
		x.listSummary(t.streams, t.blocks, t.size, t.plain, t.checks, t.padding)
	}
}
