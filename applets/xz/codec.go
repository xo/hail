package xz

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/ulikunitz/xz/lzma"
)

// This file offers the formats .xz and .lzma to the applet zstd, which
// reads and writes them too.

// The codes of liblzma that a Fault holds.
const (
	FaultMemory  = 6
	FaultFormat  = 7
	FaultOptions = 8
	FaultData    = 9
	FaultEnd     = 10
)

// The memory that the decoders of liblzma count on top of the dictionary.
const (
	streamMemory = 66200
	aloneMemory  = 66016
)

// Fault is a fault of the compressed data. Code is the result of liblzma.
// Need is the memory that the data needs, for FaultMemory.
type Fault struct {
	Code int
	Need uint64
}

func (f *Fault) Error() string {
	return fmt.Sprintf("the decoder of xz ends with the code %d", f.Code)
}

// DecodeOne decodes one stream of the format .xz, or .lzma with alone, from
// r to w. It leaves the data after the stream in r. A stream that needs more
// memory than limit is a fault, before the memory is taken.
func DecodeOne(w io.Writer, r *bufio.Reader, alone bool, limit uint64) error {
	src := &source{r: r}
	dst := &sink{w: w, limit: limit, warn: func(codeError) {}}
	var err error
	if alone {
		err = decodeAlone(src, dst)
	} else {
		err = decodeXZ(src, dst, true)
	}
	var ce codeError
	if !errors.As(err, &ce) {
		return err
	}
	f := &Fault{Code: FaultData}
	switch ce {
	case errBuf:
		f.Code = FaultEnd
	case errMem:
		f.Code, f.Need = FaultMemory, dst.need
	case errFormat:
		f.Code = FaultFormat
	case errOptions:
		f.Code = FaultOptions
	}
	return f
}

// decodeAlone decodes a stream of the format .lzma, and no more.
func decodeAlone(src *source, dst *sink) error {
	head, err := src.r.Peek(lzma.HeaderLen)
	if err != nil {
		src.note(err)
		return src.fault(err)
	}
	if !lzmaProps(head[0]) {
		return errFormat
	}
	if err := dst.reserve(uint64(binary.LittleEndian.Uint32(head[1:])) + aloneMemory); err != nil {
		return err
	}
	r, err := lzma.NewReader(src)
	if err != nil {
		var de *lzma.ErrDictSize
		if errors.As(err, &de) {
			return errMem
		}
		return src.fault(err)
	}
	return copyLZMA(src, dst, r)
}

// Encode compresses r into w in the format .xz, or .lzma with alone. preset
// goes from 0 to 9.
func Encode(ctx context.Context, w io.Writer, r io.Reader, alone bool, preset int) error {
	e := encoding{format: formatXZ, preset: preset, check: checkCRC64}
	if alone {
		e.format = formatLZMA
	}
	return encode(ctx, &source{r: bufio.NewReaderSize(r, 64<<10)}, &sink{w: w}, e)
}
