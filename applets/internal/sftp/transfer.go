package sftp

import (
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

// minRead is the least size that a read falls to after a short reply.
const minRead = 512

// CopyFlags say how a copy works.
type CopyFlags struct {
	// Preserve keeps the mode and the times.
	Preserve bool
	// Resume continues a copy that ended early.
	Resume bool
	// Fsync writes each file to the storage.
	Fsync bool
	// InPlace writes over a file before it cuts it, as scp does.
	InPlace bool
	// FollowLinks copies the file that a link in a directory names.
	FollowLinks bool
	// Announce prints the name of each directory.
	Announce bool
}

// xfer is a read or a write on the way.
type xfer struct {
	id  uint32
	off uint64
	n   uint32
}

// take removes the request id from list.
func take(list *[]xfer, id uint32) (xfer, bool) {
	i := slices.IndexFunc(*list, func(x xfer) bool { return x.id == id })
	if i < 0 {
		return xfer{}, false
	}
	x := (*list)[i]
	*list = slices.Delete(*list, i, i+1)
	return x, true
}

// ack follows the end of the bytes that arrived, so that a copy that ends
// early can be cut where the first gap starts.
type ack struct {
	// contiguous is the end of the bytes with no gap before them, and
	// highest the end of the last byte.
	contiguous, highest uint64
	reordered           bool
}

// add counts the n bytes at off.
func (a *ack) add(off, n uint64) {
	a.highest = max(a.highest, off+n)
	if a.reordered {
		return
	}
	if off <= a.contiguous {
		a.contiguous = a.highest
	} else {
		a.reordered = true
	}
}

// reader reads a file of the server with many requests on the way.
type reader struct {
	c      *Client
	handle string
	size   uint64
	buf    uint32
	off    uint64
	list   []xfer
	// max is the number of requests that can be on the way, and 0 after
	// the end of the file.
	max  int
	zero bool
	// status is the status of a read that failed.
	status Status
}

// newReader returns a reader of the file of the handle h, which has size
// bytes, from the offset off.
func (c *Client) newReader(h string, size, off uint64, buf uint32) *reader {
	return &reader{c: c, handle: h, size: size, off: off, buf: buf, max: 1}
}

// ask sends one read.
func (d *reader) ask(off uint64, n uint32) error {
	id, p := d.c.request(typeRead, 16+len(d.handle))
	p.str(d.handle)
	p.u64(off)
	p.u32(n)
	d.list = append(d.list, xfer{id: id, off: off, n: n})
	return d.c.send(p)
}

// stop asks for nothing more. The replies on the way still arrive.
func (d *reader) stop() { d.max = 0 }

// next returns the next bytes and their offset. The bytes are nil, with no
// error, at the end.
func (d *reader) next() (data []byte, off uint64, err error) {
	for len(d.list) > 0 || d.max > 0 {
		for len(d.list) < d.max {
			if err := d.ask(d.off, d.buf); err != nil {
				return nil, 0, err
			}
			d.off += uint64(d.buf)
		}
		r, err := d.c.receive()
		if err != nil {
			return nil, 0, err
		}
		typ, id, err := d.c.head(r)
		if err != nil {
			return nil, 0, err
		}
		x, ok := take(&d.list, id)
		if !ok {
			return nil, 0, d.c.die("Unexpected reply %d", id)
		}
		switch typ {
		case typeStatus:
			st := Status(r.u32())
			if err := d.c.parsed(r); err != nil {
				return nil, 0, err
			}
			if st != StatusEOF {
				d.status = st
				if st == StatusOK {
					d.status = StatusFailure
				}
			}
			d.max = 0
			continue
		case typeData:
		default:
			return nil, 0, d.c.die("Expected SSH2_FXP_DATA(%d) packet, got %d", typeData, typ)
		}
		data := r.bytes()
		if err := d.c.parsed(r); err != nil {
			return nil, 0, err
		}
		n := uint32(len(data))
		switch {
		case n > x.n:
			return nil, 0, d.c.die("Received more data than asked for %d > %d", n, x.n)
		case n == 0 && d.zero:
			return nil, 0, d.c.die("sftp_download: server sent zero data length")
		case n == 0:
			d.zero = true
		}
		if n < x.n {
			// ask again for the bytes that are missing
			if err := d.ask(x.off+uint64(n), x.n-n); err != nil {
				return nil, 0, err
			}
			if n < d.buf {
				d.buf = max(minRead, n)
			}
		}
		if d.max > 0 {
			switch {
			case d.size > 0 && d.off > d.size:
				// one request at a time after the end that the server
				// gave
				d.max = 1
			case d.max < int(d.c.Requests):
				d.max++
			}
		}
		if n > 0 {
			return data, x.off, nil
		}
	}
	return nil, 0, nil
}

// base returns the last element of the path p, for the meter.
func base(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}

// Download copies the file remote of the server to the local file local.
// a holds the attributes of remote, or is nil.
func (c *Client) Download(remote, local string, a *Attr, o CopyFlags) error {
	c.Log.Printf(LevelDebug2, "sftp_download: download remote \"%s\" to local \"%s\"", remote, local)
	if a == nil {
		got, err := c.Stat(remote, false)
		if err != nil {
			return err
		}
		a = &got
	}
	perm, size := uint32(0o666), uint64(0)
	if a.Flags&AttrPerm != 0 {
		// the owner does not stay, so set-user-ID does not either
		perm = a.Perm & 0o777
		if !a.IsRegular() {
			return c.fail("download %s: not a regular file", remote)
		}
	}
	if a.Flags&AttrSize != 0 {
		size = a.Size
	}
	h, err := c.open(remote, "remote", openRead, Attr{})
	if err != nil {
		return err
	}
	flag := vfs.O_WRONLY | vfs.O_CREATE
	if !o.Resume && !o.InPlace {
		flag |= vfs.O_TRUNC
	}
	file, err := c.Files.OpenFile(local, flag, mode.ToFileMode(perm|0o200))
	if err != nil {
		err = c.fail("open local \"%s\": %s", local, applet.ErrorText(err))
		_ = c.close(h)
		return err
	}
	var at uint64
	if o.Resume {
		fi, err := file.Stat()
		if err != nil {
			err = c.fail("stat local \"%s\": %s", local, applet.ErrorText(err))
		} else if at = uint64(max(fi.Size(), 0)); at > size {
			err = c.fail("Unable to resume download of \"%s\": local file is larger than remote", local)
		}
		if err != nil {
			_ = c.close(h)
			_ = file.Close()
			return err
		}
	}
	err = c.downloadTo(file, h, remote, local, size, at, o)
	if c.fatal != nil {
		_ = file.Close()
		return err
	}
	if err != nil {
		_ = c.close(h)
		_ = file.Close()
		return err
	}
	err = c.close(h)
	if o.Preserve {
		if err := c.Files.ChmodFile(file, local, perm); err != nil {
			_ = c.fail("local chmod \"%s\": %s", local, applet.ErrorText(err))
		}
	}
	if o.Fsync {
		if err := syncFile(file); err != nil {
			_ = c.fail("local sync \"%s\": %s", local, applet.ErrorText(err))
		}
	}
	if cerr := file.Close(); cerr != nil {
		err = c.fail("close local \"%s\": %s", local, applet.ErrorText(cerr))
	}
	if o.Preserve && a.Flags&AttrTimes != 0 {
		atime, mtime := a.times()
		if err := c.Files.Chtimes(local, atime, mtime, true); err != nil {
			_ = c.fail("local set times \"%s\": %s", local, applet.ErrorText(err))
		}
	}
	return err
}

// downloadTo copies the file of the handle h, from the offset at, into
// file.
func (c *Client) downloadTo(file vfs.File, h, remote, local string, size, at uint64, o CopyFlags) error {
	if size != 0 {
		c.Meter.Start(base(remote), int64(min(size, 1<<63-1)), int64(at))
	}
	d := c.newReader(h, size, at, c.download)
	got := ack{contiguous: at, highest: at}
	var werr error
	changed := false
	for {
		data, off, err := d.next()
		if err != nil {
			return err
		}
		if data == nil {
			break
		}
		changed = true
		if werr == nil {
			if werr = seek(file, off); werr == nil {
				_, werr = file.Write(data)
			}
		}
		if werr != nil {
			d.stop()
		} else {
			got.add(off, uint64(len(data)))
		}
		c.Meter.Add(len(data))
	}
	c.Meter.Stop()
	end, failed := got.highest, d.status != StatusOK || werr != nil
	if failed {
		end = got.contiguous
		if got.reordered && o.Resume {
			c.Log.Errorf("Unable to resume download of \"%s\": server reordered requests", local)
		}
	}
	if o.InPlace || failed {
		c.Log.Debugf("truncating at %d", end)
		if err := Truncate(file, end); err != nil {
			// a file that is not regular, such as /dev/null, has no size
			// to set, and OpenSSH says so too
			c.Log.Errorf("local ftruncate \"%s\": %s", local, applet.ErrorText(err))
		}
	}
	switch {
	case d.status != StatusOK:
		return c.fail("read remote \"%s\" : %s", remote, d.status)
	case werr != nil:
		return c.fail("write local \"%s\": %s", local, applet.ErrorText(werr))
	case o.Resume && !changed:
		c.Log.Printf(LevelInfo, "File \"%s\" was not modified", local)
	}
	return nil
}

// DownloadDir copies the directory remote of the server to the local
// directory local. a holds the attributes of remote, or is nil.
func (c *Client) DownloadDir(remote, local string, a *Attr, o CopyFlags) error {
	canon, err := c.Realpath(remote)
	if err != nil {
		return c.fail("download \"%s\": path canonicalization failed", remote)
	}
	return c.downloadDir(canon, local, 0, a, o)
}

func (c *Client) downloadDir(remote, local string, depth int, a *Attr, o CopyFlags) error {
	if depth >= maxDepth {
		return c.fail("Maximum directory depth exceeded: %d levels", depth)
	}
	if a == nil {
		got, err := c.Stat(remote, true)
		if err != nil {
			return c.fail("stat remote \"%s\" directory failed", remote)
		}
		a = &got
	}
	if !a.IsDir() {
		return c.fail("\"%s\" is not a directory", remote)
	}
	if o.Announce {
		c.Out.Printf("Retrieving %s\n", remote)
	}
	// The directory can be written to while the copy runs.
	perm := a.Perm & 0o1777
	tmp := perm | 0o300
	if err := c.Files.Mkdir(local, mode.ToFileMode(tmp)); err != nil && !errors.Is(err, fs.ErrExist) {
		return c.fail("mkdir %s: %s", local, applet.ErrorText(err))
	}
	ents, err := c.ReadDir(remote)
	if err != nil {
		return c.fail("remote readdir \"%s\" failed", remote)
	}
	var failed error
	for i := range ents {
		if c.fatal != nil {
			return c.fatal
		}
		e := &ents[i]
		if e.Name == "." || e.Name == ".." {
			continue
		}
		from := Join(remote, e.Name)
		if !PlainName(e.Name) {
			failed = c.fail("Server sent suspect path \"%s\" during readdir of \"%s\"", e.Name, remote)
			continue
		}
		to := Join(local, e.Name)
		at := &e.Attr
		if at.IsLink() {
			if !o.FollowLinks {
				c.Log.Printf(LevelInfo, "download \"%s\": not a regular file", from)
				continue
			}
			got, err := c.Stat(from, true)
			if err != nil {
				c.Log.Printf(LevelInfo, "remote stat \"%s\" failed", from)
				failed = errDone
				continue
			}
			at = &got
		}
		switch {
		case at.IsDir():
			if err := c.downloadDir(from, to, depth+1, at, o); err != nil {
				failed = err
			}
		case at.IsRegular():
			if err := c.Download(from, to, at, o); err != nil {
				failed = c.fail("Download of file %s to %s failed", from, to)
			}
		default:
			c.Log.Printf(LevelInfo, "download \"%s\": not a regular file", from)
		}
	}
	if c.fatal != nil {
		return c.fatal
	}
	if o.Preserve && a.Flags&AttrTimes != 0 {
		atime, mtime := a.times()
		if err := c.Files.Chtimes(local, atime, mtime, true); err != nil {
			_ = c.fail("local set times on \"%s\": %s", local, applet.ErrorText(err))
		}
	}
	if perm != tmp {
		if err := c.Files.Chmod(local, perm); err != nil {
			_ = c.fail("local chmod directory \"%s\": %s", local, applet.ErrorText(err))
		}
	}
	return failed
}

// Upload copies the local file local to the file remote of the server.
func (c *Client) Upload(local, remote string, o CopyFlags) error {
	c.Log.Printf(LevelDebug2, "sftp_upload: upload local \"%s\" to remote \"%s\"", local, remote)
	file, err := c.Files.Open(local)
	if err != nil {
		return c.fail("open local \"%s\": %s", local, applet.ErrorText(err))
	}
	defer func() { _ = file.Close() }()
	fi, err := file.Stat()
	if err != nil {
		return c.fail("fstat local \"%s\": %s", local, applet.ErrorText(err))
	}
	if !fi.Mode().IsRegular() {
		return c.fail("local \"%s\" is not a regular file", local)
	}
	a := AttrOf(fi)
	a.Flags &^= AttrSize | AttrIDs
	a.Perm &= 0o777
	if !o.Preserve {
		a.Flags &^= AttrTimes
	}
	var at uint64
	flags := uint32(openWrite | openCreate)
	switch {
	case o.Resume:
		got, err := c.Stat(remote, false)
		if err != nil {
			return err
		}
		if got.Size >= uint64(fi.Size()) {
			return c.fail("resume \"%s\": destination file same size or larger", local)
		}
		at = got.Size
		if err := seek(file, at); err != nil {
			return c.fail("seek local \"%s\": %s", local, applet.ErrorText(err))
		}
		flags |= openAppend
	case !o.InPlace:
		flags |= openTrunc
	}
	h, err := c.open(remote, "dest", flags, a)
	if err != nil {
		return err
	}
	c.Meter.Start(base(local), fi.Size(), int64(at))
	got, st, err := c.uploadFrom(file, local, h, at)
	if err != nil {
		return err
	}
	c.Meter.Stop()
	end := got.highest
	var failed error
	if st != StatusOK {
		end = got.contiguous
		failed = c.fail("write remote \"%s\": %s", remote, st)
	}
	if o.InPlace || o.Resume && failed != nil {
		c.Log.Debugf("truncating at %d", end)
		_ = c.fsetstat(h, Attr{Flags: AttrSize, Size: end})
	}
	if o.Preserve {
		_ = c.fsetstat(h, a)
	}
	if o.Fsync {
		c.fsync(h)
	}
	if err := c.close(h); err != nil {
		failed = err
	}
	return failed
}

// fsetstat sets the attributes a of the file of the handle h.
func (c *Client) fsetstat(h string, a Attr) error {
	return c.setstat(typeFsetstat, h, a, "remote fsetstat")
}

// uploadFrom writes file, from the offset at, to the file of the handle h.
// It returns the status of the last write that failed.
func (c *Client) uploadFrom(file vfs.File, local, h string, at uint64) (ack, Status, error) {
	got := ack{contiguous: at, highest: at}
	st := StatusOK
	var list []xfer
	buf := make([]byte, c.upload)
	off := at
	for first := true; ; first = false {
		n := 0
		if st == StatusOK {
			var err error
			if n, err = file.Read(buf); n <= 0 && err != nil && err != io.EOF {
				return got, st, c.die("read local \"%s\": %s", local, applet.ErrorText(err))
			}
			n = max(n, 0)
		}
		if n > 0 {
			id, p := c.request(typeWrite, 32+len(h)+n)
			p.str(h)
			p.u64(off)
			p.bytes(buf[:n])
			if err := c.send(p); err != nil {
				return got, st, err
			}
			list = append(list, xfer{id: id, off: off, n: uint32(n)})
			off += uint64(n)
		} else if len(list) == 0 {
			return got, st, nil
		}
		// The first write waits for its reply, so that a full disk shows
		// before the rest goes out.
		if !first && n > 0 && len(list) <= int(c.Requests) {
			continue
		}
		r, err := c.receive()
		if err != nil {
			return got, st, err
		}
		typ, id, err := c.head(r)
		if err != nil {
			return got, st, err
		}
		if typ != typeStatus {
			return got, st, c.die("Expected SSH2_FXP_STATUS(%d) packet, got %d", typeStatus, typ)
		}
		s := Status(r.u32())
		if err := c.parsed(r); err != nil {
			return got, st, err
		}
		x, ok := take(&list, id)
		if !ok {
			return got, st, c.die("Can't find request for ID %d", id)
		}
		if s != StatusOK {
			st = s
			continue
		}
		got.add(x.off, uint64(x.n))
		c.Meter.Add(int(x.n))
	}
}

// UploadDir copies the local directory local to the directory remote of the
// server.
func (c *Client) UploadDir(local, remote string, o CopyFlags) error {
	canon, err := c.Realpath(remote)
	if err != nil {
		return c.fail("upload \"%s\": path canonicalization failed", remote)
	}
	return c.uploadDir(local, canon, 0, o)
}

// makeDir creates the directory p with the attributes a, and the write bit
// of the owner for the time of the copy. The protocol has no status for a
// directory that exists, so after an error it asks whether p is one.
func (c *Client) makeDir(p string, a Attr) (created bool, err error) {
	a.Perm |= 0o300
	if err := c.Mkdir(p, a, true); err == nil {
		return true, nil
	}
	got, err := c.Stat(p, false)
	if err != nil {
		return false, err
	}
	if !got.IsDir() {
		return false, c.fail("\"%s\" exists but is not a directory", p)
	}
	return false, nil
}

func (c *Client) uploadDir(local, remote string, depth int, o CopyFlags) error {
	if depth >= maxDepth {
		return c.fail("Maximum directory depth exceeded: %d levels", depth)
	}
	fi, err := c.Files.Stat(local)
	if err != nil {
		return c.fail("stat local \"%s\": %s", local, applet.ErrorText(err))
	}
	if !fi.IsDir() {
		return c.fail("\"%s\" is not a directory", local)
	}
	if o.Announce {
		c.Out.Printf("Entering %s\n", local)
	}
	a := AttrOf(fi)
	a.Flags &^= AttrSize | AttrIDs
	a.Perm &= 0o1777
	if !o.Preserve {
		a.Flags &^= AttrTimes
	}
	created, err := c.makeDir(remote, a)
	if err != nil {
		return err
	}
	fsys, name, err := c.Files.Resolve(local)
	var ents []fs.DirEntry
	if err == nil {
		ents, err = fs.ReadDir(fsys, name)
	}
	if err != nil {
		return c.fail("local opendir \"%s\": %s", local, applet.ErrorText(err))
	}
	var failed error
	for _, e := range ents {
		if c.fatal != nil {
			return c.fatal
		}
		name := e.Name()
		from, to := Join(local, name), Join(remote, name)
		fi, err := c.Files.Lstat(from)
		if err != nil {
			c.Log.Printf(LevelInfo, "local lstat \"%s\": %s", name, applet.ErrorText(err))
			failed = errDone
			continue
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if !o.FollowLinks {
				c.Log.Printf(LevelInfo, "%s: not a regular file", name)
				continue
			}
			if fi, err = c.Files.Stat(from); err != nil {
				c.Log.Printf(LevelInfo, "local stat \"%s\": %s", name, applet.ErrorText(err))
				failed = errDone
				continue
			}
		}
		switch {
		case fi.IsDir():
			if err := c.uploadDir(from, to, depth+1, o); err != nil {
				failed = err
			}
		case fi.Mode().IsRegular():
			if err := c.Upload(from, to, o); err != nil {
				failed = c.fail("upload \"%s\" to \"%s\" failed", from, to)
			}
		default:
			c.Log.Printf(LevelInfo, "%s: not a regular file", name)
		}
	}
	if created || o.Preserve {
		_ = c.Setstat(remote, a)
	}
	if c.fatal != nil {
		return c.fatal
	}
	return failed
}

// Crossload copies the file fromPath of the server of c to the file toPath
// of the server of to. a holds the attributes of fromPath, or is nil.
func (c *Client) Crossload(to *Client, fromPath, toPath string, a *Attr, o CopyFlags) error {
	c.Log.Printf(LevelDebug2, "sftp_crossload: crossload src \"%s\" to dst \"%s\"", fromPath, toPath)
	if a == nil {
		got, err := c.Stat(fromPath, false)
		if err != nil {
			return err
		}
		a = &got
	}
	if a.Flags&AttrPerm != 0 && !a.IsRegular() {
		return c.fail("download \"%s\": not a regular file", fromPath)
	}
	size := uint64(0)
	if a.Flags&AttrSize != 0 {
		size = a.Size
	}
	from, err := c.open(fromPath, "origin", openRead, Attr{})
	if err != nil {
		return err
	}
	at := *a
	at.Flags &^= AttrSize | AttrIDs
	at.Perm &= 0o777
	if !o.Preserve {
		at.Flags &^= AttrTimes
	}
	const flags = openWrite | openCreate | openTrunc
	dest, err := to.open(toPath, "dest", flags, at)
	if err != nil {
		_ = c.close(from)
		return err
	}
	if size != 0 {
		c.Meter.Start(base(fromPath), int64(min(size, 1<<63-1)), 0)
	}
	d := c.newReader(from, size, 0, min(c.download, to.upload))
	st, err := c.crossloadTo(to, d, dest)
	if err != nil {
		return err
	}
	c.Meter.Stop()
	if d.status != StatusOK || st != StatusOK {
		// The replies of a write have no order here, so nobody knows where
		// the first gap is, and the file becomes empty.
		c.Log.Debugf("truncating \"%s\" at 0", toPath)
		_ = to.close(dest)
		if dest, err = to.open(toPath, "dest", flags, at); err == nil {
			_ = to.close(dest)
		} else {
			_ = to.fail("dest truncate \"%s\" failed", toPath)
		}
		if d.status != StatusOK {
			err = c.fail("read origin \"%s\": %s", fromPath, d.status)
		} else {
			err = c.fail("write dest \"%s\": %s", toPath, st)
		}
		_ = c.close(from)
		return err
	}
	err = c.close(from)
	if o.Preserve {
		_ = to.fsetstat(dest, at)
	}
	_ = to.close(dest)
	if to.fatal != nil {
		return to.fatal
	}
	return err
}

// crossloadTo writes what d reads to the file of the handle dest of to. It
// returns the status of the first write that failed.
func (c *Client) crossloadTo(to *Client, d *reader, dest string) (Status, error) {
	st := StatusOK
	waiting := 0
	reply := func(r *parser, err error) error {
		if err != nil {
			return err
		}
		typ, _, err := to.head(r)
		if err != nil {
			return err
		}
		if typ != typeStatus {
			return to.die("handle_dest_replies: Expected SSH2_FXP_STATUS(%d) packet, got %d", typeStatus, typ)
		}
		s := Status(r.u32())
		if st == StatusOK {
			st = s
		}
		waiting--
		return to.parsed(r)
	}
	for {
		data, off, err := d.next()
		if err != nil {
			return st, err
		}
		if data == nil {
			break
		}
		_, p := to.request(typeWrite, 32+len(dest)+len(data))
		p.str(dest)
		p.u64(off)
		p.bytes(data)
		if err := to.send(p); err != nil {
			return st, err
		}
		waiting++
		c.Meter.Add(len(data))
		// Take the replies that are there, and wait for one only when too
		// many writes are on the way.
		for ready := true; ready && waiting > 0; {
			if waiting >= int(to.Requests) {
				if err := reply(to.receive()); err != nil {
					return st, err
				}
				continue
			}
			select {
			case m := <-to.in:
				if err := reply(to.received(m)); err != nil {
					return st, err
				}
			default:
				ready = false
			}
		}
	}
	for waiting > 0 {
		if err := reply(to.receive()); err != nil {
			return st, err
		}
	}
	return st, nil
}

// CrossloadDir copies the directory fromPath of the server of c to the
// directory toPath of the server of to.
func (c *Client) CrossloadDir(to *Client, fromPath, toPath string, a *Attr, o CopyFlags) error {
	canon, err := c.Realpath(fromPath)
	if err != nil {
		return c.fail("crossload \"%s\": path canonicalization failed", fromPath)
	}
	return c.crossloadDir(to, canon, toPath, 0, a, o)
}

func (c *Client) crossloadDir(to *Client, fromPath, toPath string, depth int, a *Attr, o CopyFlags) error {
	if depth >= maxDepth {
		return c.fail("Maximum directory depth exceeded: %d levels", depth)
	}
	if a == nil {
		got, err := c.Stat(fromPath, true)
		if err != nil {
			return c.fail("stat remote \"%s\" failed", fromPath)
		}
		a = &got
	}
	if !a.IsDir() {
		return c.fail("\"%s\" is not a directory", fromPath)
	}
	if o.Announce {
		c.Out.Printf("Retrieving %s\n", fromPath)
	}
	at := *a
	at.Flags &^= AttrSize | AttrIDs
	if at.Flags&AttrPerm == 0 {
		at.Perm = 0o300
		at.Flags |= AttrPerm
	}
	at.Perm &= 0o1777
	created, err := to.makeDir(toPath, at)
	if err != nil {
		return err
	}
	ents, err := c.ReadDir(fromPath)
	if err != nil {
		return c.fail("origin readdir \"%s\" failed", fromPath)
	}
	var failed error
	for i := range ents {
		if c.fatal != nil || to.fatal != nil {
			return errors.Join(c.fatal, to.fatal)
		}
		e := &ents[i]
		if e.Name == "." || e.Name == ".." {
			continue
		}
		from, dest := Join(fromPath, e.Name), Join(toPath, e.Name)
		ea := &e.Attr
		if ea.IsLink() {
			if !o.FollowLinks {
				c.Log.Printf(LevelInfo, "%s: not a regular file", e.Name)
				continue
			}
			got, err := c.Stat(from, true)
			if err != nil {
				c.Log.Printf(LevelInfo, "remote stat \"%s\" failed", from)
				failed = errDone
				continue
			}
			ea = &got
		}
		switch {
		case ea.IsDir():
			if err := c.crossloadDir(to, from, dest, depth+1, ea, o); err != nil {
				failed = err
			}
		case ea.IsRegular():
			if err := c.Crossload(to, from, dest, ea, o); err != nil {
				failed = c.fail("crossload \"%s\" to \"%s\" failed", from, dest)
			}
		default:
			c.Log.Printf(LevelInfo, "origin \"%s\": not a regular file", from)
		}
	}
	if created || o.Preserve {
		_ = to.Setstat(toPath, at)
	}
	return failed
}
