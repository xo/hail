package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

const (
	// defaultBuffer is the size of a read or a write when the server
	// gives no limits.
	defaultBuffer = 32768
	// defaultRequests is the number of requests on the way at a time.
	defaultRequests = 64
	// maxRequests is the most requests on the way at a time. With the
	// largest packet, the replies then take at most 256 MiB.
	maxRequests = 1024
	// maxHandle is the longest handle that a server can give, as the
	// draft of the protocol says.
	maxHandle = 256
	// maxEntries and maxEntryBytes bound the listing of a directory.
	maxEntries    = 1 << 20
	maxEntryBytes = 128 << 20
	// maxDepth is the depth of the directories that a copy enters.
	maxDepth = 64
)

// Options are the options of a [Client].
type Options struct {
	// Files holds the local files.
	Files Files
	// Log gets the messages.
	Log *Log
	// Out gets the names of the directories that a copy enters.
	Out *Printer
	// Buffer is the size of a read or a write, or 0 for the best size.
	Buffer uint32
	// Requests is the number of requests on the way at a time, or 0 for
	// 64.
	Requests uint32
	// Limit slows the copies down, or is nil.
	Limit *Limiter
	// Meter shows the progress of a copy, or is nil.
	Meter *Meter
}

// incoming is a packet from the server, or the error that ended the
// reading.
type incoming struct {
	p   []byte
	err error
}

// Client is the client side of a connection. Its methods write a message to
// the log when they fail, as the client of OpenSSH does, and return an error
// that the caller does not print again. A reply that breaks the protocol
// ends the connection: each later call then fails, and Failed returns true.
// One goroutine at a time uses a Client.
type Client struct {
	Options
	ctx  context.Context
	w    io.Writer
	in   chan incoming
	stop chan struct{}
	task *applet.Task

	version          uint32
	exts             []string
	download, upload uint32
	id               uint32
	fatal            error
}

// NewClient starts a connection: it writes requests to w and reads replies
// from r. It fails, after a message, when the server does not speak the
// protocol. The caller calls [Client.Close] even then.
func NewClient(ctx context.Context, r io.Reader, w io.Writer, o Options) (*Client, error) {
	if o.Requests == 0 {
		o.Requests = defaultRequests
	}
	o.Requests = min(o.Requests, maxRequests)
	c := &Client{
		Options: o,
		ctx:     ctx,
		w:       w,
		in:      make(chan incoming, o.Requests+4),
		stop:    make(chan struct{}),
	}
	c.download = min(o.Buffer, MaxData)
	if o.Buffer == 0 {
		c.download = defaultBuffer
	}
	c.upload = c.download
	// The replies are read on a task of their own, so that a server that
	// writes a reply before it reads the next request cannot block both
	// sides. The channel bounds what waits.
	c.task = applet.Go(func() {
		for {
			p, err := readPacket(r, nil)
			select {
			case c.in <- incoming{p, err}:
			case <-c.stop:
				return
			}
			if err != nil {
				return
			}
		}
	})
	if !c.start() {
		if c.fatal != nil {
			return c, c.fatal
		}
		return c, errDone
	}
	return c, nil
}

// Close ends the connection. The caller closes the reader of the connection
// first, so that a read that waits ends.
func (c *Client) Close() {
	close(c.stop)
	_ = c.task.Wait()
}

// Failed reports whether the connection ended with an error, after which
// scp and sftp end with status 255.
func (c *Client) Failed() bool { return c.fatal != nil }

// Version returns the version of the protocol that the server speaks.
func (c *Client) Version() uint32 { return c.version }

// errDone is the error of a call that already wrote its message.
var errDone = errors.New("the operation failed")

// fail writes a message, and returns an error that says so. After the end
// of the connection it writes nothing.
func (c *Client) fail(format string, args ...any) error {
	if c.fatal != nil {
		return c.fatal
	}
	c.Log.Errorf(format, args...)
	return errDone
}

