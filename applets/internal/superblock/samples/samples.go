// Package samples holds small images of file systems and of other contents of
// disks for the tests. mkfs programs made most of them, and the others were
// written by hand from the descriptions of their formats. Only the pages that
// a probe reads are kept.
package samples

import (
	"bufio"
	"compress/gzip"
	"embed"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
)

//go:embed *.gz
var files embed.FS

// pageSize is the size of a page of an image.
const pageSize = 4096

// Image is an image of a disk whose other pages hold zeros. It is an
// [io.ReaderAt] and an [io.WriterAt].
type Image struct {
	Size  int64
	Pages map[int64][]byte
}

// Names returns the names of the images, in order.
func Names() []string {
	list, err := files.ReadDir(".")
	if err != nil {
		panic(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, strings.TrimSuffix(e.Name(), ".gz"))
	}
	slices.Sort(names)
	return names
}

// Open returns the image with the name.
func Open(name string) (*Image, error) {
	f, err := files.Open(name + ".gz")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("reading the image %s: %w", name, err)
	}
	return read(bufio.NewReader(z))
}

// read reads an image: its size and then each page, with its number before
// it, as numbers of 64 bits with the lowest byte first.
func read(r io.Reader) (*Image, error) {
	img := &Image{Pages: make(map[int64][]byte)}
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	img.Size = int64(binary.LittleEndian.Uint64(head[:]))
	for {
		if _, err := io.ReadFull(r, head[:]); err == io.EOF {
			return img, nil
		} else if err != nil {
			return nil, err
		}
		page := make([]byte, pageSize)
		if _, err := io.ReadFull(r, page); err != nil {
			return nil, err
		}
		img.Pages[int64(binary.LittleEndian.Uint64(head[:]))] = page
	}
}

// Write writes the image to w, in the form that Open reads.
func (img *Image) Write(w io.Writer) error {
	z, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	var b []byte
	b = binary.LittleEndian.AppendUint64(b, uint64(img.Size))
	list := make([]int64, 0, len(img.Pages))
	for n := range img.Pages {
		list = append(list, n)
	}
	slices.Sort(list)
	for _, n := range list {
		b = binary.LittleEndian.AppendUint64(b, uint64(n))
		b = append(b, img.Pages[n]...)
	}
	if _, err := z.Write(b); err != nil {
		return err
	}
	return z.Close()
}

// ReadAt reads the bytes from off, as [io.ReaderAt] says.
func (img *Image) ReadAt(b []byte, off int64) (int, error) {
	n := 0
	for n < len(b) {
		if off >= img.Size {
			return n, io.EOF
		}
		start := off % pageSize
		k := int(min(pageSize-start, int64(len(b)-n), img.Size-off))
		part := b[n : n+k]
		if page := img.Pages[off/pageSize]; page != nil {
			copy(part, page[start:])
		} else {
			clear(part)
		}
		n, off = n+k, off+int64(k)
	}
	return n, nil
}

// WriteAt changes the bytes from off.
func (img *Image) WriteAt(b []byte, off int64) (int, error) {
	for i, c := range b {
		at := off + int64(i)
		if at < 0 || at >= img.Size {
			return i, io.ErrShortWrite
		}
		page := img.Pages[at/pageSize]
		if page == nil {
			page = make([]byte, pageSize)
			img.Pages[at/pageSize] = page
		}
		page[at%pageSize] = c
	}
	return len(b), nil
}

// Clone returns a copy of the image.
func (img *Image) Clone() *Image {
	c := &Image{Size: img.Size, Pages: make(map[int64][]byte, len(img.Pages))}
	for n, p := range img.Pages {
		c.Pages[n] = slices.Clone(p)
	}
	return c
}
