package zstd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
)

// This file holds --list. It reads the headers of the frames and of their
// blocks, and decodes no data.

// listing is what --list shows of a file, or of all the files.
type listing struct {
	frames, skips int
	// plain is the size of the data, which counts when noPlain is false.
	packed, plain uint64
	noPlain       bool
	window        uint64
	sum           bool
	check         [4]byte
	dictID        uint32
	files         int
}

// result is what the reading of a file gives. The numbers are those of
// zstd, which the status shows.
type result int

// The results.
const (
	listOK result = iota
	listFault
	listOther
	listCut
)

// list lists the files.
func (p *prog) list() error {
	if slices.Contains(p.files, stdinName) {
		return p.message("zstd: --list does not support reading from standard input \n")
	}
	if len(p.files) == 0 {
		if !p.inv.IsTerminal(0) {
			p.log(showErrors, "zstd: --list does not support reading from standard input \n")
		}
		return p.message("No files given \n")
	}
	rows := p.show <= showNormal
	if rows {
		if _, err := io.WriteString(p.inv.Stdout, "Frames  Skips  Compressed  Uncompressed  Ratio  Check  Filename\n"); err != nil {
			return err
		}
	}
	status := 0
	total := listing{sum: true}
	for _, name := range p.files {
		ok, err := p.listFile(name, &total)
		if err != nil {
			return err
		}
		if !ok {
			status = 1
		}
	}
	if rows && len(p.files) > 1 {
		sum := ""
		if total.sum {
			sum = "XXH64"
		}
		if _, err := fmt.Fprintf(p.inv.Stdout, "----------------------------------------------------------------- \n%s",
			p.row(&total, sum, fmt.Sprintf("%d files", total.files))); err != nil {
			return err
		}
	}
	if status != 0 {
		return &stop{status}
	}
	return nil
}

// row returns the line of l, with the name of its check and the name of its
// file.
func (p *prog) row(l *listing, sum, name string) string {
	head := fmt.Sprintf("%6d  %5d  %s", l.skips+l.frames, l.skips, p.human(l.packed, 6, 4))
	if l.noPlain {
		return fmt.Sprintf("%s                       %5s  %s\n", head, sum, name)
	}
	return fmt.Sprintf("%s  %s  %5.3f  %5s  %s\n", head, p.human(l.plain, 8, 4), l.ratio(), sum, name)
}

// ratio returns the size of the data for each byte of the file.
func (l *listing) ratio() float64 {
	if l.packed == 0 {
		return 0
	}
	return float64(l.plain) / float64(l.packed)
}

// listFile lists one file, and adds it to total. ok is false when the file
// has a fault. The error is one of the standard output.
func (p *prog) listFile(name string, total *listing) (ok bool, err error) {
	var l listing
	r, err := p.readFrames(name, &l)
	if err != nil {
		return false, err
	}
	var text string
	switch r {
	case listOther:
		text = fmt.Sprintf("File \"%s\" not compressed by zstd \n", name)
	case listCut:
		text = fmt.Sprintf("File \"%s\" is truncated \n", name)
	case listFault:
		if l.files > 0 {
			p.log(showErrors, "Error while parsing \"%s\" \n", name)
		}
	}
	if l.files > 0 && (r == listOK || r == listFault) {
		text = p.details(name, &l)
		total.frames += l.frames
		total.skips += l.skips
		total.packed += l.packed
		total.plain += l.plain
		total.noPlain = total.noPlain || l.noPlain
		total.sum = total.sum && l.sum
		total.files++
	} else if p.show > showNormal {
		text += "\n"
	}
	_, err = io.WriteString(p.inv.Stdout, text)
	return r == listOK, err
}

// details returns the text about the file name: a row, or with -v a
// paragraph.
func (p *prog) details(name string, l *listing) string {
	sum := "None"
	if l.sum {
		sum = "XXH64"
	}
	if p.show <= showNormal {
		return p.row(l, sum, name)
	}
	size := func(title string, n uint64) string {
		return fmt.Sprintf("%s: %s (%d B)\n", title, p.human(n, 0, 0), n)
	}
	text := fmt.Sprintf("%s \n# Zstandard Frames: %d\n", name, l.frames)
	if l.skips > 0 {
		text += fmt.Sprintf("# Skippable Frames: %d\n", l.skips)
	}
	text += fmt.Sprintf("DictID: %d\n", l.dictID)
	text += size("Window Size", l.window) + size("Compressed Size", l.packed)
	if !l.noPlain {
		text += size("Decompressed Size", l.plain) + fmt.Sprintf("Ratio: %.4f\n", l.ratio())
	}
	if l.sum && l.frames == 1 {
		sum = fmt.Sprintf("%s %08x", sum, binary.LittleEndian.Uint32(l.check[:]))
	}
	return text + "Check: " + sum + "\n\n"
}