// die ends the connection with a message.
func (c *Client) die(format string, args ...any) error {
	if c.fatal == nil {
		c.fatal = fmt.Errorf(format, args...)
		if c.ctx.Err() == nil {
			c.Log.Printf(LevelFatal, "%s", c.fatal)
		}
	}
	return c.fatal
}

// send writes the packet p.
func (c *Client) send(p packet) error {
	if c.fatal != nil {
		return c.fatal
	}
	if err := c.ctx.Err(); err != nil {
		return c.die("%s", err)
	}
	if len(p)-4 > MaxPacket {
		return c.die("Outbound message too long %d", len(p)-4)
	}
	b := p.finish()
	if _, err := c.w.Write(b); err != nil {
		if errors.Is(err, io.ErrClosedPipe) {
			err = syscall.EPIPE
		}
		if c.version == 0 && errors.Is(err, syscall.EPIPE) {
			// The program ended before it read anything. The read that
			// comes next says so, as it does in OpenSSH, which writes to
			// a socket that keeps the packet.
			return nil
		}
		return c.die("Couldn't send packet: %s", applet.ErrorText(err))
	}
	c.Limit.wait(c.ctx, len(b))
	return nil
}

// receive returns the next packet from the server.
func (c *Client) receive() (*parser, error) {
	if c.fatal != nil {
		return nil, c.fatal
	}
	var m incoming
	select {
	case m = <-c.in:
	case <-c.ctx.Done():
		return nil, c.die("%s", c.ctx.Err())
	}
	return c.received(m)
}

// received returns the packet of m.
func (c *Client) received(m incoming) (*parser, error) {
	var long tooLongError
	switch {
	case m.err == nil:
		c.Limit.wait(c.ctx, len(m.p)+4)
		return &parser{b: m.p}, nil
	case errors.As(m.err, &long):
		if c.ctx.Err() == nil {
			c.Log.Errorf("%s", long)
		}
		if c.version == 0 {
			return nil, c.die("Ensure the remote shell produces no output for non-interactive sessions.")
		}
		c.fatal = long
		return nil, long
	case errors.Is(m.err, io.EOF), errors.Is(m.err, io.ErrUnexpectedEOF),
		errors.Is(m.err, io.ErrClosedPipe), errors.Is(m.err, syscall.EPIPE), errors.Is(m.err, syscall.ECONNRESET):
		return nil, c.die("Connection closed")
	}
	return nil, c.die("Couldn't read packet: %s", applet.ErrorText(m.err))
}

// head reads the type and the id of the packet in r.
func (c *Client) head(r *parser) (typ byte, id uint32, err error) {
	typ, id = r.u8(), r.u32()
	return typ, id, c.parsed(r)
}

// parsed ends the connection when a field of r cannot be read.
func (c *Client) parsed(r *parser) error {
	if r.err != nil {
		return c.die("parse: %s", r.err)
	}
	return nil
}

// start sends the first packet, and reads the version and the extensions of
// the server.
func (c *Client) start() bool {
	p := newPacket(typeInit, 4)
	p.u32(protocolVersion)
	if c.send(p) != nil {
		return false
	}
	r, err := c.receive()
	if err != nil {
		return false
	}
	typ := r.u8()
	if c.parsed(r) != nil {
		return false
	}
	if typ != typeVersion {
		c.Log.Errorf("Invalid packet back from SSH2_FXP_INIT (type %d)", typ)
		return false
	}
	c.version = r.u32()
	if c.parsed(r) != nil {
		return false
	}
	c.Log.Printf(LevelDebug2, "Remote version: %d", c.version)
	var want []request
	for _, q := range requests() {
		if q.ext != "" && q.ext != extHome {
			want = append(want, q)
		}
	}
	for len(r.b) > 0 {
		name, value := r.str(), r.str()
		if c.parsed(r) != nil {
			return false
		}
		if slices.ContainsFunc(want, func(q request) bool { return q.ext == name && q.version == value }) {
			c.Log.Printf(LevelDebug2, "Server supports extension \"%s\" revision %s", name, value)
			c.exts = append(c.exts, name)
			continue
		}
		c.Log.Printf(LevelDebug2, "Unrecognised server extension \"%s\"", name)
	}
	if c.has(extLimits) && !c.limits() {
		return false
	}
	if c.version == 0 {
		c.download, c.upload = min(c.download, 20480), min(c.upload, 20480)
	}
	c.Limit.start(max(c.download, c.upload))
	return true
}

