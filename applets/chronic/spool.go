package chronic

import (
	"io"
	"sync"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/vfs"
)

// spoolMemory is the most bytes of one stream that chronic holds in memory.
// The rest goes to a temporary file.
const spoolMemory = 4 << 20

// spool keeps one stream of the program until chronic knows whether to show
// it.
type spool struct {
	inv *applet.Invocation
	// out is where the stream goes in the end.
	out io.Writer
	// limit is the most bytes in memory.
	limit int

	mu   sync.Mutex
	mem  []byte
	file vfs.File
	// name is the name of the file, or "" when the file has none left.
	name string
	// size is the number of bytes of the stream, and stored those that the
	// file holds.
	size, stored int64
	// open is true when no file can hold the stream. What came is then on
	// out, and the rest goes there at once, so that nothing is lost.
	open bool
}

// newSpool returns the spool of a stream that goes to out.
func newSpool(inv *applet.Invocation, out io.Writer) *spool {
	return &spool{inv: inv, out: out, limit: spoolMemory}
}

// Write satisfies [io.Writer].
func (s *spool) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size += int64(len(p))
	if s.open {
		return s.out.Write(p)
	}
	if s.file == nil {
		if len(s.mem)+len(p) <= s.limit {
			s.mem = append(s.mem, p...)
			return len(p), nil
		}
		name, f, done, err := moreutils.TempFile(s.inv, "chronic", "")
		if err != nil {
			return s.giveUp(err, s.mem, p)
		}
		s.file, s.name = f, name
		// Unix keeps the file without its name, so that nothing stays when
		// a signal ends chronic. Windows removes it at the end.
		if moreutils.Remove(s.inv, name) == nil {
			done()
			s.name = ""
		}
		mem := s.mem
		s.mem = nil
		if err := s.store(mem); err != nil {
			return s.giveUp(err, mem, p)
		}
	}
	if err := s.store(p); err != nil {
		return s.giveUp(err, p)
	}
	return len(p), nil
}

// store adds p to the file. After an error, stored still counts only the
// bytes of the writes before it.
func (s *spool) store(p []byte) error {
	n, err := s.file.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err == nil {
		s.stored += int64(n)
	}
	return err
}

// giveUp shows the stream from now on, because of the error err of the
// temporary file. It writes what the file holds, and then parts. The last
// part is the one that the caller of Write gave.
func (s *spool) giveUp(err error, parts ...[]byte) (int, error) {
	s.inv.Errorf("cannot keep the output, so it follows: %s", applet.ErrorText(err))
	s.open, s.mem = true, nil
	if err := s.copyFile(); err != nil {
		return 0, err
	}
	for _, p := range parts {
		if _, err := s.out.Write(p); err != nil {
			return 0, err
		}
	}
	return len(parts[len(parts)-1]), nil
}

// copyFile writes the bytes that the file holds to out.
func (s *spool) copyFile() error {
	if s.file == nil || s.stored == 0 {
		return nil
	}
	sk, ok := s.file.(io.Seeker)
	if !ok {
		return io.ErrNoProgress
	}
	if _, err := sk.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := io.Copy(s.out, io.LimitReader(s.file, s.stored))
	return err
}

// show writes the stream to out, unless it is there already.
func (s *spool) show() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open {
		return nil
	}
	if s.file != nil {
		return s.copyFile()
	}
	if len(s.mem) == 0 {
		return nil
	}
	_, err := s.out.Write(s.mem)
	return err
}

// close removes the file.
func (s *spool) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return
	}
	_ = s.file.Close()
	if s.name != "" {
		_ = moreutils.Remove(s.inv, s.name)
	}
}
