package utmp

import (
	"bufio"
	"io"
)

// Reader reads the records of a file from the first to the last, as the file
// has them, for the applet utmpdump. A part of a record at the end is left
// out.
type Reader struct {
	native, form *Form
	others       []*Form
	br           *bufio.Reader
	offset       int64
}

// NewReader returns a reader of a file from the system goos, as runtime.GOOS
// names it. The file says itself when it has another form.
func NewReader(goos string) *Reader {
	return &Reader{native: Native(goos), others: forms}
}

// Start reads r from its first byte. size is the size of the file, or 0 when
// it is not known.
func (d *Reader) Start(r io.Reader, size int64) {
	d.br, d.offset = bufio.NewReaderSize(r, 64*Size), 0
	head, _ := d.br.Peek(64 * Size)
	d.form = detect(head, max(size, int64(len(head))), d.native, d.others)
}

// Continue reads the same file from the place that Offset gives, where r is
// now.
func (d *Reader) Continue(r io.Reader) { d.br = bufio.NewReaderSize(r, 64*Size) }

// Offset returns the end of the last record that Next gave.
func (d *Reader) Offset() int64 { return d.offset }

// Next returns the next record. It fails with io.EOF after the last one.
func (d *Reader) Next() (Record, error) {
	buf, err := d.form.next(d.br)
	switch {
	case err == io.ErrUnexpectedEOF:
		return Record{}, io.EOF
	case err != nil:
		return Record{}, err
	}
	d.offset += int64(len(buf))
	if d.form.size == 0 {
		// The length before the record.
		d.offset += 2
	}
	return d.form.parse(buf), nil
}