// has reports whether the server has the extension name.
func (c *Client) has(name string) bool { return slices.Contains(c.exts, name) }

// limits asks for the limits of the server, and takes the best sizes from
// them when the caller asked for none.
func (c *Client) limits() bool {
	id, p := c.request(typeExtended, 32)
	p.str(extLimits)
	r, typ, err := c.ask(id, p)
	if err != nil {
		return false
	}
	if typ != typeExtendedReply {
		_ = c.die("sftp_init: limits failed")
		return false
	}
	r.u64()
	read, write := r.u64(), r.u64()
	r.u64()
	if c.parsed(r) != nil {
		return false
	}
	if c.Buffer == 0 {
		c.download = uint32(max(min(read, MaxData), 64))
		c.upload = uint32(max(min(write, MaxData), 64))
		c.Log.Printf(LevelDebug3, "server upload/download buffer sizes %d / %d; using %d / %d", write, read, c.upload, c.download)
	}
	return true
}

// request starts a request of the type typ, with room for size bytes.
func (c *Client) request(typ byte, size int) (uint32, packet) {
	c.id++
	p := newPacket(typ, 4+size)
	p.u32(c.id)
	return c.id, p
}

// ask sends the request p, and returns the reply and its type. No other
// request is on the way.
func (c *Client) ask(id uint32, p packet) (*parser, byte, error) {
	if err := c.send(p); err != nil {
		return nil, 0, err
	}
	r, err := c.receive()
	if err != nil {
		return nil, 0, err
	}
	typ, got, err := c.head(r)
	if err != nil {
		return nil, 0, err
	}
	if got != id {
		return nil, 0, c.die("ID mismatch (%d != %d)", got, id)
	}
	return r, typ, nil
}

// askStatus sends the request p, and returns the status in the reply.
func (c *Client) askStatus(id uint32, p packet) (Status, error) {
	r, typ, err := c.ask(id, p)
	if err != nil {
		return 0, err
	}
	if typ != typeStatus {
		return 0, c.die("Expected SSH2_FXP_STATUS(%d) packet, got %d", typeStatus, typ)
	}
	st := Status(r.u32())
	return st, c.parsed(r)
}

// simple sends the request p, and writes the message of format and args
// when the server refuses it.
func (c *Client) simple(id uint32, p packet, format string, args ...any) error {
	st, err := c.askStatus(id, p)
	if err != nil {
		return err
	}
	if st != StatusOK {
		return c.fail("%s: %s", fmt.Sprintf(format, args...), st)
	}
	return nil
}

// askStat sends the request p, and returns the attributes in the reply.
func (c *Client) askStat(id uint32, p packet, quiet bool) (Attr, error) {
	r, typ, err := c.ask(id, p)
	if err != nil {
		return Attr{}, err
	}
	switch typ {
	case typeStatus:
		st := Status(r.u32())
		if err := c.parsed(r); err != nil {
			return Attr{}, err
		}
		if quiet {
			c.Log.Debugf("stat remote: %s", st)
			return Attr{}, st
		}
		return Attr{}, c.fail("stat remote: %s", st)
	case typeAttrs:
	default:
		return Attr{}, c.die("Expected SSH2_FXP_ATTRS(%d) packet, got %d", typeAttrs, typ)
	}
	a := r.attr()
	if r.err != nil {
		return Attr{}, c.fail("get_decode_stat: decode_attrib: %s", r.err)
	}
	return a, nil
}

