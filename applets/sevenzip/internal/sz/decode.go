package sz

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"strconv"

	"github.com/ulikunitz/xz/lzma"
)

const (
	// maxDict is the largest dictionary that the reader makes: 1 GiB, and
	// a quarter of it on a system of 32 bits.
	maxDict = 1 << (28 + 2*(strconv.IntSize/64))
	// maxRatio bounds how many bytes LZMA gives for one packed byte. A
	// match of 273 bytes needs a third of a bit at least.
	maxRatio = 8192
	// readSize is the size of the buffer before a decoder of LZMA.
	readSize = 32 << 10
)

// OpenFolder returns the data of the folder i. It calls password when the
// folder is encrypted. The reader gives an error of the package when the
// data does not follow the format, or when it ends too soon.
func (a *Archive) OpenFolder(i int, password Password) (io.Reader, error) {
	return a.open(i, password)
}

func (a *Archive) open(i int, password Password) (io.Reader, error) {
	f := &a.Folders[i]
	for _, c := range f.Coders {
		if !Supported(c.Method) {
			return nil, ErrMethod
		}
	}
	pass := ""
	if f.Encrypted() {
		if password == nil {
			return nil, ErrPassword
		}
		var err error
		if pass, err = password(); err != nil {
			return nil, err
		}
	}
	return a.coder(f, f.main(), pass)
}

// Supported reports whether the package decodes the method.
func Supported(method uint64) bool {
	switch method {
	case MethodCopy, MethodDelta, MethodBCJ, MethodPPC, MethodIA64, MethodARM, MethodARMT, MethodSPARC, MethodARM64,
		MethodLZMA2, MethodSwap2, MethodSwap4, MethodLZMA, MethodBCJ7z, MethodBCJ2, MethodPPC7z, MethodIA647z,
		MethodARM7z, MethodARMT7z, MethodSPARC7z, MethodDeflate, MethodBZip2, MethodAES:
		return true
	}
	return false
}

// input is a packed stream of a coder, with a bound on its size.
type input struct {
	r    io.Reader
	size uint64
}

// coder returns the output of the coder c of the folder f. The folder has
// no circle, so the calls end.
func (a *Archive) coder(f *Folder, c int, pass string) (io.Reader, error) {
	first := f.firstIn(c)
	in := make([]input, f.Coders[c].NumIn)
	for i := range in {
		for _, b := range f.Binds {
			if b.In != first+i {
				continue
			}
			r, err := a.coder(f, b.Out, pass)
			if err != nil {
				return nil, err
			}
			in[i] = input{r, f.Sizes[b.Out]}
		}
		for k, p := range f.Packed {
			if p == first+i {
				n := a.packSizes[f.first+k]
				in[i] = input{&source{io.NewSectionReader(a.r, a.packStart+int64(a.packPos[f.first+k]), int64(n))}, n}
			}
		}
		if in[i].r == nil {
			return nil, ErrHeader
		}
	}
	r, err := a.decoder(&f.Coders[c], in, f.Sizes[c], pass)
	if err != nil {
		return nil, dataError(err)
	}
	return &sized{r: r, left: f.Sizes[c]}, nil
}

// decoder returns the plain data, of size bytes, of the packed streams in.
func (a *Archive) decoder(c *Coder, in []input, size uint64, pass string) (io.Reader, error) {
	if c.Method == MethodBCJ2 {
		rs := make([]io.Reader, len(in))
		for i := range in {
			rs[i] = in[i].r
		}
		return newBCJ2(rs, size)
	}
	if len(in) != 1 {
		return nil, ErrMethod
	}
	r := in[0].r
	switch c.Method {
	case MethodCopy:
		return r, nil
	case MethodAES:
		power, salt, iv, err := aesProps(c.Props)
		if err != nil {
			return nil, err
		}
		return newAESReader(r, a.keys.get(power, salt, pass), iv)
	case MethodDeflate:
		return flate.NewReader(r), nil
	case MethodBZip2:
		return bzip2.NewReader(r), nil
	case MethodLZMA:
		if len(c.Props) != 5 {
			return nil, ErrMethod
		}
		if size == 0 {
			return eofReader{}, nil
		}
		dict, err := dictSize(uint64(binary.LittleEndian.Uint32(c.Props[1:])), size, in[0].size)
		if err != nil {
			return nil, err
		}
		if _, err := lzma.PropertiesForCode(c.Props[0]); err != nil {
			return nil, ErrMethod
		}
		// The header of a .lzma file, which the module reads.
		head := []byte{c.Props[0]}
		head = binary.LittleEndian.AppendUint32(head, uint32(dict))
		head = binary.LittleEndian.AppendUint64(head, size)
		// The module reads one byte at a time.
		br := bufio.NewReaderSize(io.MultiReader(bytes.NewReader(head), r), readSize)
		return lzma.ReaderConfig{DictCap: maxDict}.NewReader(br)
	case MethodLZMA2:
		if len(c.Props) != 1 || c.Props[0] > 40 {
			return nil, ErrMethod
		}
		dict, err := dictSize(DictLZMA2(c.Props[0]), size, in[0].size)
		if err != nil {
			return nil, err
		}
		return lzma.Reader2Config{DictCap: dict}.NewReader2(bufio.NewReaderSize(r, readSize))
	}
	conv, err := newConverter(*c, false)
	if err != nil {
		return nil, err
	}
	if conv == nil {
		return nil, ErrMethod
	}
	return newFilterReader(r, conv), nil
}

// DictLZMA2 returns the size of the dictionary that the property b of LZMA2
// names.
func DictLZMA2(b byte) uint64 {
	if b >= 40 {
		return 1<<32 - 1
	}
	return uint64(2|b&1) << (b/2 + 11)
}

// dictSize returns the size of the dictionary to make: no more than the
// plain data, which size gives, and no more than what packed bytes can give.
func dictSize(dict, size, packed uint64) (int, error) {
	dict = max(min(dict, size), lzma.MinDictCap)
	if packed < 1<<40 {
		dict = min(dict, packed*maxRatio+lzma.MinDictCap)
	}
	if dict > maxDict {
		return 0, ErrMemory
	}
	return int(dict), nil
}

// eofReader is a reader without data.
type eofReader struct{}

func (eofReader) Read([]byte) (int, error) {
	return 0, io.EOF
}

// ReadError is an error of the file that holds the archive.
type ReadError struct {
	err error
}

func (e *ReadError) Error() string {
	return e.err.Error()
}

// Unwrap returns the error of the file.
func (e *ReadError) Unwrap() error {
	return e.err
}

// source marks the errors of the file of the archive, so that they do not
// look like damaged data.
type source struct {
	r io.Reader
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		err = &ReadError{err}
	}
	return n, err
}

// sized gives at most left bytes of r. It turns the errors of the decoders
// into the errors of the package, and finds data that ends too soon.
type sized struct {
	r    io.Reader
	left uint64
}

func (s *sized) Read(p []byte) (int, error) {
	if s.left == 0 {
		return 0, io.EOF
	}
	if uint64(len(p)) > s.left {
		p = p[:s.left]
	}
	n, err := s.r.Read(p)
	s.left -= uint64(n)
	switch {
	case err == nil:
	case s.left == 0:
		err = nil
	default:
		err = dataError(err)
	}
	return n, err
}

// dataError returns the error of the package for the error err of a
// decoder.
func dataError(err error) error {
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, ErrDataEnd):
		return ErrDataEnd
	case errors.Is(err, ErrData), errors.Is(err, ErrMethod), errors.Is(err, ErrMemory), errors.As(err, new(*ReadError)):
		return err
	}
	return ErrData
}
