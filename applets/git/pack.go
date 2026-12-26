//go:build !tinygo && !js && !wasip1

package git

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	formatcfg "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/format/idxfile"
	"github.com/go-git/go-git/v6/plumbing/format/index"
	"github.com/go-git/go-git/v6/plumbing/format/packfile"
	"github.com/go-git/go-git/v6/plumbing/format/revfile"
	"github.com/go-git/go-git/v6/plumbing/storer"
	"github.com/go-git/go-git/v6/storage"
	"github.com/go-git/go-git/v6/storage/filesystem"

	"github.com/xo/hail/applet"
)

// packStore is the storage of go-git with another writer of packs. The one of
// go-git v6.0.0-beta.2 keeps each object that a pack holds as a delta in
// memory until the pack ends, so that a clone of 14 MB needs 400 MB (D124).
// This one keeps only the objects that the next delta needs, and reads the
// pack and applies the deltas with the functions of go-git.
type packStore struct {
	*filesystem.Storage
	ctx context.Context
	// work is the work tree that takes the kind of a file from the index, or
	// is nil.
	work *folder
	// autocrlf is the setting core.autocrlf that holds for the repository. It
	// can come from another file than the one of the repository, and go-git
	// reads only that one. subCRLF is the value for a new submodule, which
	// has no file yet.
	autocrlf, subCRLF string
}

var (
	_ storer.PackfileWriter = (*packStore)(nil)
	_ storage.ModuleStorer  = (*packStore)(nil)
	_ storer.PackReader     = (*packWriter)(nil)
)

// packDir is the folder of the packs in a repository.
const packDir = "objects/pack"

// maxChain is the most deltas between an object and the one that is whole,
// as in go-git.
const maxChain = 4095

// maxWorkers is the most goroutines that apply deltas. Each one holds a few
// objects.
const maxWorkers = 4

// Module returns the storage of a submodule.
func (s *packStore) Module(name string) (storage.Storer, error) {
	m, err := s.Storage.Module(name)
	if err != nil {
		return nil, err
	}
	if f, ok := m.(*filesystem.Storage); ok {
		return &packStore{Storage: f, ctx: s.ctx, autocrlf: s.subCRLF, subCRLF: s.subCRLF}, nil
	}
	return m, nil
}

// Config returns the configuration, with the setting core.autocrlf that holds.
func (s *packStore) Config() (*config.Config, error) {
	cfg, err := s.Storage.Config()
	if err == nil && s.autocrlf != "" {
		cfg.Core.AutoCRLF = s.autocrlf
	}
	return cfg, err
}

// SetConfig stores the configuration. The setting core.autocrlf stays as it
// is in the file.
func (s *packStore) SetConfig(cfg *config.Config) error {
	if s.autocrlf == "" {
		return s.Storage.SetConfig(cfg)
	}
	c := *cfg
	c.Core.AutoCRLF = cfg.Raw.Section("core").Option("autocrlf")
	return s.Storage.SetConfig(&c)
}

// Index returns the index, and tells the work tree which files are links.
func (s *packStore) Index() (*index.Index, error) {
	idx, err := s.Storage.Index()
	if err != nil {
		return nil, err
	}
	s.work.setLinks(idx, false)
	return idx, nil
}

// SetIndex stores the index, and tells the work tree which files are links.
func (s *packStore) SetIndex(idx *index.Index) error {
	if err := s.Storage.SetIndex(idx); err != nil {
		return err
	}
	s.work.setLinks(idx, true)
	return nil
}

// PackfileWriter returns a writer of a new pack.
func (s *packStore) PackfileWriter() (io.WriteCloser, error) {
	cfg, err := s.Config()
	if err != nil {
		return nil, err
	}
	files := s.Filesystem()
	f, err := files.TempFile(packDir, "tmp_pack_")
	if err != nil {
		return nil, err
	}
	return &packWriter{store: s, files: files, f: f, sha256: cfg.Extensions.ObjectFormat == formatcfg.SHA256}, nil
}

// packWriter writes a pack, and then its index.
type packWriter struct {
	store  *packStore
	files  billy.Filesystem
	f      billy.File
	sha256 bool

	// objs holds the objects in the order of the pack.
	objs []packObject
	// waits holds the deltas on an object whose name is not known yet.
	mu    sync.Mutex
	waits map[plumbing.Hash][]int32
	// sum is the checksum of the pack, and size its length.
	sum  plumbing.Hash
	size int64
	// whole is true when each object of the pack has its name. Only then
	// does the pack go into the repository.
	whole bool
}

// packObject is one object of a pack.
type packObject struct {
	hash plumbing.Hash
	// at is the offset of the object, and content the one of its data.
	at, content, size int64
	crc               uint32
	kind              plumbing.ObjectType
	// first is the first delta on this object, and next the next delta on
	// the same object as this one. Both are -1 for none.
	first, next int32
}