// Stat returns the attributes of the file p, and follows a link. When quiet
// is true, it writes no message when the server refuses it.
func (c *Client) Stat(p string, quiet bool) (Attr, error) {
	c.Log.Printf(LevelDebug2, "Sending SSH2_FXP_STAT \"%s\"", p)
	typ := byte(typeStat)
	if c.version == 0 {
		typ = typeLstat
	}
	id, q := c.request(typ, 4+len(p))
	q.str(p)
	return c.askStat(id, q, quiet)
}

// Lstat returns the attributes of the file p, and does not follow a link.
func (c *Client) Lstat(p string, quiet bool) (Attr, error) {
	if c.version == 0 {
		l := LevelInfo
		if quiet {
			l = LevelDebug1
		}
		c.Log.Printf(l, "Server version does not support lstat operation")
		return c.Stat(p, quiet)
	}
	id, q := c.request(typeLstat, 4+len(p))
	q.str(p)
	return c.askStat(id, q, quiet)
}

// IsDir reports whether p names a directory of the server, or a link to
// one.
func (c *Client) IsDir(p string) bool {
	a, err := c.Stat(p, true)
	return err == nil && a.Flags&AttrPerm != 0 && a.IsDir()
}

// setstat sends a request of the type typ that sets the attributes a of
// what, which is a path or a handle.
func (c *Client) setstat(typ byte, what string, a Attr, format string, args ...any) error {
	id, p := c.request(typ, 64+len(what))
	p.str(what)
	p.attr(a)
	return c.simple(id, p, format, args...)
}

// Setstat sets the attributes a of the file p, and follows a link.
func (c *Client) Setstat(p string, a Attr) error {
	return c.setstat(typeSetstat, p, a, "remote setstat \"%s\"", p)
}

// Lsetstat sets the attributes a of the file p, and does not follow a link.
func (c *Client) Lsetstat(p string, a Attr) error {
	if !c.has(extLsetstat) {
		return c.fail("Server does not support %s extension", extLsetstat)
	}
	id, q := c.request(typeExtended, 96+len(p))
	q.str(extLsetstat)
	q.str(p)
	q.attr(a)
	return c.simple(id, q, "remote lsetstat \"%s\"", p)
}

// Remove removes the file p.
func (c *Client) Remove(p string) error {
	id, q := c.request(typeRemove, 4+len(p))
	q.str(p)
	return c.simple(id, q, "remote delete %s", p)
}

// Mkdir creates the directory p. When quiet is true, it writes no message
// when the server refuses it.
func (c *Client) Mkdir(p string, a Attr, quiet bool) error {
	id, q := c.request(typeMkdir, 64+len(p))
	q.str(p)
	q.attr(a)
	st, err := c.askStatus(id, q)
	switch {
	case err != nil:
		return err
	case st != StatusOK && quiet:
		return st
	case st != StatusOK:
		return c.fail("remote mkdir \"%s\": %s", p, st)
	}
	return nil
}

// Rmdir removes the empty directory p.
func (c *Client) Rmdir(p string) error {
	id, q := c.request(typeRmdir, 4+len(p))
	q.str(p)
	return c.simple(id, q, "remote rmdir \"%s\"", p)
}

// askName sends the request p, and returns the one name in the reply.
func (c *Client) askName(id uint32, p packet, what, label, name string) (string, error) {
	r, typ, err := c.ask(id, p)
	if err != nil {
		return "", err
	}
	switch typ {
	case typeStatus:
		st, text := Status(r.u32()), r.str()
		if err := c.parsed(r); err != nil {
			return "", err
		}
		if text == "" {
			text = st.Error()
		}
		return "", c.fail("%s %s: %s", label, name, text)
	case typeName:
	default:
		return "", c.die("Expected SSH2_FXP_NAME(%d) packet, got %d", typeName, typ)
	}
	if n := r.u32(); r.err == nil && n != 1 {
		return "", c.die("Got multiple names (%d) from %s", n, what)
	}
	got := r.str()
	r.str()
	r.attr()
	return got, c.parsed(r)
}

