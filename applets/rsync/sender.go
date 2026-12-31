package rsync

import (
	"io/fs"
	"strings"

	"github.com/xo/hail/vfs"
)

// This file holds the sender: it answers what the generator of the other side
// asks for.

// send sends the lists of the sources args, and then the data.
func (s *session) send(args []string) {
	c := s.conn
	c.idle = c.flush
	w := newWalker(s)
	s.walk = w
	defer w.close()
	s.success = s.removeSource
	w.start(args)
	c.flush()
	if s.server && s.stats.files.total() == 0 && len(s.lists.all[0].files) == 0 {
		// A sender without files says nothing more.
		return
	}
	out := s.tokenWriter()
	turns := 0
	for {
		w.ahead()
		ndx := c.readNdx()
		if ndx == ndxDone {
			turns++
			count := 1
			if s.steps {
				count = s.lists.gone + len(s.lists.all)
				if f := s.lists.drop(); f != nil {
					w.waiting -= len(f.files)
				} else if !s.lists.eof {
					failf(exitProtocol, "the receiver ended too early")
				}
			}
			if s.lists.eof && turns == count+s.turns() {
				break
			}
			c.writeNdx(ndxDone)
			continue
		}
		if ndx == ndxDelStats {
			s.readDeleted()
			continue
		}
		if ndx < 0 {
			failf(exitStream, "Invalid file index: %d", ndx)
		}
		s.answer(ndx, out)
	}
	if n := s.ioError.Load(); n != 0 && s.steps {
		c.post(msgIOError, []byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)})
	}
	s.prog.finish()
	if s.o.verbose > 1 {
		st := &s.stats
		s.info("total: matches=%d  hash_hits=%d  false_alarms=%d data=%d", st.matches, st.hashHits, st.falseAlarms, st.literal)
	}
	c.writeNdx(ndxDone)
	if s.server {
		c.writeVarlong(c.nread.Load(), 3)
		c.writeVarlong(c.nwritten.Load(), 3)
		c.writeVarlong(s.stats.totalSize, 3)
		if s.version >= versionItems {
			c.writeVarlong(s.stats.listBuild, 3)
			c.writeVarlong(s.stats.listSend, 3)
		}
	}
	c.flush()
	for {
		ndx := c.readNdx()
		if ndx == ndxDelStats {
			s.readDeleted()
			continue
		}
		if ndx != ndxDone {
			failf(exitStream, "Invalid packet at end of run (%d)", ndx)
		}
		break
	}
	if s.version >= 31 {
		c.writeNdx(ndxDone)
		c.flush()
		if ndx := c.readNdx(); ndx != ndxDone {
			failf(exitStream, "Invalid packet at end of run (%d)", ndx)
		}
	}
}

// writeDeleted writes the numbers of the deleted files.
func (s *session) writeDeleted() {
	c, k := s.conn, &s.stats.deleted
	c.writeNdx(ndxDelStats)
	for _, n := range []int64{k.reg, k.dir, k.link, k.dev, k.special} {
		c.writeVarint(int32(n))
	}
}

// readDeleted reads the numbers of the files that the receiver deleted.
func (s *session) readDeleted() {
	c := s.conn
	k := &s.stats.deleted
	for _, n := range []*int64{&k.reg, &k.dir, &k.link, &k.dev, &k.special} {
		*n = int64(c.readVarint())
	}
	if s.server {
		// The process of the receiver that prints them gets them from here.
		s.writeDeleted()
	}
}

// answer reads the rest of the item ndx, and answers it.
func (s *session) answer(ndx int32, out tokenWriter) {
	c := s.conn
	_, e := s.lists.find(ndx)
	if e == nil {
		failf(exitProtocol, "File-list index %d is not in the lists", ndx)
	}
	item := itemTransfer
	if s.version >= versionItems {
		item = c.readShort()
	}
	basis := 0
	if item&itemBasis != 0 {
		basis = int(c.readByte())
	}
	name := ""
	if item&itemName != 0 {
		name = c.readVstring(maxPath)
	}
	var attrs []int32
	asks := item&itemXattr != 0 && !s.o.dryRun && s.asksXattrs(item)
	if asks {
		attrs = s.readRequest(e)
	}
	echo := func() {
		c.writeNdx(ndx)
		if s.version >= versionItems {
			c.writeShort(item)
		}
		if item&itemBasis != 0 {
			c.writeByte(byte(basis))
		}
		if item&itemName != 0 {
			c.writeVstring(name)
		}
		if asks {
			s.writeValues(e, attrs)
		}
	}
	s.countItem(e, item)
	if item&itemTransfer == 0 {
		echo()
		s.item(e, item, name, nil, true)
		return
	}
	if !e.isFile() || e.src == nil {
		failf(exitProtocol, "received request to transfer non-regular file: %d", ndx)
	}
	if s.o.dryRun {
		echo()
		s.stats.transferred++
		s.stats.sentSize += e.size
		s.checking.Store(s.lists.place(ndx))
		s.item(e, item, name, nil, false)
		s.item(e, item, name, nil, true)
		return
	}
	h := readSumHead(c)
	appending := s.o.appendMode > 0 && !e.sent && h.count > 0
	if !appending {
		h.read(c, s.transferSum.size)
	}
	f, err := e.src.openFile(e)
	var st *stat
	if err == nil {
		var fi fs.FileInfo
		if fi, err = f.Stat(); err == nil {
			if st = statOf(fi); !st.isFile() {
				err = &fs.PathError{Op: "open", Path: e.path(), Err: fs.ErrInvalid}
			}
		}
		if err != nil {
			_ = f.Close()
		}
	}
	if err != nil {
		if notExist(err) {
			s.addIOError(ioVanished)
			s.fileError(exitVanished, nil, "file has vanished: %s", s.quote(e))
		} else {
			s.addIOError(ioGeneral)
			s.fileError(exitPartial, err, "send_files failed to open %s", s.quote(e))
		}
		s.noSend(ndx)
		return
	}
	defer f.Close()
	s.item(e, item, name, nil, false)
	before := c.given()
	echo()
	h.writeHead(c)
	m := &moved{sums: 16 + int64(h.count)*int64(4+h.strong)}
	s.checking.Store(s.lists.place(ndx))
	s.sendFile(e, f, st.size, h, appending, out, m)
	e.sent = true
	m.bytes = c.given() - before
	s.item(e, item, name, m, true)
}

