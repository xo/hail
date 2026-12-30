package split

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path"

	"github.com/xo/hail/vfs"
)

// spoolMemory is the most of a stream that split -n holds in memory to
// learn its size. The rest goes to a temporary file, as in GNU split.
const spoolMemory = 8 << 20

// run splits the input name, and returns the status.
func (s *splitter) run(ctx context.Context, name string) int {
	in, err := s.openInput(name)
	if err != nil {
		return 1
	}
	if in.close != nil {
		defer in.close()
	}
	s.info = in.info
	if in.info != nil && in.info.IsDir() {
		if s.o.mode == byChunks || s.o.mode == byLineChunks {
			s.inv.Errorf("%s: cannot determine file size: %s", s.inv.QuoteFile(name), "Is a directory")
		} else {
			s.inv.Error(isDir(name))
		}
		return 1
	}
	switch s.o.mode {
	case byBytes:
		err = s.bytes(ctx, in.r)
	case byLines:
		err = s.lines(ctx, in.r)
	case byLineBytes:
		err = s.lineBytes(ctx, in.r)
	case byRoundRobin:
		err = s.roundRobin(ctx, in.r)
	default:
		var r io.Reader
		var size int64
		var done func()
		r, size, done, err = s.sized(in)
		if err == nil {
			defer done()
			if s.o.mode == byChunks {
				err = s.chunks(ctx, r, size)
			} else {
				err = s.lineChunks(ctx, r, size)
			}
		}
	}
	var re *readError
	switch {
	case errors.As(err, &re):
		s.inv.Error(&fs.PathError{Op: "read", Path: name, Err: re.err})
		return 1
	case err != nil:
		return 1
	}
	return 0
}

// read reads from r into buf, and wraps a read error with the name of the
// input.
func (s *splitter) read(r io.Reader, buf []byte) (int, error) {
	n, err := r.Read(buf)
	if err != nil && err != io.EOF {
		err = &readError{err: err}
	}
	return n, err
}