// Realpath returns the absolute path of p without links.
func (c *Client) Realpath(p string) (string, error) {
	id, q := c.request(typeRealpath, 4+len(p))
	q.str(p)
	return c.askName(id, q, "SSH2_FXP_REALPATH", "realpath", p)
}

// CanExpand reports whether the server has the extension for
// [Client.Expand].
func (c *Client) CanExpand() bool { return c.has(extExpandPath) }

// Expand returns the absolute path of p, after the server replaces ~ and
// ~USER. Without the extension it is Realpath.
func (c *Client) Expand(p string) (string, error) {
	if !c.CanExpand() {
		c.Log.Printf(LevelDebug3, "sftp_expand_path: no server support, fallback to realpath")
		return c.Realpath(p)
	}
	id, q := c.request(typeExtended, 40+len(p))
	q.str(extExpandPath)
	q.str(p)
	return c.askName(id, q, extExpandPath, "expand", p)
}

// Readlink returns the target of the link p.
func (c *Client) Readlink(p string) (string, error) {
	id, q := c.request(typeReadlink, 4+len(p))
	q.str(p)
	return c.askName(id, q, "SSH_FXP_READLINK", "readlink", p)
}

// Rename renames oldp to newp. It replaces newp when the server has the
// extension for that and legacy is false.
func (c *Client) Rename(oldp, newp string, legacy bool) error {
	typ, ext := byte(typeRename), c.has(extPosixRename) && !legacy
	if ext {
		typ = typeExtended
	}
	id, p := c.request(typ, 40+len(oldp)+len(newp))
	if ext {
		p.str(extPosixRename)
	}
	p.str(oldp)
	p.str(newp)
	return c.simple(id, p, "remote rename \"%s\" to \"%s\"", oldp, newp)
}

// Hardlink makes newp a second name of the file oldp.
func (c *Client) Hardlink(oldp, newp string) error {
	if !c.has(extHardlink) {
		return c.fail("Server does not support %s extension", extHardlink)
	}
	id, p := c.request(typeExtended, 40+len(oldp)+len(newp))
	p.str(extHardlink)
	p.str(oldp)
	p.str(newp)
	return c.simple(id, p, "remote link \"%s\" to \"%s\"", oldp, newp)
}

// Symlink makes newp a link to target.
func (c *Client) Symlink(target, newp string) error {
	if c.version < 3 {
		return c.fail("This server does not support the symlink operation")
	}
	id, p := c.request(typeSymlink, 8+len(target)+len(newp))
	p.str(target)
	p.str(newp)
	return c.simple(id, p, "remote symlink file \"%s\" to \"%s\"", target, newp)
}

// Statvfs holds the statistics of a file system.
type Statvfs struct {
	Bsize, Frsize         uint64
	Blocks, Bfree, Bavail uint64
	Files, Ffree, Favail  uint64
	Fsid, Flag, Namemax   uint64
}

// Statvfs returns the statistics of the file system that holds p.
func (c *Client) Statvfs(p string) (Statvfs, error) {
	var st Statvfs
	if !c.has(extStatvfs) {
		return st, c.fail("Server does not support %s extension", extStatvfs)
	}
	id, q := c.request(typeExtended, 40+len(p))
	q.str(extStatvfs)
	q.str(p)
	r, typ, err := c.ask(id, q)
	if err != nil {
		return st, err
	}
	switch typ {
	case typeStatus:
		s := Status(r.u32())
		if err := c.parsed(r); err != nil {
			return st, err
		}
		return st, c.fail("remote statvfs: %s", s)
	case typeExtendedReply:
	default:
		return st, c.die("Expected SSH2_FXP_EXTENDED_REPLY(%d) packet, got %d", typeExtendedReply, typ)
	}
	for _, v := range []*uint64{
		&st.Bsize, &st.Frsize, &st.Blocks, &st.Bfree, &st.Bavail,
		&st.Files, &st.Ffree, &st.Favail, &st.Fsid, &st.Flag, &st.Namemax,
	} {
		*v = r.u64()
	}
	return st, c.parsed(r)
}