// noSend tells the receiver that the file ndx does not come. The message goes
// out after the data before it. Before version 29, the end of the turn tells
// it.
func (s *session) noSend(ndx int32) {
	if s.version < versionItems {
		return
	}
	s.conn.flush()
	s.conn.post(msgNoSend, []byte{byte(ndx), byte(ndx >> 8), byte(ndx >> 16), byte(ndx >> 24)})
	s.conn.flush()
}

// sendFile sends the data of the open file f of size bytes.
func (s *session) sendFile(e *entry, f vfs.File, size int64, h *blockSums, appending bool, out tokenWriter, m *moved) {
	c := s.conn
	sum := s.newSum()
	w := newWindow(f, sum, size, h.block)
	w.after = func(n int64) { s.prog.at(n, size) }
	var st matchStats
	switch {
	case size == 0:
	case appending:
		s.sendRest(f, w, h.size, size, out, &st)
	case h.count > 0:
		h.index()
		w.search(h, size, s.blockSum(), s.o.inplace, out, &st)
	default:
		w.sendWhole(out, func() {})
		st.literal = size
	}
	out.end()
	total := sum.Sum(nil)
	if w.failed != nil {
		s.addIOError(ioGeneral)
		s.fileError(exitPartial, w.failed, "read errors mapping %s", s.quote(e))
		// The other side must not take the file for whole.
		for i := range total {
			total[i] = ^total[i]
		}
	}
	m.sum = total
	c.write(total)
	s.stats.transferred++
	s.stats.sentSize += e.size
	s.stats.literal += st.literal
	s.stats.matched += st.matched
	s.stats.matches += st.matches
	s.stats.hashHits += st.hits
	s.stats.falseAlarms += st.falseAlarms
	s.prog.end(size)
}

// sendRest sends the data after the first from bytes, for --append.
func (s *session) sendRest(f vfs.File, w *window, from, size int64, out tokenWriter, st *matchStats) {
	from = min(from, size)
	if s.o.appendMode > 1 {
		for w.off+int64(len(w.buf)) < from {
			at := w.off + int64(len(w.buf))
			keep := w.left
			w.left = min(w.left, from-at)
			n := w.left
			w.load(at)
			w.left = keep - min(n, int64(len(w.buf)))
		}
	} else if k, ok := f.(interface {
		Seek(offset int64, whence int) (int64, error)
	}); ok {
		if _, err := k.Seek(from, 0); err != nil {
			w.failed = err
		}
		w.off, w.left = from, size-from
	}
	st.matched = from
	st.literal = size - from
	w.sendWhole(out, func() {})
}

// removeSource removes the file ndx after the receiver has it, for
// --remove-source-files.
func (s *session) removeSource(ndx int32) {
	_, e := s.lists.find(ndx)
	if e == nil || e.src == nil || !s.o.removeSource || s.o.dryRun || e.isDir() {
		return
	}
	st, err := e.src.stat(e)
	name := e.src.shown(e)
	switch {
	case err != nil:
		if !notExist(err) {
			s.fileError(exitPartial, err, "sender failed to re-lstat %s", s.quoted(s.inv.Abs(name)))
		}
		return
	case e.isFile() && (st.size != e.size || st.mtime != e.mtime):
		s.fileError(exitPartial, nil, "ERROR: Skipping sender remove for changed file: %s", s.show(e.path()))
		return
	}
	t, err := e.src.open()
	if err == nil {
		var d vfs.TreeDir
		var base string
		if d, base, err = t.at(e.path()); err == nil {
			err = d.Remove(base, false)
		}
	}
	if err != nil {
		s.fileError(exitPartial, err, "sender failed to remove %s", s.quoted(s.inv.Abs(name)))
		return
	}
	if s.o.level(infoRemove) > 0 {
		s.info("sender removed %s", s.show(strings.TrimPrefix(e.path(), "./")))
	}
}
