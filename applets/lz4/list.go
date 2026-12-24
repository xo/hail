package lz4

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"

	"github.com/xo/hail/applets/internal/lz4"
)

// This file holds --list. It reads the headers of the frames and of their
// blocks, and decodes no data.

// The names of the kinds of frames.
const (
	typeFrame     = "LZ4Frame"
	typeLegacy    = "LegacyFrame"
	typeSkippable = "SkippableFrame"
)

// entry is one frame, or the sum of the frames of a file.
type entry struct {
	kind string
	// block is the kind of the blocks, such as B4I, or "-".
	block string
	sum   bool
	// size is the size of the frame, and plain the size of its data, which
	// counts when known is true.
	size, plain int64
	known       bool
}

// errNotLZ4 is the fault of a file that --list cannot read to its end.
var errNotLZ4 = errors.New("File format not recognized")

// list lists the files. It stops at the first file that it cannot read, as
// lz4 does.
func (p *prog) list(files []string) error {
	verbose := p.show >= showVerbose
	if !verbose {
		if _, err := fmt.Fprintf(p.inv.Stdout, "%10s %14s %5s %11s %13s %8s   %s\n",
			"Frames", "Type", "Block", "Compressed", "Uncompressed", "Ratio", "Filename"); err != nil {
			return err
		}
	}
	for i, name := range files {
		if !p.regular(name) {
			p.log(showErrors, "lz4: %s is not a regular file \n", name)
			return &stop{1}
		}
		if verbose {
			fmt.Fprintf(p.inv.Stdout, "%s(%d/%d)\n", path.Base(name), i+1, len(files))
			fmt.Fprintf(p.inv.Stdout, "%10s %14s %5s %8s %20s %20s %9s\n",
				"Frame", "Type", "Block", "Checksum", "Compressed", "Uncompressed", "Ratio")
		}
		if err := p.listFile(name, verbose); err != nil {
			if errors.Is(err, errNotLZ4) {
				p.log(showErrors, "lz4: %s: %s \n", name, err)
				return &stop{1}
			}
			return err
		}
	}
	return nil
}

// regular reports whether the file name is a regular file.
func (p *prog) regular(name string) bool {
	if name == stdinName {
		info := p.stdinInfo()
		return info != nil && info.Mode().IsRegular()
	}
	info, err := p.inv.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// stdinInfo returns the information of the standard input, or nil when it
// is not a file.
func (p *prog) stdinInfo() fs.FileInfo {
	if f, ok := p.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
		if info, err := f.Stat(); err == nil {
			return info
		}
	}
	return nil
}

