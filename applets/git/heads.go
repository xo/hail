//go:build !tinygo && !js && !wasip1

package git

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/format/idxfile"
	"github.com/go-git/go-git/v6/plumbing/format/packfile"
)

// maxHeads is the most packs that headers opens. It keeps a file open for
// each one.
const maxHeads = 64

// headers reads the types and the sizes of packed objects. Both are at the
// start of an object: a delta has the type of its base, and its data starts
// with the size of the result. go-git reads the whole object for its size,
// and opens the pack for each one.
type headers struct {
	files billy.Filesystem
	packs []*headPack
	src   *bufio.Reader
	z     inflater
	// kept holds objects for the deltas on them, and held is their size.
	kept map[packed][]byte
	held int
}

// inflater is a reader of zlib that can start again.
type inflater interface {
	io.ReadCloser
	zlib.Resetter
}

// noRev stands for the index from an offset to a name. go-git reads the
// start of it when it opens a pack, and the rest only for such a search.
type noRev struct{ *strings.Reader }

func (noRev) Close() error { return nil }

// headPack is an open pack.
type headPack struct {
	idx  *idxfile.LazyIndex
	f    billy.File
	size int64
	// hash is the length of a name.
	hash int
}

// newHeaders opens the packs of the storage. A pack that does not open is
// left out, and go-git then reports what is wrong with it.
func (s *packStore) newHeaders() *headers {
	h := &headers{files: s.Filesystem(), src: bufio.NewReaderSize(nil, 1024)}
	list, err := s.ObjectPacks()
	if err != nil || len(list) > maxHeads {
		return h
	}
	for _, sum := range list {
		if p, err := h.open(sum); err == nil {
			h.packs = append(h.packs, p)
		}
	}
	return h
}

func (h *headers) open(sum plumbing.Hash) (*headPack, error) {
	name := packDir + "/pack-" + sum.String()
	f, err := h.files.Open(name + ".pack")
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	idx, err := idxfile.NewLazyIndex(
		func() (idxfile.ReadAtCloser, error) { return h.files.Open(name + ".idx") },
		func() (idxfile.ReadAtCloser, error) {
			return noRev{strings.NewReader("RIDX\x00\x00\x00\x01\x00\x00\x00\x01")}, nil
		}, sum)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return &headPack{idx: idx, f: f, size: fi.Size(), hash: sum.Size()}, nil
}

// close closes the packs.
func (h *headers) close() {
	for _, p := range h.packs {
		_ = p.idx.Close()
		_ = p.f.Close()
	}
}

// packed is a place in a pack.
type packed struct {
	pack *headPack
	at   int64
}

// find returns the type and the size of the object o, and its place. ok is
// false when no pack gives them, and then go-git has to look for the object.
func (h *headers) find(o plumbing.Hash) (kind plumbing.ObjectType, size int64, in packed, ok bool) {
	for i, p := range h.packs {
		if !p.idx.MayContain(o) {
			continue
		}
		at, err := p.idx.FindOffset(o)
		if err != nil {
			continue
		}
		if i > 0 {
			// the next object is often in the same pack
			h.packs[0], h.packs[i] = p, h.packs[0]
		}
		kind, size, ok = h.read(p, at)
		return kind, size, packed{p, at}, ok
	}
	return plumbing.InvalidObject, 0, packed{}, false
}

// read returns the type and the size of the object at the offset at of p.
func (h *headers) read(p *headPack, at int64) (kind plumbing.ObjectType, size int64, ok bool) {
	for n := range maxChain + 1 {
		e, err := p.entry(at)
		if err != nil {
			return plumbing.InvalidObject, 0, false
		}
		if n == 0 {
			if size = e.size; e.base >= 0 {
				if size, err = h.result(p, &e); err != nil {
					return plumbing.InvalidObject, 0, false
				}
			}
		}
		if e.base < 0 {
			return e.kind, size, true
		}
		at = e.base
	}
	return plumbing.InvalidObject, 0, false
}

// packPart is what is before the data of an object in a pack.
type packPart struct {
	kind plumbing.ObjectType
	// size is the length of the data, and data its place.
	size, data int64
	// base is the place of the object that a delta changes, or -1.
	base int64
}