// bytes writes s.o.size bytes to each file.
func (s *splitter) bytes(ctx context.Context, r io.Reader) error {
	buf := make([]byte, 64*1024)
	var cur *output
	var left uint64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := s.read(r, buf)
		p := buf[:n]
		for len(p) > 0 {
			if cur == nil {
				var oerr error
				if cur, oerr = s.create(ctx); oerr != nil {
					return oerr
				}
				left = s.o.size
			}
			k := uint64(len(p))
			if k > left {
				k = left
			}
			if werr := s.write(cur, p[:k]); werr != nil {
				return werr
			}
			p, left = p[k:], left-k
			if left == 0 {
				if ferr := s.finish(cur); ferr != nil {
					return ferr
				}
				cur = nil
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if cur != nil {
		return s.finish(cur)
	}
	return nil
}

// records calls f with each piece of each record of r, and with true when
// the piece ends the record. A long record comes in more than one piece.
func (s *splitter) records(ctx context.Context, r io.Reader, f func(p []byte, end bool) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := br.ReadSlice(s.o.sep)
		end := err == nil
		if len(p) > 0 {
			if ferr := f(p, end || err == io.EOF); ferr != nil {
				return ferr
			}
		}
		switch {
		case err == nil, errors.Is(err, bufio.ErrBufferFull):
		case err == io.EOF:
			return nil
		default:
			return &readError{err: err}
		}
	}
}

// lines writes s.o.size records to each file.
func (s *splitter) lines(ctx context.Context, r io.Reader) error {
	var cur *output
	var count uint64
	err := s.records(ctx, r, func(p []byte, end bool) error {
		if cur == nil {
			var err error
			if cur, err = s.create(ctx); err != nil {
				return err
			}
			count = 0
		}
		if err := s.write(cur, p); err != nil {
			return err
		}
		if end && p[len(p)-1] == s.o.sep {
			count++
			if count == s.o.size {
				err := s.finish(cur)
				cur = nil
				return err
			}
		}
		return nil
	})
	if err == nil && cur != nil {
		err = s.finish(cur)
	}
	return err
}

// lineBytes writes whole records to each file, up to s.o.size bytes. A
// record longer than that is cut into pieces of that size.
func (s *splitter) lineBytes(ctx context.Context, r io.Reader) error {
	var cur *output
	var used uint64
	var pending []byte
	size := s.o.size
	err := s.records(ctx, r, func(p []byte, end bool) error {
		pending = append(pending, p...)
		for {
			if uint64(len(pending)) <= size-used {
				if !end {
					return nil
				}
				if cur == nil {
					var err error
					if cur, err = s.create(ctx); err != nil {
						return err
					}
				}
				if err := s.write(cur, pending); err != nil {
					return err
				}
				used += uint64(len(pending))
				pending = pending[:0]
				return nil
			}
			if cur != nil {
				err := s.finish(cur)
				cur, used = nil, 0
				if err != nil {
					return err
				}
				continue
			}
			// The record does not fit in an empty file: write a whole
			// file of it.
			o, err := s.create(ctx)
			if err != nil {
				return err
			}
			if err := s.write(o, pending[:size]); err != nil {
				return err
			}
			if err := s.finish(o); err != nil {
				return err
			}
			pending = append(pending[:0], pending[size:]...)
		}
	})
	if err == nil && cur != nil {
		err = s.finish(cur)
	}
	return err
}

// bounds returns where the chunk k, from 0, starts in an input of size
// bytes cut into n chunks: the first size%n chunks have one byte more.
func bounds(size, n, k uint64) uint64 {
	q, r := size/n, size%n
	return k*q + min(k, r)
}

// chunks cuts the input r of size bytes into s.o.size chunks of bytes.
func (s *splitter) chunks(ctx context.Context, r io.Reader, size int64) error {
	n, total := s.o.size, uint64(size)
	if s.o.chunk != 0 {
		start, end := bounds(total, n, s.o.chunk-1), bounds(total, n, s.o.chunk)
		if err := skip(r, int64(start)); err != nil {
			return err
		}
		return s.copyN(ctx, nil, r, int64(end-start))
	}
	for k := uint64(0); k < n; k++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		length := bounds(total, n, k+1) - bounds(total, n, k)
		if length == 0 && s.o.elide {
			if bounds(total, n, k) >= total {
				break
			}
			continue
		}
		o, err := s.create(ctx)
		if err != nil {
			return err
		}
		if err := s.copyN(ctx, o, r, int64(length)); err != nil {
			return err
		}
		if err := s.finish(o); err != nil {
			return err
		}
	}
	return nil
}

// copyN copies n bytes of r to the output o, or to the standard output
// when o is nil. It stops early at the end of r.
func (s *splitter) copyN(ctx context.Context, o *output, r io.Reader, n int64) error {
	buf := make([]byte, 64*1024)
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		k := min(int64(len(buf)), n)
		m, err := s.read(r, buf[:k])
		if m > 0 {
			if o == nil {
				if _, werr := s.out.Write(buf[:m]); werr != nil {
					res := s.inv.WriteError(werr)
					s.result = &res
					return errReported
				}
			} else if werr := s.write(o, buf[:m]); werr != nil {
				return werr
			}
		}
		n -= int64(m)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// skip reads past n bytes of r, or seeks past them.
func skip(r io.Reader, n int64) error {
	if n <= 0 {
		return nil
	}
	if sk, ok := r.(io.Seeker); ok {
		if _, err := sk.Seek(n, io.SeekCurrent); err == nil {
			return nil
		}
	}
	if _, err := io.CopyN(io.Discard, r, n); err != nil && err != io.EOF {
		return &readError{err: err}
	}
	return nil
}

// lineChunks cuts the input r of size bytes into s.o.size chunks of whole
// records. A record belongs to the chunk where it starts.
func (s *splitter) lineChunks(ctx context.Context, r io.Reader, size int64) error {
	n, total := s.o.size, uint64(size)
	want := s.o.chunk
	var cur *output
	var k uint64 // the chunk of the next record, from 0
	opened := false
	var off uint64
	atStart := true
	stop := errors.New("stop")
	// enter moves to the chunk of the record at off.
	enter := func() error {
		for k+1 < n && off >= bounds(total, n, k+1) {
			if want == 0 && !opened && !s.o.elide {
				o, err := s.create(ctx)
				if err != nil {
					return err
				}
				cur = o
			}
			if cur != nil {
				if err := s.finish(cur); err != nil {
					return err
				}
				cur = nil
			}
			k++
			opened = false
		}
		return nil
	}
	err := s.records(ctx, r, func(p []byte, end bool) error {
		if atStart {
			if err := enter(); err != nil {
				return err
			}
		}
		atStart = end
		off += uint64(len(p))
		switch {
		case want != 0 && k+1 < want:
			return nil
		case want != 0 && k+1 > want:
			return stop
		case want != 0:
			if _, err := s.out.Write(p); err != nil {
				res := s.inv.WriteError(err)
				s.result = &res
				return errReported
			}
			return nil
		}
		if !opened {
			o, err := s.create(ctx)
			if err != nil {
				return err
			}
			cur, opened = o, true
		}
		return s.write(cur, p)
	})
	if err == stop || want != 0 {
		if err == stop {
			err = nil
		}
		return err
	}
	if err != nil {
		return err
	}
	if cur != nil {
		if err := s.finish(cur); err != nil {
			return err
		}
	}
	if s.o.elide {
		return nil
	}
	// Make the files of the chunks that got no record.
	if opened {
		k++
	}
	for ; k < n; k++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		o, err := s.create(ctx)
		if err != nil {
			return err
		}
		if err := s.finish(o); err != nil {
			return err
		}
	}
	return nil
}