// source is the reader that the scanner of go-git reads a pack from. It
// writes each byte to the file too. The scanner keeps the content of an
// object in memory unless its reader can seek, and it seeks only to the
// start.
type source struct {
	r    io.Reader
	w    io.Writer
	n    int64
	fail error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		if _, werr := s.w.Write(p[:n]); werr != nil {
			s.fail = werr
			return 0, werr
		}
		s.n += int64(n)
	}
	return n, err
}

func (s *source) Seek(off int64, whence int) (int64, error) {
	if off == 0 && whence == io.SeekStart && s.n == 0 {
		return 0, nil
	}
	return 0, errors.ErrUnsupported
}

// Write is there for the interface only: go-git calls ReadPack.
func (w *packWriter) Write([]byte) (int, error) { return 0, errors.ErrUnsupported }

// ReadPack reads a pack from r up to its end, and returns the number of
// bytes that it read.
func (w *packWriter) ReadPack(r io.Reader) (int64, error) {
	src := &source{r: r, w: w.f}
	var opts []packfile.ScannerOption
	if w.sha256 {
		opts = append(opts, packfile.WithSHA256())
	}
	s := packfile.NewScanner(src, opts...)
	// byRef holds the deltas that name their object by its hash
	byRef := map[plumbing.Hash][]int32{}
	for s.Scan() {
		switch data := s.Data(); data.Section {
		case packfile.ObjectSection:
			oh, ok := data.Value().(packfile.ObjectHeader)
			if !ok {
				return src.n, packfile.ErrMalformedPackfile
			}
			if len(w.objs) == 1<<31-1 {
				return src.n, errors.New("the pack has too many objects")
			}
			i := int32(len(w.objs))
			w.objs = append(w.objs, packObject{hash: oh.Hash, at: oh.Offset, content: oh.ContentOffset, size: oh.Size, crc: oh.Crc32, kind: oh.Type, first: -1, next: -1})
			switch oh.Type {
			case plumbing.OFSDeltaObject:
				base, ok := slices.BinarySearchFunc(w.objs[:i], oh.OffsetReference, func(o packObject, at int64) int { return cmp.Compare(o.at, at) })
				if !ok {
					return src.n, fmt.Errorf("%w: a delta names no object", packfile.ErrMalformedPackfile)
				}
				w.link(int32(base), i)
			case plumbing.REFDeltaObject:
				byRef[oh.Reference] = append(byRef[oh.Reference], i)
			}
		case packfile.FooterSection:
			sum, ok := data.Value().(plumbing.Hash)
			if !ok {
				return src.n, packfile.ErrMalformedPackfile
			}
			w.sum = sum
		}
	}
	if src.fail != nil {
		return src.n, src.fail
	}
	if err := s.Error(); err != nil {
		if errors.Is(err, packfile.ErrEmptyPackfile) {
			return src.n, nil
		}
		return src.n, err
	}
	size, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return src.n, err
	}
	w.size, w.waits = size, byRef
	if err := w.resolve(); err != nil {
		return src.n, err
	}
	w.whole = true
	return src.n, nil
}

// link makes the object i a delta on the object base.
func (w *packWriter) link(base, i int32) {
	w.objs[i].next, w.objs[base].first = w.objs[base].first, i
}

// adopt gives the object i, whose name is known, the deltas that wait for
// this name.
func (w *packWriter) adopt(i int32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.waits) == 0 {
		return
	}
	h := w.objs[i].hash
	for _, d := range w.waits[h] {
		w.link(i, d)
	}
	delete(w.waits, h)
}