// entry reads the start of the object at the offset at.
func (p *headPack) entry(at int64) (packPart, error) {
	// the type and the size, and then an offset or a name
	var b [2*binary.MaxVarintLen64 + 32]byte
	got, err := p.f.ReadAt(b[:], at)
	if err != nil && !errors.Is(err, io.EOF) {
		return packPart{}, err
	}
	if got < 2 {
		return packPart{}, packfile.ErrMalformedPackfile
	}
	e := packPart{kind: plumbing.ObjectType(b[0] >> 4 & 7), size: int64(b[0] & 15), base: -1}
	i := 1
	for shift := 4; b[i-1]&0x80 != 0; i, shift = i+1, shift+7 {
		if i == got || shift > 55 {
			return packPart{}, packfile.ErrMalformedPackfile
		}
		e.size |= int64(b[i]&0x7f) << shift
	}
	switch e.kind {
	case plumbing.CommitObject, plumbing.TreeObject, plumbing.BlobObject, plumbing.TagObject:
	case plumbing.OFSDeltaObject:
		// each byte but the last adds one, so that no offset has two forms
		var back int64
		for more := true; more; i++ {
			if i == got || back > p.size {
				return packPart{}, packfile.ErrMalformedPackfile
			}
			back = back<<7 | int64(b[i]&0x7f)
			if more = b[i]&0x80 != 0; more {
				back++
			}
		}
		if back <= 0 || back > at {
			return packPart{}, packfile.ErrMalformedPackfile
		}
		e.base = at - back
	case plumbing.REFDeltaObject:
		name, ok := plumbing.FromBytes(b[i:min(i+p.hash, got)])
		if !ok {
			return packPart{}, packfile.ErrMalformedPackfile
		}
		if e.base, err = p.idx.FindOffset(name); err != nil {
			return packPart{}, err
		}
		i += p.hash
	default:
		return packPart{}, packfile.ErrMalformedPackfile
	}
	e.data = at + int64(i)
	return e, nil
}

// maxKept is the most bytes of objects that headers keeps for the deltas on
// them, and maxWhole the size of the largest object that content reads.
const (
	maxKept  = 64 << 20
	maxWhole = 16 << 20
)

// content returns the data of the object at the place in. An object that is
// large is an error, because it does not have to be in memory.
func (h *headers) content(in packed) ([]byte, error) {
	var chain []packPart
	var ats []int64
	var data []byte
	for at := in.at; ; {
		if b, ok := h.kept[packed{in.pack, at}]; ok {
			data = b
			break
		}
		e, err := in.pack.entry(at)
		if err != nil {
			return nil, err
		}
		if len(chain) > maxChain || e.size > maxWhole {
			return nil, errors.ErrUnsupported
		}
		chain, ats = append(chain, e), append(ats, at)
		if e.base < 0 {
			break
		}
		at = e.base
	}
	for i := len(chain) - 1; i >= 0; i-- {
		e := &chain[i]
		if err := h.inflate(in.pack, e); err != nil {
			return nil, err
		}
		b := make([]byte, e.size)
		if _, err := io.ReadFull(h.z, b); err != nil {
			return nil, err
		}
		if e.base >= 0 {
			_, first := binary.Uvarint(b)
			if first <= 0 {
				return nil, packfile.ErrMalformedPackfile
			}
			if size, n := binary.Uvarint(b[first:]); n <= 0 || size > maxWhole {
				return nil, errors.ErrUnsupported
			}
			var err error
			if b, err = packfile.PatchDelta(data, b); err != nil {
				return nil, err
			}
		}
		data = b
		if h.held += len(data); h.held > maxKept || h.kept == nil {
			h.kept, h.held = map[packed][]byte{}, len(data)
		}
		h.kept[packed{in.pack, ats[i]}] = data
	}
	return data, nil
}

// inflate starts h.z at the data of e.
func (h *headers) inflate(p *headPack, e *packPart) error {
	h.src.Reset(io.NewSectionReader(p.f, e.data, p.size))
	if h.z != nil {
		return h.z.Reset(h.src, nil)
	}
	z, err := zlib.NewReader(h.src)
	if err != nil {
		return err
	}
	var ok bool
	if h.z, ok = z.(inflater); !ok {
		return errors.ErrUnsupported
	}
	return nil
}

// result returns the size of the object that the delta e makes. The data of
// a delta starts with the size of its base and then has this one.
func (h *headers) result(p *headPack, e *packPart) (int64, error) {
	if err := h.inflate(p, e); err != nil {
		return 0, err
	}
	var b [2 * binary.MaxVarintLen64]byte
	n, err := io.ReadFull(h.z, b[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, err
	}
	_, first := binary.Uvarint(b[:n])
	if first <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	size, second := binary.Uvarint(b[first:n])
	if second <= 0 || int64(size) < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	return int64(size), nil
}