// roundRobin deals the records of r to s.o.size files in turn.
func (s *splitter) roundRobin(ctx context.Context, r io.Reader) error {
	n, want := s.o.size, s.o.chunk
	var outs []*output
	if want == 0 && !s.o.elide {
		for k := uint64(0); k < n; k++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			o, err := s.create(ctx)
			if err != nil {
				return err
			}
			outs = append(outs, o)
		}
	}
	var k uint64
	err := s.records(ctx, r, func(p []byte, end bool) error {
		i := k
		if end {
			k = (k + 1) % n
		}
		if want != 0 {
			if i+1 != want {
				return nil
			}
			if _, err := s.out.Write(p); err != nil {
				res := s.inv.WriteError(err)
				s.result = &res
				return errReported
			}
			if s.o.unbuffered {
				if err := s.out.Flush(); err != nil {
					res := s.inv.WriteError(err)
					s.result = &res
					return errReported
				}
			}
			return nil
		}
		if i == uint64(len(outs)) {
			o, err := s.create(ctx)
			if err != nil {
				return err
			}
			outs = append(outs, o)
		}
		return s.write(outs[i], p)
	})
	if err != nil {
		return err
	}
	for _, o := range outs {
		if err := s.finish(o); err != nil {
			return err
		}
	}
	return nil
}

// sized returns a reader of the input in from where it stands, with its
// size. A stream goes to memory, and to a temporary file past
// spoolMemory bytes, so that split learns its size. done removes the
// temporary file.
func (s *splitter) sized(in *input) (io.Reader, int64, func(), error) {
	if in.info != nil && in.info.Mode().IsRegular() {
		if sk, ok := in.r.(io.Seeker); ok {
			if off, err := sk.Seek(0, io.SeekCurrent); err == nil {
				return in.r, max(in.info.Size()-off, 0), func() {}, nil
			}
		}
	}
	var buf bytes.Buffer
	n, err := io.CopyN(&buf, in.r, spoolMemory)
	switch {
	case err == io.EOF || err == nil && n < spoolMemory:
		return bytes.NewReader(buf.Bytes()), int64(buf.Len()), func() {}, nil
	case err != nil:
		return nil, 0, nil, &readError{err: err}
	}
	dir := s.inv.Env.Get("TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	name := path.Join(dir, "split"+hex.EncodeToString(rnd[:]))
	f, taken, err := s.inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		s.inv.Error(err)
		return nil, 0, nil, errReported
	}
	fsys, rel, _ := s.inv.Resolve(name)
	done := func() {
		_ = f.Close()
		_ = vfs.Remove(fsys, rel)
		taken()
	}
	size, err := io.Copy(f, io.MultiReader(&buf, in.r))
	if err == nil {
		sk, ok := f.(io.Seeker)
		if !ok {
			err = errors.ErrUnsupported
		} else {
			_, err = sk.Seek(0, io.SeekStart)
		}
	}
	if err != nil {
		done()
		s.inv.Error(err)
		return nil, 0, nil, errReported
	}
	return f, size, done, nil
}