// scanner reads parts of a file from the start to the end. It moves over
// the other parts, where the file can.
type scanner struct {
	r io.Reader
	// at is the position to read next, and pos the position of r.
	at, pos uint64
}

// read reads up to len(b) bytes at the position. It gives fewer bytes at the
// end of the file, and then no error.
func (s *scanner) read(b []byte) (int, error) {
	if s.at != s.pos {
		if k, ok := s.r.(io.Seeker); ok && s.at <= 1<<62 {
			if _, err := k.Seek(int64(s.at), io.SeekStart); err != nil {
				return 0, err
			}
			s.pos = s.at
		} else {
			for s.pos < s.at {
				n, err := io.CopyN(io.Discard, s.r, int64(min(s.at-s.pos, 1<<30)))
				s.pos += uint64(n)
				if errors.Is(err, io.EOF) {
					return 0, nil
				}
				if err != nil {
					return 0, err
				}
			}
		}
	}
	n, err := io.ReadFull(s.r, b)
	s.pos += uint64(n)
	s.at = s.pos
	if isEnd(err) {
		err = nil
	}
	return n, err
}

// readFrames reads the frames of the file name into l. It counts the file in
// l when zstd can open it. The error is the end of the context.
func (p *prog) readFrames(name string, l *listing) (result, error) {
	info, err := p.inv.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		p.log(showErrors, "Error : %s is not a file \n", name)
		return listFault, nil
	}
	f, info, ok := p.openInput(name)
	if !ok {
		p.log(showErrors, "Error: could not open source file %s \n", name)
		return listFault, nil
	}
	defer f.Close()
	l.files = 1
	l.packed = uint64(info.Size())
	s := &scanner{r: f}
	fault := func(r result, format string, args ...any) (result, error) {
		p.log(showErrors, format+" \n", args...)
		return r, nil
	}
	var buf [maxHeader]byte
	for {
		if err := p.ctx.Err(); err != nil {
			return 0, err
		}
		start := s.at
		n, err := s.read(buf[:])
		switch {
		case err != nil:
			return fault(listFault, "Error: did not reach end of file but ran out of frames")
		case n == 0 && l.packed > 0 && start != l.packed:
			return fault(listCut, "Error: seeked to position %d, which is beyond file size of %d\n", start, l.packed)
		case n == 0 && l.packed > 0:
			return listOK, nil
		case n < minHeader:
			return fault(listOther, "Error: reached end of file with incomplete frame")
		}
		magic := binary.LittleEndian.Uint32(buf[:])
		switch {
		case magic&^15 == skipMagic:
			if n < 8 {
				return fault(listCut, "Error: reached end of file with incomplete skippable frame")
			}
			s.at = start + 8 + uint64(binary.LittleEndian.Uint32(buf[4:]))
			l.skips++
			continue
		case magic != frameMagic:
			return listOther, nil
		}
		h, err := parseHeader(buf[:n])
		if err != nil {
			l.noPlain = true
			return fault(listFault, "Error: could not decode frame header")
		}
		l.noPlain = l.noPlain || !h.hasSize
		l.plain += h.size
		if l.dictID != 0 && l.dictID != h.dictID {
			fmt.Fprint(p.inv.Stderr, "WARNING: File contains multiple frames with different dictionary IDs. Showing dictID 0 instead")
			l.dictID = 0
		} else {
			l.dictID = h.dictID
		}
		l.window = h.window
		s.at = start + uint64(h.length)
		for last := false; !last; {
			if err := p.ctx.Err(); err != nil {
				return 0, err
			}
			if n, err := s.read(buf[:3]); n < 3 || err != nil {
				return fault(listFault, "Error while reading block header")
			}
			size, end, err := blockHeader(buf[:3])
			if err != nil {
				return fault(listFault, "Error: unsupported block type")
			}
			s.at += uint64(size)
			last = end
		}
		if h.sum {
			l.sum = true
			if n, err := s.read(l.check[:]); n < 4 || err != nil {
				return fault(listFault, "Error: could not read checksum")
			}
		}
		l.frames++
	}
}