// resolve finds the name of each object that the pack holds as a delta.
func (w *packWriter) resolve() error {
	var bases []int32
	for i := range w.objs {
		if w.objs[i].kind.IsDelta() {
			continue
		}
		w.adopt(int32(i))
		if w.objs[i].first >= 0 {
			bases = append(bases, int32(i))
		}
	}
	var at atomic.Int64
	var failed atomic.Bool
	workers := make([]*applet.Task, min(maxWorkers, len(bases)))
	errs := make([]error, len(workers))
	for n := range workers {
		workers[n] = applet.Go(func() {
			r := &resolver{w: w}
			for !failed.Load() {
				i := at.Add(1) - 1
				if i >= int64(len(bases)) {
					return
				}
				if errs[n] = r.tree(bases[i]); errs[n] != nil {
					failed.Store(true)
				}
			}
		})
	}
	for n, t := range workers {
		if err := t.Wait(); err != nil {
			errs[n] = err
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if len(w.waits) > 0 {
		return fmt.Errorf("%w: a delta names an object that the pack does not hold", packfile.ErrMalformedPackfile)
	}
	return nil
}

// resolver applies the deltas of a pack. Each goroutine has its own.
type resolver struct {
	w *packWriter
	z interface {
		io.ReadCloser
		zlib.Resetter
	}
	delta bytes.Buffer
}

// inflate appends the data of the object o to b.
func (r *resolver) inflate(b *bytes.Buffer, o *packObject) error {
	src := io.NewSectionReader(r.w.f, o.content, r.w.size-o.content)
	if r.z == nil {
		z, err := zlib.NewReader(src)
		if err != nil {
			return err
		}
		var ok bool
		if r.z, ok = z.(interface {
			io.ReadCloser
			zlib.Resetter
		}); !ok {
			return errors.ErrUnsupported
		}
	} else if err := r.z.Reset(src, nil); err != nil {
		return err
	}
	n, err := io.Copy(b, io.LimitReader(r.z, o.size+1))
	if err == nil && n != o.size {
		err = packfile.ErrMalformedPackfile
	}
	return err
}

// tree names each object that is a delta on the object base, or on one of
// those. An object leaves the memory before the last delta on it is
// followed, so a long chain holds two objects at a time.
func (r *resolver) tree(base int32) error {
	type level struct {
		data []byte
		next int32
	}
	objs := r.w.objs
	kind := objs[base].kind
	hasher := plumbing.NewHasher(formatcfg.SHA1, kind, 0)
	if r.w.sha256 {
		hasher = plumbing.NewHasher(formatcfg.SHA256, kind, 0)
	}
	var whole bytes.Buffer
	if err := r.inflate(&whole, &objs[base]); err != nil {
		return err
	}
	stack := []level{{whole.Bytes(), objs[base].first}}
	for len(stack) > 0 {
		if err := r.w.store.ctx.Err(); err != nil {
			return err
		}
		if len(stack) > maxChain {
			return fmt.Errorf("%w: the chain of deltas is too long", packfile.ErrMalformedPackfile)
		}
		top := &stack[len(stack)-1]
		i, data := top.next, top.data
		if top.next = objs[i].next; top.next < 0 {
			*top = level{}
			stack = stack[:len(stack)-1]
		}
		o := &objs[i]
		r.delta.Reset()
		if err := r.inflate(&r.delta, o); err != nil {
			return err
		}
		out, err := packfile.PatchDelta(data, r.delta.Bytes())
		if err != nil {
			return err
		}
		hasher.Reset(kind, int64(len(out)))
		if _, err := hasher.Write(out); err != nil {
			return err
		}
		o.hash = hasher.Sum()
		r.w.adopt(i)
		if o.first >= 0 {
			stack = append(stack, level{out, o.first})
		}
	}
	return nil
}

// Close writes the index and gives the pack its name, or removes the file
// when no whole pack is there.
func (w *packWriter) Close() error {
	err := w.save()
	if cerr := w.f.Close(); err == nil {
		err = cerr
	}
	name := w.f.Name()
	if err == nil && w.whole {
		if err = w.place(name, ".pack"); err == nil {
			// the index comes last, because a reader looks for it first
			if err = w.index(); err == nil {
				return w.store.Reindex()
			}
		}
		return err
	}
	if rerr := w.files.Remove(name); err == nil && !errors.Is(rerr, fs.ErrNotExist) {
		err = rerr
	}
	return err
}

// save cuts off what the server sent after the pack.
func (w *packWriter) save() error {
	if !w.whole {
		return nil
	}
	end, err := w.f.Seek(0, io.SeekEnd)
	if err != nil || end == w.size {
		return err
	}
	return w.f.Truncate(w.size)
}

// index writes the two indexes of the pack.
func (w *packWriter) index() error {
	x := new(idxfile.Writer)
	if err := x.OnHeader(uint32(len(w.objs))); err != nil {
		return err
	}
	for i := range w.objs {
		x.Add(w.objs[i].hash, uint64(w.objs[i].at), w.objs[i].crc)
	}
	w.objs = nil
	if err := x.OnFooter(w.sum); err != nil {
		return err
	}
	idx, err := x.Index()
	if err != nil {
		return err
	}
	for _, f := range []struct {
		end    string
		encode func(w io.Writer, h hash.Hash, idx *idxfile.MemoryIndex) error
	}{{".rev", revfile.Encode}, {".idx", idxfile.Encode}} {
		h := sha1.New()
		if w.sha256 {
			h = sha256.New()
		}
		file, err := w.files.TempFile(packDir, "tmp_idx_")
		if err != nil {
			return err
		}
		b := bufio.NewWriterSize(file, 64<<10)
		err = f.encode(b, h, idx)
		if err == nil {
			err = b.Flush()
		}
		if cerr := file.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = w.place(file.Name(), f.end)
		}
		if err != nil {
			return errors.Join(err, w.files.Remove(file.Name()))
		}
	}
	return nil
}

// place gives the file temp the name of the pack with the end end. A file
// that has the name already holds the same objects, and stays.
func (w *packWriter) place(temp, end string) error {
	name := packDir + "/pack-" + w.sum.String() + end
	if _, err := w.files.Lstat(name); err == nil {
		return w.files.Remove(temp)
	}
	if err := w.files.Rename(temp, name); err != nil {
		return err
	}
	if c, ok := w.files.(billy.Chmod); ok {
		return c.Chmod(name, 0o444)
	}
	return nil
}