// CanNameIDs reports whether the server has the extension for
// [Client.NameIDs].
func (c *Client) CanNameIDs() bool { return c.has(extUsersGroups) }

// NameIDs returns the names of the users uids and of the groups gids. A
// name is empty when the server does not know it.
func (c *Client) NameIDs(uids, gids []uint32) (users, groups []string, err error) {
	if !c.CanNameIDs() {
		return nil, nil, errors.ErrUnsupported
	}
	id, p := c.request(typeExtended, 48+4*(len(uids)+len(gids)))
	p.str(extUsersGroups)
	for _, ids := range [][]uint32{uids, gids} {
		p.u32(uint32(4 * len(ids)))
		for _, n := range ids {
			p.u32(n)
		}
	}
	r, typ, err := c.ask(id, p)
	if err != nil {
		return nil, nil, err
	}
	switch typ {
	case typeStatus:
		st, text := Status(r.u32()), r.str()
		if err := c.parsed(r); err != nil {
			return nil, nil, err
		}
		if text == "" {
			text = st.Error()
		}
		return nil, nil, c.fail("users-groups-by-id %s", text)
	case typeExtendedReply:
	default:
		return nil, nil, c.die("Expected SSH2_FXP_EXTENDED_REPLY(%d) packet, got %d", typeExtendedReply, typ)
	}
	ub, gb := &parser{b: r.bytes()}, &parser{b: r.bytes()}
	for range uids {
		users = append(users, ub.str())
	}
	for range gids {
		groups = append(groups, gb.str())
	}
	return users, groups, c.parsed(&parser{err: errors.Join(r.err, ub.err, gb.err)})
}

// open opens the file p with the flags flags, and returns its handle. tag
// is the word of the message for an error.
func (c *Client) open(p, tag string, flags uint32, a Attr) (string, error) {
	c.Log.Printf(LevelDebug2, "Sending SSH2_FXP_OPEN \"%s\"", p)
	id, q := c.request(typeOpen, 64+len(p))
	q.str(p)
	q.u32(flags)
	q.attr(a)
	return c.askHandle(id, q, "%s", fmt.Sprintf("%s open \"%s\"", tag, p))
}

// askHandle sends the request p, and returns the handle in the reply.
func (c *Client) askHandle(id uint32, p packet, format string, args ...any) (string, error) {
	r, typ, err := c.ask(id, p)
	if err != nil {
		return "", err
	}
	switch typ {
	case typeStatus:
		st := Status(r.u32())
		if err := c.parsed(r); err != nil {
			return "", err
		}
		return "", c.fail("%s: %s", fmt.Sprintf(format, args...), st)
	case typeHandle:
	default:
		return "", c.die("%s: Expected SSH2_FXP_HANDLE(%d) packet, got %d", fmt.Sprintf(format, args...), typeHandle, typ)
	}
	h := r.bytes()
	if err := c.parsed(r); err != nil {
		return "", err
	}
	if len(h) > maxHandle {
		return "", c.die("Received handle too long %d", len(h))
	}
	return string(h), nil
}

// close closes the handle h.
func (c *Client) close(h string) error {
	id, p := c.request(typeClose, 4+len(h))
	p.str(h)
	return c.simple(id, p, "close remote")
}

// fsync writes the file of the handle h to the storage of the server. It
// does nothing when the server lacks the extension.
func (c *Client) fsync(h string) {
	if !c.has(extFsync) {
		return
	}
	id, p := c.request(typeExtended, 40+len(h))
	p.str(extFsync)
	p.str(h)
	_ = c.simple(id, p, "remote fsync")
}