// listFile lists one file.
func (p *prog) listFile(name string, verbose bool) error {
	f, _, ok := p.openInput(name)
	if !ok {
		return &stop{1}
	}
	defer f.Close()
	name = path.Base(name)
	in := &input{ctx: p.ctx, r: f}
	r := bufio.NewReader(in)
	offset := func() int64 { return in.n - int64(r.Buffered()) }
	var total entry
	frames := 0
	for {
		start := offset()
		e, err := p.nextFrame(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if cerr := p.ctx.Err(); cerr != nil {
			return cerr
		}
		if errors.Is(err, errNotLZ4) && offset() == start+4 {
			p.log(showVerbose, "Stream followed by undecodable data at position %d \n", offset())
		}
		if err != nil {
			return err
		}
		e.size = offset() - start
		frames++
		if verbose {
			if err := p.frameRow(frames, e); err != nil {
				return err
			}
		}
		if frames == 1 {
			total = *e
			continue
		}
		if total.kind != e.kind {
			total.kind = "-"
		}
		if total.block != e.block {
			total.block = "-"
		}
		total.size += e.size
		total.plain += e.plain
		total.known = total.known && e.known
	}
	if frames == 0 {
		return errNotLZ4
	}
	if verbose {
		_, err := fmt.Fprintln(p.inv.Stdout)
		return err
	}
	var err error
	if total.known {
		_, err = fmt.Fprintf(p.inv.Stdout, "%10d %14s %5s %11s %13s %8.2f%%  %s \n",
			frames, total.kind, total.block, human(total.size), human(total.plain), percent(total.size, total.plain), name)
	} else {
		_, err = fmt.Fprintf(p.inv.Stdout, "%10d %14s %5s %11s %13s %8s   %s\n",
			frames, total.kind, total.block, human(total.size), "-", "-", name)
	}
	return err
}

// frameRow writes the row of the frame number n.
func (p *prog) frameRow(n int, e *entry) error {
	sum, plain, ratio := "-", "-", fmt.Sprintf("%9s", "-")
	if e.sum {
		sum = "XXH32"
	}
	switch {
	case e.known:
		plain = strconv.FormatInt(e.plain, 10)
		ratio = fmt.Sprintf("%9.2f%%", percent(e.size, e.plain))
	case e.kind == typeFrame:
		ratio += " "
	}
	_, err := fmt.Fprintf(p.inv.Stdout, "%10d %14s %5s %8s %20d %20s %s\n", n, e.kind, e.block, sum, e.size, plain, ratio)
	return err
}

// human returns the size n with a suffix such as K.
func human(n int64) string {
	v := float64(n)
	unit := ""
	for _, u := range []string{"K", "M", "G", "T", "P", "E"} {
		if v < 1024 {
			break
		}
		v /= 1024
		unit = u
	}
	return fmt.Sprintf("%.2f%s", v, unit)
}

// nextFrame reads the headers of the next frame. The error is io.EOF at the
// end of r, and errNotLZ4 for a frame that is damaged or cut.
func (p *prog) nextFrame(r *bufio.Reader) (*entry, error) {
	var word [4]byte
	switch _, err := io.ReadFull(r, word[:]); {
	case errors.Is(err, io.EOF):
		return nil, io.EOF
	case err != nil:
		return nil, p.fail(40, "Unrecognized header : Magic Number unreadable")
	}
	magic := binary.LittleEndian.Uint32(word[:])
	switch {
	case lz4.IsSkippable(magic):
		if err := p.skip(r); err != nil {
			return nil, err
		}
		return &entry{kind: typeSkippable, block: "-"}, nil
	case magic == lz4.LegacyMagic:
		return &entry{kind: typeLegacy, block: "-"}, legacyBlocks(r)
	case magic != lz4.Magic:
		return nil, errNotLZ4
	}
	h, _, err := lz4.ReadHeader(r)
	if err != nil {
		return nil, errNotLZ4
	}
	e := &entry{kind: typeFrame, sum: h.ContentChecksum, plain: int64(h.Size), known: h.HasSize && h.Size > 0 && h.Size < 1<<62}
	link := "I"
	if h.Linked {
		link = "D"
	}
	e.block = "B" + strconv.Itoa(h.BlockID) + link
	for {
		if _, err := io.ReadFull(r, word[:]); err != nil {
			return nil, errNotLZ4
		}
		n := int64(binary.LittleEndian.Uint32(word[:]) &^ (1 << 31))
		if binary.LittleEndian.Uint32(word[:]) == 0 {
			break
		}
		if h.BlockChecksum {
			n += 4
		}
		if _, err := io.CopyN(io.Discard, r, n); err != nil {
			return nil, errNotLZ4
		}
	}
	if h.ContentChecksum {
		if _, err := io.ReadFull(r, word[:]); err != nil {
			return nil, errNotLZ4
		}
	}
	return e, nil
}

// legacyBlocks skips the blocks of a legacy frame, which ends at the end of
// r or before the magic number of another frame.
func legacyBlocks(r *bufio.Reader) error {
	for {
		word, err := r.Peek(4)
		if len(word) == 0 && errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errNotLZ4
		}
		n := binary.LittleEndian.Uint32(word)
		if n == lz4.Magic || n == lz4.LegacyMagic || lz4.IsSkippable(n) {
			return nil
		}
		if _, err := io.CopyN(io.Discard, r, 4+int64(n)); err != nil {
			return errNotLZ4
		}
	}
}