// Entry is an entry of a directory of the server.
type Entry struct {
	// Name is the name, and Long the line of ls -l that the server gives.
	Name, Long string
	Attr       Attr
}

// ReadDir lists the directory p. It leaves out each name that holds a
// separator, with a message, because such a name can lead a copy out of its
// target.
func (c *Client) ReadDir(p string) ([]Entry, error) {
	id, q := c.request(typeOpendir, 4+len(p))
	q.str(p)
	h, err := c.askHandle(id, q, "remote readdir(\"%s\")", p)
	if err != nil {
		return nil, err
	}
	ents, err := c.entries(p, h)
	if cerr := c.close(h); c.fatal != nil {
		return nil, cerr
	}
	return ents, err
}

// entries lists the directory p of the handle h.
func (c *Client) entries(p, h string) ([]Entry, error) {
	var ents []Entry
	size := 0
	for {
		id, q := c.request(typeReaddir, 4+len(h))
		q.str(h)
		r, typ, err := c.ask(id, q)
		if err != nil {
			return nil, err
		}
		switch typ {
		case typeStatus:
			st := Status(r.u32())
			if err := c.parsed(r); err != nil {
				return nil, err
			}
			if st == StatusEOF {
				return ents, nil
			}
			return nil, c.fail("Couldn't read directory: %s", st)
		case typeName:
		default:
			return nil, c.die("Expected SSH2_FXP_NAME(%d) packet, got %d", typeName, typ)
		}
		n := r.u32()
		if err := c.parsed(r); err != nil {
			return nil, err
		}
		if n == 0 {
			return ents, nil
		}
		// n is only a claim, so it sets no size. Each entry takes bytes of
		// the packet, or ends the loop with an error.
		for ; n > 0; n-- {
			e := Entry{Name: r.str(), Long: r.str()}
			if err := c.parsed(r); err != nil {
				return nil, err
			}
			if e.Attr = r.attr(); r.err != nil {
				return nil, c.fail("sftp_lsreaddir: couldn't decode attrib: %s", r.err)
			}
			if e.Name == "" || strings.Contains(e.Name, "/") {
				c.Log.Errorf("Server sent suspect path \"%s\" during readdir of \"%s\"", e.Name, p)
				continue
			}
			size += len(e.Name) + len(e.Long)
			if len(ents) >= maxEntries || size > maxEntryBytes {
				return nil, c.fail("Too many entries in directory \"%s\"", p)
			}
			ents = append(ents, e)
		}
	}
}

// Copy copies the file oldp to newp on the server.
func (c *Client) Copy(oldp, newp string) error {
	if !c.has(extCopyData) {
		return c.fail("Server does not support copy-data extension")
	}
	a, err := c.Stat(oldp, false)
	if err != nil {
		return err
	}
	perm := uint32(0o666)
	if a.Flags&AttrPerm != 0 {
		if !a.IsRegular() {
			return c.fail("Cannot copy non-regular file: %s", oldp)
		}
		perm = a.Perm & 0o777
	}
	open := func(p string, flags uint32, a Attr) (string, error) {
		id, q := c.request(typeOpen, 64+len(p))
		q.str(p)
		q.u32(flags)
		q.attr(a)
		return c.askHandle(id, q, "remote open(\"%s\")", p)
	}
	from, err := open(oldp, openRead, Attr{})
	if err != nil {
		return err
	}
	to, err := open(newp, openWrite|openCreate|openTrunc, Attr{Flags: AttrPerm, Perm: perm})
	if err != nil {
		_ = c.close(from)
		return err
	}
	id, p := c.request(typeExtended, 64+len(from)+len(to))
	p.str(extCopyData)
	p.str(from)
	p.u64(0)
	p.u64(0)
	p.str(to)
	p.u64(0)
	err = c.simple(id, p, "Couldn't copy file \"%s\" to \"%s\"", oldp, newp)
	_ = c.close(from)
	_ = c.close(to)
	return err
}
